package core

import (
	"strings"
	"testing"
)

// TestEveryEndpointIsPlaced fails when the built-in spec has an endpoint that
// commandTree does not place. Add the endpoint to commandTree with its group,
// name, and one-line description, or with nil to hide it.
func TestEveryEndpointIsPlaced(t *testing.T) {
	for _, e := range BuildRegistry(LoadSpec()) {
		if !Placed(e.Path) {
			t.Errorf("%s has no place in commandTree. It shows as `massive %s`.", e.Path, e.FullCommand())
		}
	}
}

// TestTreeNamesAreUnique fails when two commands have the same words, or when
// a placed path is not in the built-in spec.
func TestTreeNamesAreUnique(t *testing.T) {
	registry := BuildRegistry(LoadSpec())
	seen := map[string]string{}
	paths := map[string]bool{}
	for _, e := range registry {
		paths[e.Path] = true
		key := e.FullCommand()
		if other, dup := seen[key]; dup {
			t.Errorf("`massive %s` is both %s and %s", key, other, e.Path)
		}
		seen[key] = e.Path
		if !e.Hidden && e.Short == "" {
			t.Errorf("`massive %s` has no one-line description", key)
		}
		if len(e.Short) > 60 {
			t.Errorf("the description of `massive %s` is longer than 60 characters", key)
		}
	}
	for path := range commandTree {
		if !paths[path] {
			t.Errorf("commandTree places %s, which is not in the built-in spec", path)
		}
	}
	for key := range GroupShorts {
		if _, ok := seen[key]; ok {
			t.Errorf("%q is a group and a command", key)
		}
		if !strings.Contains(strings.Join(keysOf(seen), "\n")+"\n", key+" ") {
			t.Errorf("GroupShorts has %q, which has no commands", key)
		}
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestExampleArgsNameCommands fails when ExampleArgs has a command that does not exist.
func TestExampleArgsNameCommands(t *testing.T) {
	have := map[string]bool{}
	for _, e := range BuildRegistry(LoadSpec()) {
		have[e.FullCommand()] = true
	}
	for name := range ExampleArgs {
		if !have[name] {
			t.Errorf("ExampleArgs has %q, which is not a command", name)
		}
	}
}
