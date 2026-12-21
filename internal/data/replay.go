package data

// `massive ws replay`: play back a recorded stream.
//
//	massive ws crypto trades BTC-USD --duration 600 --out btc.ndjson.gz
//	massive ws replay btc.ndjson.gz --speed 10 --forward http://localhost:3000/hook
//
// The command reads a file of one JSON event per line (gzip for a .gz name) and
// sends each event to stdout, to a file, or to a URL, the same way `massive ws`
// does. The wait between two events is the gap between their timestamps divided
// by --speed. --max-gap caps a long gap, such as a market close.

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"iter"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// timeFields are the event time fields, in order: trade or quote time, then
// aggregate end and start.
var timeFields = []string{"t", "e", "s"}

// eventTime returns the event time in seconds and true. It returns false when
// the event has no time. A value above 1e17 is in nanoseconds, a value above
// 1e11 is in milliseconds, and a smaller value is in seconds.
func eventTime(event *jsonx.Object) (float64, bool) {
	for _, name := range timeFields {
		value, ok := jsonx.Float(event.Value(name))
		if !ok || value <= 0 {
			continue
		}
		switch {
		case value > 1e17:
			return value / 1e9, true
		case value > 1e11:
			return value / 1e3, true
		}
		return value, true
	}
	return 0, false
}

// readEvents returns the events of the file at path. It skips a line that is not
// a JSON object. When the whole file is read, it prints a warning with the number
// of skipped lines. A read error stops the events with a warning.
func readEvents(path string) iter.Seq[*jsonx.Object] {
	return func(yield func(*jsonx.Object) bool) {
		skipped := 0
		stopped := func(err error) { core.Warn("stopped reading %s: %v", path, err) }
		f, err := os.Open(path)
		if err != nil {
			stopped(err)
			return
		}
		defer f.Close()
		var r io.Reader = f
		if strings.HasSuffix(path, ".gz") {
			gz, err := gzip.NewReader(f)
			if err != nil {
				stopped(err)
				return
			}
			defer gz.Close()
			r = gz
		}
		br := bufio.NewReaderSize(r, 1<<16)
		for {
			line, err := br.ReadString('\n')
			if strings.TrimSpace(line) != "" {
				v, derr := jsonx.DecodeBytes([]byte(line))
				obj, ok := v.(*jsonx.Object)
				if derr != nil || !ok {
					skipped++
				} else if !yield(obj) {
					return
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				stopped(err)
				break
			}
		}
		if skipped > 0 {
			core.Warn("skipped %d lines that are not JSON objects", skipped)
		}
	}
}

// waits returns each event with the seconds to wait before it. The wait is
// the time gap to the previous timed event divided by speed, at most maxGap.
// A speed of 0 gives no waits.
func waits(events iter.Seq[*jsonx.Object], speed, maxGap float64) iter.Seq2[*jsonx.Object, float64] {
	return func(yield func(*jsonx.Object, float64) bool) {
		var previous float64
		havePrevious := false
		for event := range events {
			moment, timed := eventTime(event)
			gap := 0.0
			if speed != 0 && timed && havePrevious {
				gap = math.Min(math.Max(moment-previous, 0)/speed, maxGap)
			}
			if timed {
				previous, havePrevious = moment, true
			}
			if !yield(event, gap) {
				return
			}
		}
	}
}

// checkReplayPath exits with a usage error when path is not a file.
func checkReplayPath(path string) {
	info, err := os.Stat(path)
	if err != nil {
		core.Dief(core.ExitUsage, "error: Invalid value for 'PATH': File %s does not exist.", pyRepr(path))
	}
	if info.IsDir() {
		core.Dief(core.ExitUsage, "error: Invalid value for 'PATH': File %s is a directory.", pyRepr(path))
	}
}

func replayCommand() *cobra.Command {
	var (
		speed, maxGap        float64
		count                int
		fields, forward, out string
	)
	cmd := &cobra.Command{
		Use:   "replay PATH",
		Short: "Play back a file recorded with `massive ws --out`.",
		Long: "Play back a file recorded with `massive ws --out`.\n\n" +
			"Each event keeps its place in time: the wait between two events is their " +
			"timestamp gap divided by --speed, at most --max-gap seconds. Ctrl-C stops " +
			"the playback and exits 130.",
		Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			path := args[0]
			checkReplayPath(path)
			if speed < 0 {
				core.Die("error: --speed must be 0 or more.", core.ExitUsage)
			}
			if maxGap < 0 {
				core.Die("error: --max-gap must be 0 or more.", core.ExitUsage)
			}
			if cmd.Flags().Changed("count") && count < 1 {
				core.Die("error: --count must be 1 or more.", core.ExitUsage)
			}
			core.CheckForward("--forward", forward)
			if out != "" && samePath(out, path) {
				core.Die("error: --out must not be the file that is played back.", core.ExitError)
			}
			keep := core.ParseFields(fields)
			ctx, stop := interruptContext()
			defer stop()
			s := mustOpenSink(out, forward)
			sent, code := 0, 0
			var err error
			for event, gap := range waits(readEvents(path), speed, maxGap) {
				if gap > 0 && !sleep(ctx, time.Duration(gap*float64(time.Second))) {
					code = core.ExitInterrupt
					break
				}
				if ctx.Err() != nil {
					code = core.ExitInterrupt
					break
				}
				var line any = event
				if keep != nil {
					line = core.Project(event, keep)
				}
				if err = s.write(dumps(line, 0)); err != nil {
					break
				}
				sent++
				if count > 0 && sent >= count {
					break
				}
			}
			closeSink(s, err)
			if code == 0 {
				checkForwarded(s)
			}
			printRecorded(out, sent)
			if code != 0 {
				os.Exit(code)
			}
		},
	}
	f := cmd.Flags()
	f.Float64Var(&speed, "speed", 1.0, "Playback speed: 1 is real time, 10 is ten times faster, 0 is no waits.")
	f.Float64Var(&maxGap, "max-gap", 5.0, "Longest wait between two events, in seconds.")
	f.IntVar(&count, "count", 0, "Stop after N events.")
	f.StringVar(&fields, "fields", "", "Comma-separated fields to keep.")
	f.StringVar(&forward, "forward", "", "Also POST each event as JSON to this `URL`, e.g. http://localhost:3000/hook.")
	f.StringVar(&out, "out", "", "Append the events to this `FILE`, not stdout. A .gz name gives gzip.")
	return cmd
}

// samePath reports whether a and b are the same absolute path.
func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && absA == absB
}
