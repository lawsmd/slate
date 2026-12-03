package bubble

import (
	"testing"
	"time"

	"github.com/lawsmd/slate"
)

func TestBlockActsOnItsOwnMessagesOnly(t *testing.T) {
	// A covered block draws nothing, so neither model needs an editor.
	a := &Model{paint: &recorder{}, covered: true, moving: true, redraws: 1}
	b := &Model{paint: &recorder{}, covered: true, moving: true, redraws: 1}
	a.Update(b.own(redrawMsg(1)))
	if !a.moving {
		t.Fatal("a block took the redraw of another block")
	}
	a.Update(a.own(redrawMsg(1)))
	if a.moving {
		t.Fatal("a block did not take its own redraw")
	}
	if !b.moving {
		t.Fatal("a message given to one block changed the other")
	}
}

func TestThemeWatchBelongsToItsBlockAndStopsWithIt(t *testing.T) {
	every := themeEvery
	themeEvery = time.Millisecond
	defer func() { themeEvery = every }()

	reads := 0
	read := func() (slate.Theme, bool) {
		reads++
		return slate.Theme{}, true
	}
	watched := func() *Model {
		return &Model{paint: &recorder{}, done: make(chan struct{}), owned: true, mute: true, term: Terminal{Theme: read}}
	}
	a, b := watched(), watched()

	msg := a.watchTheme()()
	if msg == nil || reads != 1 {
		t.Fatalf("the watch read the settings %d times and returned %v", reads, msg)
	}
	// Each block a host opens gets every message. One that took the watch
	// of another would start a second watch of its own.
	if cmd := b.Update(msg); cmd != nil {
		t.Fatal("a block went on with the watch of another block")
	}
	if cmd := a.Update(msg); cmd == nil {
		t.Fatal("a block did not go on with its own watch")
	}

	close(a.done)
	if msg := a.watchTheme()(); msg != nil || reads != 1 {
		t.Fatalf("a closed block read the settings: %d reads, %v", reads, msg)
	}
}

func TestBackground(t *testing.T) {
	m := &Model{}
	if got := m.Background(); got != "" {
		t.Fatalf("a block that knows no colour reports %q", got)
	}
	m.terminal.Background = "#101010"
	if got := m.Background(); got != "#101010" {
		t.Errorf("with the terminal's settings read: %q", got)
	}
	m.reported.Background = "#202020"
	if got := m.Background(); got != "#202020" {
		t.Errorf("with the terminal's own report: %q", got)
	}
	m.custom.Background = "#303030"
	if got := m.Background(); got != "#303030" {
		t.Errorf("with a colour the host set: %q", got)
	}
}
