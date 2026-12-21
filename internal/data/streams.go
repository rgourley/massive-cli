package data

// `massive ws`: WebSocket streams.
//
// The channels come from the bundled catalog, one command per channel:
//
//	massive ws stocks trades AAPL MSFT --count 10
//	massive ws subscribe stocks T.AAPL AM.MSFT
//
// Output: one JSON event per line on stdout. Status messages go to stderr.
// A closed stream reconnects and subscribes again, unless --no-reconnect is set.
// --out FILE records the events to a file.

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

const (
	connectTimeout   = 30 * time.Second
	pollInterval     = time.Second // the longest wait for a frame, so --duration is checked while idle
	probeTimeout     = 8 * time.Second
	maxReconnects    = 5
	forwardTimeout   = 5 * time.Second
	forwardWarnEvery = 100 // after the first failed POST, warn once per this many failures
	writeTimeout     = 10 * time.Second
)

// feedOrder is the order of the feeds. The default feed of a channel is the first one it supports.
var feedOrder = []string{"real-time", "delayed", "business"}

var feedHosts = map[string]string{"real-time": "socket.massive.com", "delayed": "delayed.massive.com",
	"business": "business.massive.com"}

// accessMarkers are parts of the server message when the plan does not include the feed.
var accessMarkers = []string{"not authorized", "don't have access"}

var (
	errInterrupted = errors.New("interrupted")
	errTimeout     = errors.New("timed out")
)

// closedError is a stream that the server or the network closed. The stream can connect again.
type closedError struct{ msg string }

func (e *closedError) Error() string { return e.msg }

// wsConn is one WebSocket connection. A goroutine reads its frames into a channel,
// so a read can wait with a timeout and stop on Ctrl-C.
type wsConn struct {
	conn   *websocket.Conn
	frames chan wsFrame
	done   chan struct{}
}

type wsFrame struct {
	data []byte
	err  error
}

// dial opens a connection to url. On an HTTP refusal of the upgrade, it returns the HTTP status.
func dial(ctx context.Context, url string, timeout time.Duration) (*wsConn, int, error) {
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, resp, err := websocket.Dial(dctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"User-Agent": {core.UserAgent()}},
	})
	if err != nil {
		if resp != nil && resp.StatusCode != 0 && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, resp.StatusCode, err
		}
		return nil, 0, err
	}
	conn.SetReadLimit(-1)
	w := &wsConn{conn: conn, frames: make(chan wsFrame, 64), done: make(chan struct{})}
	go w.readLoop()
	return w, 0, nil
}

func (w *wsConn) readLoop() {
	for {
		_, data, err := w.conn.Read(context.Background())
		select {
		case w.frames <- wsFrame{data, err}:
		case <-w.done:
			return
		}
		if err != nil {
			return
		}
	}
}

// send writes v as one JSON text frame.
func (w *wsConn) send(v any) error {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	if err := w.conn.Write(ctx, websocket.MessageText, []byte(jsonx.MustMarshal(v, 0))); err != nil {
		return &closedError{"stream closed: " + err.Error()}
	}
	return nil
}

// close closes the connection with a close handshake.
func (w *wsConn) close() {
	close(w.done)
	w.conn.Close(websocket.StatusNormalClosure, "")
}

// recv returns the events of the next frame. It returns errTimeout when no frame
// arrives in wait, errInterrupted on Ctrl-C, and a *closedError when the stream closes.
func (w *wsConn) recv(ctx context.Context, wait time.Duration) ([]any, error) {
	timer := time.NewTimer(max(wait, 0))
	defer timer.Stop()
	select {
	case f := <-w.frames:
		if f.err != nil {
			if websocket.CloseStatus(f.err) != -1 {
				return nil, &closedError{"stream closed by server"}
			}
			return nil, &closedError{"stream closed: " + f.err.Error()}
		}
		v, err := jsonx.DecodeBytes(f.data)
		if err != nil {
			return nil, &closedError{"stream closed: the server sent a frame that is not JSON"}
		}
		if list, ok := v.([]any); ok {
			return list, nil
		}
		return []any{v}, nil
	case <-timer.C:
		return nil, errTimeout
	case <-ctx.Done():
		return nil, errInterrupted
	}
}

