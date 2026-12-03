package bubble

import (
	"os"
	"sync"

	"github.com/lawsmd/slate"
)

// Terminal is a terminal emulator whose settings slate can read. No escape
// sequence reports a terminal's font or its colour scheme, and a host that
// is Mute passes no colour query either, so Open takes what it can from the
// settings of the terminal the program runs in.
type Terminal struct {
	// Name is the terminal's name, such as "Windows Terminal".
	Name string
	// Detect reports whether the program's output is shown by this
	// terminal, as far as the environment tells.
	Detect func() bool
	// Theme returns the colours and the code font that the terminal's
	// settings give. ok is false when they cannot be read. In a host that
	// is not Mute the terminal reports its background and foreground
	// itself, and those of Theme are left out.
	Theme func() (t slate.Theme, ok bool)
}

var (
	terminalsMu sync.Mutex
	terminals   = []Terminal{
		{
			Name:   "Windows Terminal",
			Detect: func() bool { return os.Getenv("WT_SESSION") != "" },
			Theme:  slate.WindowsTerminalTheme,
		},
	}
)

// RegisterTerminal adds a terminal that Open looks for before the ones slate
// knows. A program calls it at start, before the first Open.
func RegisterTerminal(t Terminal) {
	terminalsMu.Lock()
	defer terminalsMu.Unlock()
	terminals = append([]Terminal{t}, terminals...)
}

// findTerminal returns the terminal the program runs in. In a pane of a mute
// host the environment is often the multiplexer's own and names no
// terminal. The first terminal whose settings can be read is taken then: it
// is installed on this machine, and the multiplexer runs in something.
func findTerminal(mute bool) (Terminal, bool) {
	terminalsMu.Lock()
	list := append([]Terminal(nil), terminals...)
	terminalsMu.Unlock()
	for _, t := range list {
		if t.Detect() {
			return t, true
		}
	}
	if mute {
		for _, t := range list {
			if _, ok := t.Theme(); ok {
				return t, true
			}
		}
	}
	return Terminal{}, false
}

// TerminalTheme returns the colours and the code font from the settings of
// the terminal the program runs in. ok is false when slate knows no terminal
// here or cannot read its settings.
func TerminalTheme() (t slate.Theme, ok bool) {
	if term, found := findTerminal(true); found {
		return term.Theme()
	}
	return slate.Theme{}, false
}
