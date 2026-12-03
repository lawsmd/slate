package bubble

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
)

func TestTranslate(t *testing.T) {
	for _, c := range []struct {
		name string
		in   tea.KeyPressMsg
		key  slate.Key
		text string
		ok   bool
	}{
		{"a letter", tea.KeyPressMsg{Code: 'a', Text: "a"}, slate.Key{Name: "a", Text: "a"}, "", true},
		{"a capital keeps no shift", tea.KeyPressMsg{Code: 'a', Text: "A", Mod: tea.ModShift},
			slate.Key{Name: "A", Text: "A"}, "", true},
		{"a named key", tea.KeyPressMsg{Code: tea.KeyEnter}, slate.Key{Name: "Enter"}, "", true},
		{"a named key with shift", tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift},
			slate.Key{Name: "ArrowLeft", Mod: slate.Shift}, "", true},
		{"space", tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, slate.Key{Name: " "}, "", true},
		{"a shortcut", tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}, slate.Key{Name: "b", Mod: slate.Ctrl}, "", true},
		{"ctrl+backspace as the terminal sends it", tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl},
			slate.Key{Name: "Backspace", Mod: slate.Ctrl}, "", true},
		{"the shell's delete-word key", tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl},
			slate.Key{Name: "Backspace", Mod: slate.Ctrl}, "", true},
		{"composed input", tea.KeyPressMsg{Text: "æ—¥æœ¬"}, slate.Key{}, "æ—¥æœ¬", false},
		{"a key with no use", tea.KeyPressMsg{Code: tea.KeyF13}, slate.Key{}, "", false},
	} {
		key, text, ok := translate(c.in)
		if key != c.key || text != c.text || ok != c.ok {
			t.Errorf("%s: got %+v, %q, %v; want %+v, %q, %v", c.name, key, text, ok, c.key, c.text, c.ok)
		}
	}
}

func TestStdoutPainterKeepsTheHostsCells(t *testing.T) {
	at, ok := stdout{}.Place(100, 40, Rect{X: 1, Y: 2, W: 30, H: 10})
	if !ok || at != (Rect{X: 1, Y: 2, W: 30, H: 10}) {
		t.Fatalf("got %+v, %v", at, ok)
	}
}

// plainShell clears what the hosts slate knows look for, and puts the list
// of hosts back after the test.
func plainShell(t *testing.T) {
	for _, env := range []string{"TMUX", "ZELLIJ", "HERDR_ENV", "HERDR_PANE_ID", "SLATE_FORCE"} {
		t.Setenv(env, "")
	}
	saved := append([]Host(nil), hosts...)
	t.Cleanup(func() { hosts = saved })
}

func TestFindPainterInAPlainTerminal(t *testing.T) {
	plainShell(t)
	p, h, err := findPainter()
	if _, ok := p.(stdout); !ok || h.Name != "" || err != nil {
		t.Fatalf("got %T, %q, %v", p, h.Name, err)
	}
}

func TestFindPainterRefusesAHostThatDropsTheImage(t *testing.T) {
	for env, name := range map[string]string{"TMUX": "tmux", "ZELLIJ": "Zellij"} {
		plainShell(t)
		t.Setenv(env, "1")
		_, h, err := findPainter()
		if !errors.Is(err, ErrNoImage) || h.Name != name || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: got %q, %v", env, h.Name, err)
		}
		t.Setenv("SLATE_FORCE", "1")
		p, _, err := findPainter()
		if _, ok := p.(stdout); !ok || err != nil {
			t.Errorf("%s with SLATE_FORCE: got %T, %v", env, p, err)
		}
		t.Setenv(env, "")
	}
}

func TestFindPainterKnowsHerdr(t *testing.T) {
	plainShell(t)
	for _, h := range hosts {
		if h.Name != "Herdr" {
			continue
		}
		if h.Detect() || !h.Mute {
			t.Fatalf("outside Herdr: detected %v, mute %v", h.Detect(), h.Mute)
		}
		t.Setenv("HERDR_ENV", "1")
		t.Setenv("HERDR_PANE_ID", "w1:p1")
		if !h.Detect() {
			t.Fatal("not detected in a Herdr pane")
		}
		return
	}
	t.Fatal("no host named Herdr")
}

// fakePainter stands for the painter of a multiplexer slate does not know.
type fakePainter struct{ stdout }