// field returns the string value of key in event, or "" when event is not an object.
func field(event any, key string) string {
	obj, _ := event.(*jsonx.Object)
	return jsonx.String(obj.Value(key))
}

// subscription returns the subscribe params, for example `T.AAPL,T.MSFT`.
func subscription(prefix string, symbols []string) string {
	parts := make([]string, len(symbols))
	for i, s := range symbols {
		parts[i] = prefix + "." + s
	}
	return strings.Join(parts, ",")
}

// authenticate sends the API key. It returns a *failure when the server rejects the key.
func authenticate(ctx context.Context, w *wsConn, key string) error {
	if err := w.send(object("action", "auth", "params", key)); err != nil {
		return err
	}
	deadline := time.Now().Add(connectTimeout)
	for time.Now().Before(deadline) {
		events, err := w.recv(ctx, time.Until(deadline))
		if errors.Is(err, errTimeout) {
			continue
		}
		if err != nil {
			return err
		}
		for _, event := range events {
			status := field(event, "status")
			if status == "auth_success" {
				return nil
			}
			if field(event, "ev") == "status" && status != "connected" {
				obj, _ := event.(*jsonx.Object)
				return &failure{msg: fmt.Sprintf("error: %s: %s", pyStr(obj.Value("status")), pyStr(obj.Value("message"))),
					code: core.ExitAuth}
			}
		}
	}
	return &failure{msg: "error: no auth reply from server", code: core.ExitNetwork}
}

// pyStr returns a JSON value as Python's str() prints it in an f-string.
func pyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	}
	return jsonx.MustMarshal(v, 0)
}

// subscribeError returns the failure for the last refused subscription.
func subscribeError(message string, total int) *failure {
	lower := strings.ToLower(message)
	for _, marker := range accessMarkers {
		if strings.Contains(lower, marker) {
			which := "this channel"
			if total != 1 {
				which = "these channels"
			}
			return &failure{msg: fmt.Sprintf("error: %s. The plan for this API key does not include %s "+
				"on this feed. Run `massive plan` to see the channels and feeds the key can use.",
				strings.TrimRight(message, "."), which), code: core.ExitAuth}
		}
	}
	return &failure{msg: "error: " + message, code: core.ExitError}
}

// stream subscribes to params and passes each data event to emit until the
// deadline (zero: none) or until emit returns false.
//
// The server sends one status event per param. When it refuses some params
// and accepts others, stream prints a warning and continues. When it refuses
// each param, stream returns a *failure.
func stream(ctx context.Context, w *wsConn, params string, deadline time.Time, emit func(any) (bool, error)) error {
	if err := w.send(object("action", "subscribe", "params", params)); err != nil {
		return err
	}
	total, refused := len(strings.Split(params, ",")), 0
	for deadline.IsZero() || time.Now().Before(deadline) {
		wait := pollInterval
		if !deadline.IsZero() {
			wait = min(wait, time.Until(deadline))
		}
		events, err := w.recv(ctx, wait)
		if errors.Is(err, errTimeout) {
			continue
		}
		if err != nil {
			return err
		}
		for _, event := range events {
			if field(event, "ev") == "status" {
				message := field(event, "message")
				if field(event, "status") == "error" {
					refused++
					if refused >= total {
						return subscribeError(message, total)
					}
					fmt.Fprintf(os.Stderr, "warning: the server refused one of the %d subscriptions: %s. "+
						"The other subscriptions continue.\n", total, message)
					continue
				}
				fmt.Fprintf(os.Stderr, "status: %s\n", message)
				continue
			}
			more, err := emit(event)
			if err != nil {
				return err
			}
			if !more {
				return nil
			}
		}
	}
	return nil
}

