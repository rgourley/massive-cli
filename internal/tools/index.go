package tools

import (
	"strings"

	"github.com/rgourley/massive-cli/internal/assets"
	"github.com/rgourley/massive-cli/internal/core"
)

// Match is one search result: a command after `massive` and its one-line summary.
type Match struct {
	Command string
	Summary string
}

// Index finds commands from words. It holds the REST commands, the WebSocket
// channels, the flat-file datasets, and the hand-written commands.
type Index struct {
	entries []searchEntry
	first   []Match
}

// NewIndex returns the index of the commands of app. first are the hand-written
// commands in display order. Find returns them for an empty query.
func NewIndex(app *core.App, first []Match) *Index {
	ix := &Index{first: first}
	for _, m := range first {
		ix.entries = append(ix.entries, searchEntry{Kind: "command", Command: m.Command, Summary: m.Summary})
	}
	for _, e := range app.Registry {
		if !e.Hidden {
			ix.entries = append(ix.entries, restEntry(e))
		}
	}
	ix.entries = append(ix.entries, catalogEntries(core.LoadCatalog(assets.Catalog))...)
	return ix
}

// Find returns the commands that match query, the best match first.
func (ix *Index) Find(query string) []Match {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return ix.first
	}
	found := search(ix.entries, words)
	out := make([]Match, len(found))
	for i, e := range found {
		out[i] = Match{Command: e.Command, Summary: e.Summary}
	}
	return out
}
