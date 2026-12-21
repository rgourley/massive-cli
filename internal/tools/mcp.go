package tools

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

const (
	protocolVersion = "2025-06-18"
	maxArgChars     = 1000
	maxStreamCount  = 1000
	maxStreamSecs   = 60
	runTimeout      = 120 * time.Second
	maxResultChars  = 100_000 // a tool result goes into the model context whole
)

var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// reservedGroups are built-in commands. A spec group with one of these names does not make it runnable.
var reservedGroups = map[string]bool{"config": true, "spec": true, "completion": true, "mcp": true,
	"agent": true, "files": true, "ws": true, "api": true, "plan": true}

// streamLimits are the arguments that stop a ws command that sets no limit of its own.
var streamLimits = []string{"--count", "20", "--duration", "15"}

// allowedCommands are the commands outside the REST groups that run_command runs.
// A nil list allows each subcommand.
var allowedCommands = map[string][]string{"ws": nil, "api": nil, "plan": nil, "doctor": nil, "get": nil,
	"watch": nil, "chart": nil, "quote": nil, "news": nil, "movers": nil, "chain": nil,
	"files": {"datasets", "describe", "ls"}}

// groupCommands are the allowed commands that have subcommands.
var groupCommands = map[string]bool{"ws": true, "api": true, "files": true}

// deniedOptions change the host, the credentials, or a local path.
var deniedOptions = map[string]bool{"--base-url": true, "--endpoint": true, "--api-key": true,
	"--profile": true, "--out": true, "--forward": true, "--every": true, "--cache-dir": true,
	"--dir": true, "-d": true, "--error-format": true}

const toolsJSON = `[
{"name": "search_commands",
 "description": "Search Massive REST endpoints, WebSocket channels, and flat-file datasets. Returns the matching CLI commands.",
 "inputSchema": {"type": "object", "required": ["query"], "properties": {
   "query": {"type": "string", "description": "Words to match, e.g. ` + "`short interest`" + `."}}}},
{"name": "describe_command",
 "description": "Show the arguments, options, filters, and response fields of one REST command.",
 "inputSchema": {"type": "object", "required": ["group", "command"], "properties": {
   "group": {"type": "string", "description": "Command group, e.g. ` + "`stocks`" + `."},
   "command": {"type": "string", "description": "Command name, e.g. ` + "`trades`" + `."}}}},
{"name": "run_command",
 "description": "Run one ` + "`massive`" + ` command and return its output. Pass the words after ` + "`massive`" + `, e.g. [\"stocks\", \"trades\", \"AAPL\", \"--limit\", \"5\"]. Use --fields and --limit to keep the output small. ` + "`plan`" + ` reports what the key can reach. A ` + "`ws`" + ` command stops after 20 events or 15 seconds unless the arguments set --count or --duration. The tool runs REST groups, ws, api, plan, and files datasets|describe|ls. It refuses options that change the host, the credentials, or a local path.",
 "inputSchema": {"type": "object", "required": ["args"], "properties": {
   "args": {"type": "array", "items": {"type": "string"}}}}}
]`

// mcpTools returns the tool list of the server.
func mcpTools() []any {
	v, err := jsonx.DecodeBytes([]byte(toolsJSON))
	if err != nil {
		panic("the MCP tool list is not valid JSON: " + err.Error())
	}
	return v.([]any)
}

// badCall is an error in the arguments of a tool call.
type badCall struct{ msg string }

func (e *badCall) Error() string { return e.msg }

func badCallf(format string, args ...any) error { return &badCall{fmt.Sprintf(format, args...)} }

// argument returns arguments[name]. A missing key is an error with the text of Python's KeyError.
func argument(arguments *jsonx.Object, name string) (any, error) {
	v, ok := arguments.Get(name)
	if !ok {
		return nil, badCallf("'%s'", name)
	}
	return v, nil
}

// toolArgv returns the CLI arguments for a tool call.
func toolArgv(name string, arguments *jsonx.Object, restGroups map[string]bool) ([]string, error) {
	switch name {
	case "search_commands":
		query, err := argument(arguments, "query")
		if err != nil {
			return nil, err
		}
		return append([]string{"api", "search"}, strings.Fields(pythonStr(query))...), nil
	case "describe_command":
		group, err := argument(arguments, "group")
		if err != nil {
			return nil, err
		}
		command, err := argument(arguments, "command")
		if err != nil {
			return nil, err
		}
		return []string{"api", "describe", pythonStr(group), pythonStr(command)}, nil
	case "run_command":
		return runArgv(arguments, restGroups)
	}
	return nil, badCallf("no tool %s", name)
}