// connect opens a connection for a stream. A refused upgrade is a *failure, so
// the stream does not connect again. Other errors are a *closedError.
func connect(ctx context.Context, url string, timeout time.Duration) (*wsConn, error) {
	w, status, err := dial(ctx, url, timeout)
	if err == nil {
		return w, nil
	}
	if ctx.Err() != nil {
		return nil, errInterrupted
	}
	if status != 0 {
		return nil, &failure{msg: fmt.Sprintf("error: %s refused the connection (HTTP %d). This market may not "+
			"have this feed. Run `massive plan` to see the feeds the key can use.", url, status),
			code: core.ExitError, status: status}
	}
	return nil, &closedError{fmt.Sprintf("could not connect to %s: %v", url, err)}
}

// pumpConfig is what pump needs for one stream.
type pumpConfig struct {
	url       string
	key       string
	params    string
	count     int           // 0: no limit
	duration  time.Duration // 0: no limit
	keep      []string
	reconnect bool
}

// pump passes each event to write as one JSON line.
//
// It returns the number of events and the exit code: 0, or 130 after Ctrl-C or
// SIGTERM. When the stream closes, pump connects and subscribes again. It
// returns a *failure after maxReconnects consecutive failures, or on the first
// failure when reconnect is false. A reconnect does not go past the --duration deadline.
func pump(ctx context.Context, cfg pumpConfig, write func(string) error) (int, int, error) {
	var deadline time.Time
	if cfg.duration > 0 {
		deadline = time.Now().Add(cfg.duration)
	}
	sent, failures := 0, 0
	emit := func(event any) (bool, error) {
		failures = 0
		if cfg.keep != nil {
			event = core.Project(event, cfg.keep)
		}
		if err := write(dumps(event, 0)); err != nil {
			return false, err
		}
		sent++
		return cfg.count == 0 || sent < cfg.count, nil
	}
	for {
		remaining := connectTimeout
		if !deadline.IsZero() {
			remaining = time.Until(deadline)
			if remaining <= 0 {
				return sent, 0, nil
			}
		}
		err := session(ctx, cfg, min(connectTimeout, remaining), deadline, emit)
		var closed *closedError
		switch {
		case err == nil:
			return sent, 0, nil
		case errors.Is(err, errInterrupted):
			return sent, core.ExitInterrupt, nil
		case !errors.As(err, &closed):
			return sent, 0, err
		}
		failures++
		if !cfg.reconnect || failures > maxReconnects {
			return sent, 0, &failure{msg: "error: " + closed.msg, code: core.ExitNetwork}
		}
		wait := core.Backoff(failures-1, "")
		if !deadline.IsZero() && !time.Now().Add(wait).Before(deadline) {
			core.Warn("%s; the --duration deadline is reached", closed.msg)
			return sent, 0, nil
		}
		core.Warn("%s; reconnect %d/%d in %gs", closed.msg, failures, maxReconnects, wait.Seconds())
		if !sleep(ctx, wait) {
			return sent, core.ExitInterrupt, nil
		}
	}
}

// session connects, authenticates, and streams until the stream ends. It closes the connection.
func session(ctx context.Context, cfg pumpConfig, timeout time.Duration, deadline time.Time,
	emit func(any) (bool, error)) error {
	w, err := connect(ctx, cfg.url, timeout)
	if err != nil {
		return err
	}
	defer w.close()
	if err := authenticate(ctx, w, cfg.key); err != nil {
		return err
	}
	return stream(ctx, w, cfg.params, deadline, emit)
}

// sleep waits for d. It returns false when Ctrl-C ends the wait.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// interruptContext returns a context that Ctrl-C or SIGTERM cancels.
func interruptContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// sink sends each JSON event line to stdout or to a file, and to a URL with --forward.
type sink struct {
	file      *os.File
	gz        *gzip.Writer
	forward   string
	client    *http.Client
	forwarded int
	failed    int
}

