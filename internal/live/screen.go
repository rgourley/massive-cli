package live

import (
	"errors"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/rgourley/massive-cli/internal/core"
)

// A live screen is a full-screen view in the alternate screen. It draws the
// data, loads the data again every interval, and reads keys: q quits, r loads
// again, and Ctrl-C exits 130. The shell screen comes back unchanged at the end.
//
// The data loads off the UI loop. A load returns a function that applies the
// result on the UI loop, so draw and apply never run at the same time.

// apply changes the screen data. It runs on the UI loop.
type apply func()

// job does slow work, such as a request, off the UI loop.
type job func() apply

// move is the work of a key such as an arrow. Its result reports whether the data must load again.
type move func() func() bool

// liveScreen is the setup of one live screen.
type liveScreen struct {
	// draw returns the lines of the data for a screen of width x height cells.
	draw func(width, height int) []string
	// load runs on the UI loop and returns the job that loads the data.
	load     func() job
	keys     map[string]func() move
	interval time.Duration
	footer   string
}

type tickMsg int
type loadedMsg apply
type movedMsg func() bool

type screenModel struct {
	s             *liveScreen
	width, height int
	busy          bool
	gen           int
	interrupted   bool
}

func (m *screenModel) Init() tea.Cmd { return m.tick() }

func (m *screenModel) tick() tea.Cmd {
	gen := m.gen
	return tea.Tick(m.s.interval, func(time.Time) tea.Msg { return tickMsg(gen) })
}

// reload starts a load, unless a load runs already.
func (m *screenModel) reload() tea.Cmd {
	if m.busy {
		return nil
	}
	m.busy = true
	work := m.s.load()
	return func() tea.Msg { return loadedMsg(work()) }
}

func (m *screenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		key := msg.String()
		switch key {
		case "q", "Q":
			return m, tea.Quit
		case "ctrl+c":
			m.interrupted = true
			return m, tea.Quit
		case "r", "R":
			return m, m.reload()
		}
		if start, ok := m.s.keys[key]; ok && !m.busy {
			work := start()
			return m, func() tea.Msg { return movedMsg(work()) }
		}
	case tickMsg:
		if int(msg) == m.gen {
			return m, m.reload()
		}
	case loadedMsg:
		msg()
		m.busy = false
		m.gen++
		return m, m.tick()
	case movedMsg:
		if msg() {
			return m, m.reload()
		}
	}
	return m, nil
}

func (m *screenModel) View() tea.View {
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		w, h = termSize(100, 30)
	}
	v := tea.NewView(strings.Join(frame(m.s.draw(w, h-2), m.s.footer, h, screenColor()), "\n"))
	v.AltScreen = true
	return v
}

// frame returns the screen lines: the drawn lines, a blank line, and the footer, cut to height lines.
func frame(lines []string, footer string, height int, p pen) []string {
	out := append(append([]string{}, lines...), "", p.paint(footer, dim))
	if height > 0 && len(out) > height {
		out = out[:height]
	}
	return out
}

// runScreen shows the live screen until q or Ctrl-C. Ctrl-C exits 130.
func runScreen(s *liveScreen) {
	m := &screenModel{s: s}
	_, err := tea.NewProgram(m).Run()
	if errors.Is(err, tea.ErrInterrupted) || m.interrupted {
		os.Exit(core.ExitInterrupt)
	}
	if err != nil {
		core.Die("error: the live screen failed: "+err.Error(), core.ExitError)
	}
}