// runArgv returns the CLI arguments of a run_command call, or an error when the call must not run.
func runArgv(arguments *jsonx.Object, restGroups map[string]bool) ([]string, error) {
	raw, err := argument(arguments, "args")
	if err != nil {
		return nil, err
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, badCallf("args must be an array of strings")
	}
	argv := make([]string, len(list))
	for i, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, badCallf("args must be an array of strings")
		}
		argv[i] = s
	}
	for _, a := range argv {
		if len([]rune(a)) > maxArgChars {
			return nil, badCallf("an argument is longer than %d characters", maxArgChars)
		}
	}
	if err := checkArgs(argv, restGroups); err != nil {
		return nil, err
	}
	if argv[0] != "ws" {
		return argv, nil
	}
	if err := checkStreamLimits(argv); err != nil {
		return nil, err
	}
	sub := ""
	if len(argv) > 1 {
		sub = argv[1]
	}
	if !contains(argv, "--count") && !contains(argv, "--duration") && sub != "list" && sub != "describe" {
		argv = append(argv, streamLimits...)
	}
	return argv, nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// pythonFloat parses text the way Python's float() does for the forms an agent sends.
func pythonFloat(text string) (float64, error) {
	return strconv.ParseFloat(strings.TrimSpace(text), 64)
}

// checkStreamLimits returns an error when --count or --duration is above the limits of a tool call.
func checkStreamLimits(argv []string) error {
	limits := map[string]float64{"--count": maxStreamCount, "--duration": maxStreamSecs}
	for i, arg := range argv {
		name, inline, _ := strings.Cut(arg, "=")
		limit, ok := limits[name]
		if !ok {
			continue
		}
		raw := inline
		if raw == "" && i+1 < len(argv) {
			raw = argv[i+1]
		}
		number, err := pythonFloat(raw)
		if err != nil {
			return badCallf("%s needs a number", name)
		}
		if !(number > 0 && number <= limit) {
			return badCallf("%s must be above 0 and at most %d", name, int(limit))
		}
	}
	return nil
}

// checkArgs returns an error when run_command must not run argv.
//
// The first word must be a REST group or an allowed command. Root options are
// refused, because they come before the first word.
func checkArgs(argv []string, restGroups map[string]bool) error {
	if len(argv) == 0 || strings.HasPrefix(argv[0], "-") {
		return badCallf("args must start with a command group, e.g. stocks")
	}
	group := argv[0]
	if subs, ok := allowedCommands[group]; ok {
		if subs != nil && (len(argv) < 2 || !contains(subs, argv[1])) {
			return badCallf("run_command runs only `%s %s`", group, strings.Join(subs, "|"))
		}
	} else if !restGroups[group] {
		return badCallf("run_command does not run `%s`", group)
	}
	if len(argv) >= 2 && argv[0] == "ws" && argv[1] == "replay" {
		return badCallf("run_command does not run `ws replay`: it reads local files")
	}
	for _, arg := range argv[1:] {
		name, _, _ := strings.Cut(arg, "=")
		if deniedOptions[name] {
			return badCallf("run_command does not accept %s", name)
		}
	}
	// Cobra skips an option such as --speed=2 when it looks for the subcommand,
	// so `ws --speed=2 replay` runs `ws replay`. In a command group, the second
	// word must be the subcommand, so that the checks above see the real command.
	if groupCommands[group] || restGroups[group] {
		if len(argv) >= 2 && strings.HasPrefix(argv[1], "-") {
			return badCallf("put the subcommand right after `%s`, before any option", group)
		}
	}
	return nil
}

// runnableGroups returns the REST groups that run_command runs.
func runnableGroups(registry []core.Entry) map[string]bool {
	out := map[string]bool{}
	for _, e := range registry {
		if !reservedGroups[e.Group] {
			out[e.Group] = true
		}
		if e.Legacy != nil && !reservedGroups[e.Legacy[0]] {
			out[e.Legacy[0]] = true // the old group names still run
		}
	}
	return out
}

// truncateChars returns text cut to limit characters, with a marker when it was cut.
func truncateChars(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + " [truncated]"
}

// invoke runs this binary with argv and returns the output text and whether the command failed.
func invoke(argv []string) (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "the command could not start: " + err.Error(), true
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, argv...)
	cmd.Env = append(os.Environ(), "MASSIVE_ERROR_FORMAT=json", "MASSIVE_OUTPUT=json")
	cmd.Stdin = nil // the null device
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return fmt.Sprintf("the command did not finish in %d seconds", int(runTimeout.Seconds())), true
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return "the command could not start: " + err.Error(), true
	}
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		text := strings.TrimSpace(stderr.String())
		if text == "" {
			text = strings.TrimSpace(stdout.String())
		}
		if text == "" {
			text = fmt.Sprintf("exit code %d", code)
		}
		return truncateChars(text, maxResultChars), true
	}
	out := stdout.String()
	if n := len([]rune(out)); n > maxResultChars {
		return fmt.Sprintf("the output is %d characters, more than the limit of %d. Run the command again "+
			"with --fields, --limit, or --max.", n, maxResultChars), true
	}
	return out, false
}