// openSink opens the destinations. A file is opened for append, gzip for a .gz name.
func openSink(out, forward string) (*sink, error) {
	s := &sink{forward: forward}
	if forward != "" {
		s.client = &http.Client{Timeout: forwardTimeout}
	}
	if out == "" {
		return s, nil
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	s.file = f
	if strings.HasSuffix(out, ".gz") {
		s.gz = gzip.NewWriter(f)
	}
	return s, nil
}

// mustOpenSink is openSink that exits on an error.
func mustOpenSink(out, forward string) *sink {
	s, err := openSink(out, forward)
	if err != nil {
		core.Dief(core.ExitError, "error: could not open %s: %v", out, err)
	}
	return s
}

// write sends one line. Each line is on disk when write returns.
func (s *sink) write(line string) error {
	var err error
	switch {
	case s.gz != nil:
		if _, err = s.gz.Write([]byte(line + "\n")); err == nil {
			err = s.gz.Flush()
		}
	case s.file != nil:
		_, err = s.file.WriteString(line + "\n")
	default:
		_, err = fmt.Println(line)
	}
	if err != nil {
		return &failure{msg: "error: could not write the event: " + err.Error(), code: core.ExitError}
	}
	if s.client != nil {
		s.post(line)
	}
	return nil
}

// post sends one JSON event to the forward URL. A failed POST does not stop the
// stream. The first failure, and then one in each forwardWarnEvery, prints a
// warning on stderr. The API key is never sent.
func (s *sink) post(line string) {
	problem := ""
	req, err := http.NewRequest(http.MethodPost, s.forward, strings.NewReader(line))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", core.UserAgent())
		var resp *http.Response
		resp, err = s.client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 400 {
				problem = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
		}
	}
	if err != nil {
		problem = postProblem(err)
	}
	if problem == "" {
		s.forwarded++
		return
	}
	s.failed++
	if s.failed%forwardWarnEvery == 1 || forwardWarnEvery == 1 {
		core.Warn("POST %s failed: %s (%d failed so far)", s.forward, problem, s.failed)
	}
}

// postProblem returns a short name for a failed POST.
func postProblem(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return "could not connect"
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return "ReadTimeout"
	}
	return err.Error()
}

// close closes the file and prints the forward summary on stderr.
func (s *sink) close() {
	if s.gz != nil {
		s.gz.Close()
	}
	if s.file != nil {
		s.file.Close()
	}
	if s.client != nil {
		fmt.Fprintf(os.Stderr, "forwarded %d events to %s, %d failed\n", s.forwarded, s.forward, s.failed)
	}
}

// closeSink prints a failure, closes the sink, and exits on the failure.
func closeSink(s *sink, err error) {
	var f *failure
	if errors.As(err, &f) {
		printFailure(f)
		s.close()
		os.Exit(f.code)
	}
	s.close()
	if err != nil {
		core.Die("error: "+err.Error(), core.ExitError)
	}
}

// checkForwarded exits with the network code when each POST failed.
func checkForwarded(s *sink) {
	if s.client != nil && s.failed > 0 && s.forwarded == 0 {
		core.Dief(core.ExitNetwork, "error: each POST to %s failed. Check that the server is running.", s.forward)
	}
}

// printRecorded prints the {path, events} summary of a recording.
func printRecorded(out string, events int) {
	if out == "" {
		return
	}
	fmt.Println(dumps(object("path", absPath(out), "events", events), 0))
}

// runStream sends events to the sink until the count or the duration is reached.
// With an output file, it prints a summary {path, events} at the end.
func runStream(cfg pumpConfig, out, forward string) {
	if cfg.key == "" {
		core.Die("error: no API key. Set MASSIVE_API_KEY, run `massive config set`, or pass --api-key.", core.ExitAuth)
	}
	ctx, stop := interruptContext()
	defer stop()
	s := mustOpenSink(out, forward)
	sent, code, err := pump(ctx, cfg, s.write)
	closeSink(s, err)
	checkForwarded(s)
	printRecorded(out, sent)
	if code != 0 {
		os.Exit(code)
	}
}

