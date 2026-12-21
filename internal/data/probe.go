package data

import "fmt"

// ProbeStream subscribes to each of params on one WebSocket connection to url.
// It returns the access (ok, refused, unavailable, or error) and a message.
// It never exits. `massive doctor` uses it.
func ProbeStream(url, key string, params []string) (string, string) {
	access, message, _ := probe(url, key, params)
	if message == nil {
		return access, ""
	}
	return access, fmt.Sprint(message)
}

// ProbeFiles lists the top of the flat-file bucket. It returns the access
// (ok, refused, no_credentials, or error) and a message. It never exits.
// `massive doctor` uses it.
func ProbeFiles() (string, string) {
	r := probeFiles(defaultEndpoint)
	return fmt.Sprint(r.Value("access")), fmt.Sprint(r.Value("message"))
}
