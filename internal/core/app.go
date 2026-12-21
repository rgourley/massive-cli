package core

import "github.com/rgourley/massive-cli/internal/jsonx"

// App is what the hand-written commands get from the root: the active spec and its REST commands.
type App struct {
	Spec     *jsonx.Object
	Registry []Entry
}