// probe subscribes to each of params on one connection. It never exits.
//
// It returns the access, the message, and the params that the server accepted.
// The access is ok when the server accepted one or more params, refused when
// it rejected the key or every param, unavailable when the market has no such
// feed, and error when there is no usable reply.
func probe(url, key string, params []string) (access string, message any, subscribed []string) {
	ctx := context.Background()
	w, status, err := dial(ctx, url, probeTimeout)
	if err != nil {
		if status != 0 {
			return "unavailable", fmt.Sprintf("HTTP %d: the market has no such feed", status), nil
		}
		return "error", err.Error(), nil
	}
	defer w.close()
	message = "no subscription reply"
	replies := 0
	deadline := time.Now().Add(probeTimeout)
	result := func() (string, any, []string) {
		if len(subscribed) > 0 {
			return "ok", nil, subscribed
		}
		if replies > 0 {
			return "refused", message, nil
		}
		return "error", message, nil
	}
	if err := w.send(object("action", "auth", "params", key)); err != nil {
		return "error", err.Error(), nil
	}
	for replies < len(params) && time.Now().Before(deadline) {
		events, err := w.recv(ctx, time.Until(deadline))
		if err != nil {
			if replies == 0 {
				message = err.Error()
			}
			return result()
		}
		for _, event := range events {
			status, msg := field(event, "status"), field(event, "message")
			if field(event, "ev") != "status" || status == "connected" {
				continue
			}
			switch status {
			case "auth_success":
				if err := w.send(object("action", "subscribe", "params", strings.Join(params, ","))); err != nil {
					return "error", err.Error(), nil
				}
			case "success":
				replies++
				subscribed = append(subscribed, msg[strings.LastIndex(msg, " ")+1:])
			case "error":
				replies++
				message = msg
			default: // auth_failed, or another refusal of the key
				return "refused", msg, nil
			}
		}
	}
	return result()
}

// streamOptions are the options of a stream command.
type streamOptions struct {
	feed        string
	count       int
	duration    float64
	fields      string
	forward     string
	out         string
	reconnect   bool
	noReconnect bool
	apiKey      string
}

// addStreamFlags adds the options of a stream command. The default feed is defaultFeed.
func addStreamFlags(cmd *cobra.Command, o *streamOptions, defaultFeed string) {
	f := cmd.Flags()
	f.StringVar(&o.feed, "feed", defaultFeed,
		"`FEED` to connect to: real-time, delayed, or business. Run massive plan to see the feeds the key can use.")
	f.IntVar(&o.count, "count", 0, "Stop after N events.")
	f.Float64Var(&o.duration, "duration", 0, "Stop after N seconds.")
	f.StringVar(&o.fields, "fields", "", "Comma-separated fields to keep.")
	f.StringVar(&o.forward, "forward", "", "Also POST each event as JSON to this `URL`, e.g. http://localhost:3000/hook.")
	f.StringVar(&o.out, "out", "", "Append the events to this `FILE`, not stdout. A .gz name gives gzip.")
	f.BoolVar(&o.reconnect, "reconnect", true, "Connect and subscribe again when the stream closes.")
	f.BoolVar(&o.noReconnect, "no-reconnect", false, "Do not connect again when the stream closes.")
	f.StringVar(&o.apiKey, "api-key", "", "Override the API key.")
}

// check validates the options after parsing. It exits with a usage error on a bad value.
func (o *streamOptions) check(cmd *cobra.Command, feeds []string) {
	checkChoice("--feed", o.feed, feeds)
	if cmd.Flags().Changed("count") && o.count < 1 {
		core.Die("error: --count must be 1 or more.", core.ExitUsage)
	}
	if cmd.Flags().Changed("duration") && o.duration <= 0 {
		core.Die("error: --duration must be more than 0.", core.ExitUsage)
	}
	core.CheckForward("--forward", o.forward)
}

// config returns the pump config of the options for url and params.
func (o *streamOptions) config(url, params string) pumpConfig {
	return pumpConfig{url: url, key: core.ResolveKey(o.apiKey), params: params, count: o.count,
		duration: time.Duration(o.duration * float64(time.Second)), keep: core.ParseFields(o.fields),
		reconnect: o.reconnect && !o.noReconnect}
}

