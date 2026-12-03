package bubble

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/browser"
)

// TestShowChangesTheEditor runs one block with two editors, as a host with
// tabs does: Show puts the other one on screen, keys go to the one shown,
// and each keeps its own text.
func TestShowChangesTheEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a browser")
	}
	if _, err := browser.Find(); err != nil {
		t.Skip(err)
	}
	t.Setenv("SLATE_CELL", "")
	rec := &recorder{}
	m, err := Open(Config{Options: slate.Options{Markdown: "first"}, Painter: rec, Private: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	first := m.Editor()
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	m.SetRect(0, 1, 30, 6)
	m.Update(cellMsg{9, 18})

	second, err := m.NewEditor(slate.Options{Markdown: "second"})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	ctx := context.Background()
	text := func(ed *slate.Editor) string {
		md, err := ed.Markdown(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return md
	}
	// frame waits until the editor has a picture to draw.
	frame := func(ed *slate.Editor) {
		t.Helper()
		select {
		case <-ed.Updates():
		case <-time.After(10 * time.Second):
			t.Fatal("no frame arrived")
		}
	}
	key := func(r rune) { m.Update(tea.KeyPressMsg{Code: r, Text: string(r)}) }

	key('a')
	if got := text(first); got != "afirst" {
		t.Fatalf("the first editor holds %q", got)
	}

	if cmd := m.Show(second); cmd == nil || m.Editor() != second {
		t.Fatal("Show did not change the editor")
	}
	if m.Show(second) != nil {
		t.Error("Show of the editor on screen should do nothing")
	}
	// A frame of the editor shown before draws nothing.
	draws := len(rec.at)
	if cmd := m.Update(updateMsg(0)); cmd != nil || len(rec.at) != draws {
		t.Error("a wait on the first editor drew after Show")
	}
	// The second editor took the block's place and size, and draws there.
	text(second)
	frame(second)
	m.Update(redrawMsg(m.redraws))
	if len(rec.at) != draws+1 || rec.at[draws] != (Rect{X: 0, Y: 1, W: 30, H: 6}) {
		t.Fatalf("after Show the block drew %v", rec.at[draws:])
	}
	key('b')
	if a, b := text(first), text(second); a != "afirst" || b != "bsecond" {
		t.Fatalf("after a key in the second editor: %q and %q", a, b)
	}

	// Back again: the first editor has its text and its own undo history.
	m.Show(first)
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if a, b := text(first), text(second); a != "first" || b != "bsecond" {
		t.Fatalf("after undo in the first editor: %q and %q", a, b)
	}
}