func rpcError(id any, code int, message string) *jsonx.Object {
	return object("jsonrpc", "2.0", "id", id, "error", object("code", code, "message", message))
}

// mcpServer answers JSON-RPC messages. run executes one CLI call.
type mcpServer struct {
	restGroups map[string]bool
	run        func(argv []string) (string, bool)
}

// handle returns the reply to one JSON-RPC message. It returns nil for a notification or a response.
func (s mcpServer) handle(message any) *jsonx.Object {
	msg, ok := message.(*jsonx.Object)
	if !ok {
		return rpcError(nil, -32600, "a message must be a JSON object; batches are not supported")
	}
	if !msg.Has("method") || !msg.Has("id") {
		return nil // a response from the client, or a notification
	}
	id, method := msg.Value("id"), msg.Value("method")
	methodName, isString := method.(string)
	if msg.Value("jsonrpc") != "2.0" || id == nil || !isString {
		return rpcError(id, -32600, "invalid request")
	}
	params := jsonx.NewObject()
	if raw, ok := msg.Get("params"); ok {
		obj, isObj := raw.(*jsonx.Object)
		if !isObj {
			return rpcError(id, -32602, "params must be an object")
		}
		params = obj
	}
	var result any
	switch methodName {
	case "initialize":
		version := protocolVersion
		if asked, ok := params.Value("protocolVersion").(string); ok && contains(supportedVersions, asked) {
			version = asked
		}
		result = object("protocolVersion", version, "capabilities", object("tools", jsonx.NewObject()),
			"serverInfo", object("name", "massive", "version", core.Version))
	case "ping":
		result = jsonx.NewObject()
	case "tools/list":
		result = object("tools", mcpTools())
	case "tools/call":
		reply, failure := s.call(params)
		if failure != nil {
			return rpcError(id, -32602, failure.Error())
		}
		result = reply
	default:
		return rpcError(id, -32601, "method not found: "+methodName)
	}
	return object("jsonrpc", "2.0", "id", id, "result", result)
}

// call runs one tools/call request. It returns an error for a protocol error.
func (s mcpServer) call(params *jsonx.Object) (*jsonx.Object, error) {
	name, isString := params.Value("name").(string)
	known := false
	for _, t := range mcpTools() {
		if isString && jsonx.String(t.(*jsonx.Object).Value("name")) == name {
			known = true
		}
	}
	if !known {
		return nil, fmt.Errorf("unknown tool: %s", pythonStr(params.Value("name")))
	}
	arguments := jsonx.NewObject()
	if raw := params.Value("arguments"); jsonx.Truthy(raw) {
		obj, ok := raw.(*jsonx.Object)
		if !ok {
			return nil, errors.New("arguments must be an object")
		}
		arguments = obj
	}
	var text string
	var failed bool
	argv, err := toolArgv(name, arguments, s.restGroups)
	if err != nil {
		text, failed = "bad tool call: "+err.Error(), true
	} else {
		text, failed = s.run(argv)
	}
	return object("content", []any{object("type", "text", "text", text)}, "isError", failed), nil
}

// serve reads one message per line from in and writes each reply to out.
func (s mcpServer) serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	for {
		line, readErr := reader.ReadString('\n')
		if strings.TrimSpace(line) != "" {
			var reply *jsonx.Object
			if message, err := jsonx.DecodeBytes([]byte(line)); err != nil {
				reply = rpcError(nil, -32700, "parse error")
			} else {
				reply = s.handle(message)
			}
			if reply != nil {
				if _, err := io.WriteString(out, pyDumps(reply, 0)+"\n"); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func mcpCommand(app *core.App) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run an MCP server on stdin and stdout, for agents that have no shell.",
		Long: "Run an MCP server on stdin and stdout, for agents that have no shell.\n\n" +
			"Client config: {\"command\": \"massive\", \"args\": [\"mcp\"]}. The server reads\n" +
			"the credentials the same way each command does.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			server := mcpServer{restGroups: runnableGroups(app.Registry), run: invoke}
			if err := server.serve(os.Stdin, os.Stdout); err != nil {
				core.Fail(err)
			}
		},
	}
}