// channelCommand returns the command of one channel.
func channelCommand(entry core.Stream) *cobra.Command {
	var documented []string
	for _, f := range feedOrder {
		if _, ok := entry.Feeds[f]; ok {
			documented = append(documented, f)
		}
	}
	o := &streamOptions{}
	cmd := &cobra.Command{
		Use:   entry.Name + " " + strings.ToUpper(entry.Param) + "...",
		Short: core.FirstLine(entry.Description, 90),
		Long: fmt.Sprintf("%s\n\nChannel prefix: %s. Pass one or more %s values, or '*' for all.",
			entry.Description, entry.Prefix, entry.Param),
		Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			o.check(cmd, feedOrder)
			url := entry.Feeds[o.feed]
			if url == "" {
				url = "wss://" + feedHosts[o.feed] + "/" + entry.Market
			}
			runStream(o.config(url, subscription(entry.Prefix, args)), o.out, o.forward)
		},
	}
	addStreamFlags(cmd, o, documented[0])
	return cmd
}

// streamMarkets returns the sorted markets of the catalog.
func streamMarkets() []string {
	var markets []string
	for _, e := range loadCatalog().Streams {
		if !slices.Contains(markets, e.Market) {
			markets = append(markets, e.Market)
		}
	}
	sort.Strings(markets)
	return markets
}

func wsGroup() *cobra.Command {
	grp := core.Group("ws", "Stream WebSocket channels as one JSON event per line.")
	markets := streamMarkets()
	for _, m := range markets {
		mg := core.Group(m, m+" WebSocket channels")
		for _, e := range loadCatalog().Streams {
			if e.Market == m {
				mg.AddCommand(channelCommand(e))
			}
		}
		grp.AddCommand(mg)
	}
	grp.AddCommand(replayCommand(), wsListCommand(markets), wsDescribeCommand(), wsSubscribeCommand(markets))
	return grp
}

func wsListCommand(markets []string) *cobra.Command {
	var market string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List every channel with its prefix and feeds.",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			if cmd.Flags().Changed("market") {
				checkChoice("--market", market, markets)
			}
			rows := []any{}
			for _, e := range loadCatalog().Streams {
				if market != "" && e.Market != market {
					continue
				}
				feeds := make([]string, 0, len(e.Feeds))
				for f := range e.Feeds {
					feeds = append(feeds, f)
				}
				sort.Strings(feeds)
				rows = append(rows, object("market", e.Market, "channel", e.Name, "prefix", e.Prefix,
					"feeds", feeds, "title", e.Title))
			}
			fmt.Println(dumps(rows, 2))
		},
	}
	cmd.Flags().StringVar(&market, "market", "", "One of: "+strings.Join(markets, ", ")+".")
	return cmd
}

func wsDescribeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "describe MARKET CHANNEL",
		Short: "Show a channel's connection URLs, prefix, and event fields.",
		Args:  cobra.ExactArgs(2),
		Run: func(cmd *cobra.Command, args []string) {
			for _, e := range catalogEntries("streams") {
				if jsonx.String(e.Value("market")) == args[0] && jsonx.String(e.Value("name")) == args[1] {
					fmt.Println(dumps(e, 2))
					return
				}
			}
			core.Dief(core.ExitUsage, "error: no channel %s %s. Run `massive ws list`.", args[0], args[1])
		},
	}
}

func wsSubscribeCommand(markets []string) *cobra.Command {
	o := &streamOptions{}
	cmd := &cobra.Command{
		Use:   "subscribe {" + strings.Join(markets, "|") + "} PREFIX.SYMBOL...",
		Short: "Subscribe to several channels on one connection, e.g. T.AAPL AM.MSFT.",
		Args:  cobra.MinimumNArgs(2),
		Run: func(cmd *cobra.Command, args []string) {
			checkChoice("MARKET", args[0], markets)
			o.check(cmd, feedOrder)
			url := "wss://" + feedHosts[o.feed] + "/" + args[0]
			runStream(o.config(url, strings.Join(args[1:], ",")), o.out, o.forward)
		},
	}
	addStreamFlags(cmd, o, feedOrder[0])
	return cmd
}
