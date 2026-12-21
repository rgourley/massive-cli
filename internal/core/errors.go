// Package core holds what every command shares: exit codes and errors,
// credentials, dates, the HTTP client, output formats, and the OpenAPI registry.
package core

import (
	"fmt"
	"os"
	"strings"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

// Version is the CLI version. The release build sets it with -ldflags.
var Version = "0.1.0"

// UserAgent is the User-Agent header of every request.
func UserAgent() string { return "massive-cli/" + Version }

// Exit codes. Agents and scripts branch on them.
const (
	ExitOK        = 0
	ExitError     = 1
	ExitUsage     = 2
	ExitRateLimit = 3
	ExitAuth      = 4
	ExitNetwork   = 5
	ExitInterrupt = 130
)

var errorKinds = map[int]string{
	ExitError: "error", ExitUsage: "usage", ExitRateLimit: "rate_limited",
	ExitAuth: "auth", ExitNetwork: "network",
}

// Detail is an extra field of a JSON error, for example the HTTP status.
type Detail struct {
	Key   string
	Value any
}

// JSONErrors reports whether MASSIVE_ERROR_FORMAT=json.
func JSONErrors() bool {
	return strings.EqualFold(os.Getenv("MASSIVE_ERROR_FORMAT"), "json")
}

// usageLine is the usage line of the running command, e.g. "massive chart SYMBOL... [RANGE] [flags]".
var usageLine string

// SetUsage records the usage line of the running command. A usage error prints it.
func SetUsage(line string) { usageLine = line }

// Die prints msg on stderr with PrintError and exits with code.
func Die(msg string, code int, details ...Detail) {
	PrintError(msg, code, details...)
	os.Exit(code)
}

// PrintError prints msg on stderr and does not exit. A command uses it when it
// must print more output after the error, for example a summary line.
//
// With MASSIVE_ERROR_FORMAT=json the error is one JSON object. A detail with
// a nil value or a zero value is left out.
func PrintError(msg string, code int, details ...Detail) {
	if JSONErrors() {
		body := jsonx.NewObject()
		body.Set("error", kindOf(code))
		body.Set("message", strings.TrimPrefix(msg, "error: "))
		body.Set("exit_code", code)
		for _, d := range details {
			if d.Value == nil || d.Value == 0 || d.Value == "" {
				continue
			}
			body.Set(d.Key, d.Value)
		}
		if code == ExitUsage && usageLine != "" {
			body.Set("usage", usageLine)
		}
		fmt.Fprintln(os.Stderr, jsonx.MustMarshal(body, 0))
		return
	}
	fmt.Fprintln(os.Stderr, msg)
	if code == ExitUsage && usageLine != "" && !strings.Contains(msg, "--help") {
		fmt.Fprintln(os.Stderr, "Usage: "+usageLine)
	}
}

// Dief is Die with a format string.
func Dief(code int, format string, args ...any) {
	Die(fmt.Sprintf(format, args...), code)
}

// Warn prints a warning line on stderr.
func Warn(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "warning: "+format+"\n", args...)
}

// Note prints a note line on stderr.
func Note(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "note: "+format+"\n", args...)
}

func kindOf(code int) string {
	if k, ok := errorKinds[code]; ok {
		return k
	}
	return "error"
}