func TestRegisteredHostComesFirst(t *testing.T) {
	plainShell(t)
	t.Setenv("TMUX", "1")
	Register(Host{
		Name:   "fake",
		Detect: func() bool { return true },
		Open:   func() (Painter, error) { return fakePainter{}, nil },
		Mute:   true,
	})
	p, h, err := findPainter()
	if _, ok := p.(fakePainter); !ok || h.Name != "fake" || !h.Mute || err != nil {
		t.Fatalf("got %T, %+v, %v", p, h.Name, err)
	}
}

func TestAHostsOwnErrorIsNotForced(t *testing.T) {
	plainShell(t)
	t.Setenv("SLATE_FORCE", "1")
	Register(Host{
		Name:   "fake",
		Detect: func() bool { return true },
		Open:   func() (Painter, error) { return nil, errors.New("no pipe") },
	})
	if _, _, err := findPainter(); err == nil || !strings.Contains(err.Error(), "inside fake: no pipe") {
		t.Fatalf("got %v", err)
	}
}

// outside stands for a painter that writes to another screen than the one
// the host's terminal answers for.
type outside struct{ stdout }

func (outside) Detached() bool             { return true }
func (outside) CellSize() (int, int, bool) { return 10, 20, true }

func TestCellSizeComesFromWhereTheImageIsDrawn(t *testing.T) {
	t.Setenv("SLATE_CELL", "")
	plain, detached := &Model{paint: stdout{}}, &Model{paint: outside{}}
	if !plain.asksTerminal() {
		t.Error("the default painter does not ask the terminal")
	}
	if msg := plain.cellSize()(); msg != nil {
		t.Errorf("the default painter reported %v", msg)
	}
	if detached.asksTerminal() {
		t.Error("a detached painter takes the answer of the host's terminal")
	}
	if msg := detached.cellSize()(); msg != (cellMsg{10, 20}) {
		t.Errorf("a detached painter reported %v", msg)
	}

	t.Setenv("SLATE_CELL", "9x18")
	for _, m := range []*Model{plain, detached} {
		if m.asksTerminal() {
			t.Error("SLATE_CELL is set and the terminal is still asked")
		}
		if msg := m.cellSize()(); msg != (cellMsg{9, 18}) {
			t.Errorf("with SLATE_CELL=9x18: %v", msg)
		}
	}
}

func TestCoveredBlockLeavesItsPlace(t *testing.T) {
	rec := &recorder{}
	m := &Model{paint: rec}
	m.Cover(true)
	m.Cover(true)
	if rec.leaves != 1 {
		t.Fatalf("%d leaves, want 1", rec.leaves)
	}
}

func TestMovedBlockDrawsNothingBeforeItsRedraw(t *testing.T) {
	// The model has no editor: a draw that went on would fail.
	rec := &recorder{}
	m := &Model{paint: rec, moving: true}
	for _, kind := range []Kind{Rows, Whole, Placed} {
		if cmd := m.draw(kind); cmd != nil || len(rec.at) != 0 {
			t.Fatalf("draw of kind %d went on during a move", kind)
		}
	}
}

// outer is a painter that draws outside the host's own terminal, as the one
// for Herdr does.
type outer struct {
	recorder
	erased []Rect
}

func (o *outer) Detached() bool { return true }
func (o *outer) Erase(r Rect)   { o.erased = append(o.erased, r) }

func TestCoverRemovesADetachedImage(t *testing.T) {
	rec := &outer{}
	at := Rect{X: 3, Y: 2, W: 40, H: 10}
	m := &Model{paint: rec, painted: &at}
	cmd := m.Cover(true)
	if cmd == nil || m.painted != nil {
		t.Fatalf("a covered block kept its image: command %v, painted %v", cmd != nil, m.painted)
	}
	m.Update(cmd())
	if len(rec.erased) != 1 || rec.erased[0] != at {
		t.Fatalf("erased %+v, want %+v", rec.erased, at)
	}
	// In the host's own terminal the screen is cleared, and drawn again
	// without the image.
	own := &recorder{}
	m = &Model{paint: own, painted: &at}
	cmd = m.Cover(true)
	if cmd == nil || m.painted != nil {
		t.Fatalf("a block in the host's terminal: command %v, painted %v", cmd != nil, m.painted)
	}
	if got := fmt.Sprintf("%T", cmd()); !strings.Contains(got, "clearScreen") || len(own.at) != 0 {
		t.Fatalf("the cover asked for %s and drew %d times", got, len(own.at))
	}
	// A block that shows no image has nothing to remove.
	if cmd := (&Model{paint: own}).Cover(true); cmd != nil {
		t.Fatal("a block with no image asked for something")
	}
}
