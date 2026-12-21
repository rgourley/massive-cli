// Package login is `massive login`: a browser sign-in that stores the API key
// in the system keychain, with no copy and paste.
//
// The flow:
//
//  1. The CLI listens on 127.0.0.1 on a free port and makes a random state value.
//  2. The CLI opens <dashboard>/cli-auth?port=PORT&state=STATE&client=NAME in the browser.
//  3. The user signs in to the dashboard and approves the CLI.
//  4. The dashboard page sends a form POST (a top-level navigation, so no CORS)
//     to http://127.0.0.1:PORT/callback with the fields state, api_key, and,
//     when the plan has flat files, key_id. The key never goes in a URL, so it
//     is not in the browser history.
//  5. The CLI accepts the POST only when the state matches and the Origin header
//     is the dashboard origin. It stores the key, answers with a page that says
//     the user can close the tab, and stops listening.
//
// For flat files, the S3 access key ID is the key_id and the S3 secret is the API key.
package login

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
)

// DefaultDashboard is the dashboard that approves the sign-in. MASSIVE_DASHBOARD_URL changes it,
// for example to a staging dashboard.
const DefaultDashboard = "https://massive.com/dashboard"

const waitLimit = 5 * time.Minute

// Credentials are what the dashboard sends back.
type Credentials struct {
	APIKey string
	KeyID  string
}

// dashboard returns the dashboard URL: MASSIVE_DASHBOARD_URL, else DefaultDashboard.
func dashboard() string {
	if v := os.Getenv("MASSIVE_DASHBOARD_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return DefaultDashboard
}

// origin returns the scheme and host of a URL, e.g. https://massive.com.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// newState returns a random value that ties the callback to this sign-in.
func newState() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		core.Dief(core.ExitError, "error: no random source: %v", err)
	}
	return hex.EncodeToString(b)
}

// AuthURL returns the dashboard page that approves the CLI.
func AuthURL(base string, port int, state, client string) string {
	q := url.Values{"port": {fmt.Sprint(port)}, "state": {state}, "client": {client}}
	return base + "/cli-auth?" + q.Encode()
}

// callbackHandler returns the handler of /callback. It sends the credentials to got once.
func callbackHandler(state, allowedOrigin string, got chan<- Credentials) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Origin") != allowedOrigin {
			http.Error(w, "this sign-in comes from another site", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("state")), []byte(state)) != 1 {
			http.Error(w, "this sign-in is for another terminal session. Run `massive login` again.", http.StatusForbidden)
			return
		}
		key := strings.TrimSpace(r.PostForm.Get("api_key"))
		if key == "" {
			http.Error(w, "no API key in the request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, donePage)
		select {
		case got <- Credentials{APIKey: key, KeyID: strings.TrimSpace(r.PostForm.Get("key_id"))}:
		default: // a second POST after the first one changes nothing
		}
	}
}

var donePage = `<!doctype html><meta charset="utf-8"><title>massive CLI</title>
<body style="font:16px system-ui;margin:15vh auto;max-width:28rem;text-align:center">
<h1 style="font-size:1.4rem">You are signed in to the massive CLI.</h1>
<p>You can close this tab and go back to the terminal.</p></body>`

// openBrowser opens target in the default browser.
func openBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	}
	return exec.Command("xdg-open", target).Start()
}

// Wait listens for the callback and returns the credentials. It stops at
// the wait limit or Ctrl-C. show is called with the URL to open.
func Wait(base string, show func(authURL string)) (Credentials, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Credentials{}, fmt.Errorf("could not listen on 127.0.0.1: %w", err)
	}
	state := newState()
	got := make(chan Credentials, 1)
	mux := http.NewServeMux()
	mux.Handle("/callback", callbackHandler(state, origin(base), got))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Shutdown(context.Background())

	host, _ := os.Hostname()
	show(AuthURL(base, ln.Addr().(*net.TCPAddr).Port, state, "massive-cli on "+host))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	select {
	case c := <-got:
		return c, nil
	case <-stop:
		return Credentials{}, errInterrupted
	case <-time.After(waitLimit):
		return Credentials{}, fmt.Errorf("no sign-in after %s", waitLimit)
	}
}

var errInterrupted = errors.New("interrupted")

// Command returns `massive login`.
func Command() *cobra.Command {
	var noBrowser, useFile bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with the browser and store the API key in the keychain.",
		Long: "Sign in with the browser and store the API key in the keychain. No copy and paste.\n\n" +
			"The CLI opens the Massive dashboard, you approve the CLI there, and the dashboard sends the key " +
			"to this terminal on 127.0.0.1. When your plan has flat files, the S3 credentials are stored too. " +
			"--profile NAME stores the key under that profile.\n\n" +
			"The browser must run on this machine, because the dashboard sends the key to 127.0.0.1. " +
			"--no-browser prints the URL to open yourself. For a server or CI, use `massive config set` " +
			"or MASSIVE_API_KEY.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			base := dashboard()
			creds, err := Wait(base, func(authURL string) {
				fmt.Fprintln(os.Stderr, "Opening the Massive dashboard to approve this terminal:")
				fmt.Fprintln(os.Stderr, "  "+authURL)
				if noBrowser {
					return
				}
				if err := openBrowser(authURL); err != nil {
					fmt.Fprintf(os.Stderr, "Could not open a browser (%v). Open the URL above.\n", err)
				}
				fmt.Fprintln(os.Stderr, "Waiting for the sign-in. Ctrl-C cancels.")
			})
			if errors.Is(err, errInterrupted) {
				os.Exit(core.ExitInterrupt)
			}
			if err != nil {
				core.Dief(core.ExitAuth, "error: %v. Run `massive login` again, or `massive config set`.", err)
			}
			store(creds, useFile)
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "Print the URL and do not open a browser.")
	cmd.Flags().BoolVar(&useFile, "file", false, "Store in the config file (mode 0600), not the system keychain.")
	return cmd
}

// store saves the credentials, checks the key with one request, and prints the result.
func store(c Credentials, useFile bool) {
	fields := []core.Field{{Name: "api_key", Value: c.APIKey}}
	if c.KeyID != "" {
		fields = append(fields, core.Field{Name: "s3_access_key_id", Value: c.KeyID},
			core.Field{Name: "s3_secret_access_key", Value: c.APIKey})
	}
	where, err := core.SaveSecrets(fields, useFile)
	if err != nil {
		core.Dief(core.ExitError, "error: could not save the key: %v", err)
	}
	if _, err := core.NewClient(c.APIKey, core.DefaultBase).Get("/v1/marketstatus/now", nil); err != nil {
		core.Dief(core.ExitAuth, "error: the key was saved to %s, but the API refused it: %v", where, err)
	}
	extra := ""
	if c.KeyID != "" {
		extra = " and the S3 flat-file credentials"
	}
	fmt.Printf("Signed in. Saved the API key%s to %s (profile %s).\n", extra, where, core.ProfileName())
}
