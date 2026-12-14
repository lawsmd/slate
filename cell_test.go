package slate

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/lawsmd/slate/graphics"
)

func TestEnvCellSize(t *testing.T) {
	for _, c := range []struct {
		env  string
		w, h int
		ok   bool
	}{
		{"", 0, 0, false},
		{"10x20", 10, 20, true},
		{"8x16", 8, 16, true},
		{"10", 0, 0, false},
		{"0x20", 0, 0, false},
		{"ax20", 0, 0, false},
		{"10x-2", 0, 0, false},
	} {
		t.Setenv("SLATE_CELL", c.env)
		if w, h, ok := EnvCellSize(); w != c.w || h != c.h || ok != c.ok {
			t.Errorf("SLATE_CELL=%q: got %d, %d, %v", c.env, w, h, ok)
		}
	}
}

// MonoFonts is written out twice, here and in the page's style sheet.
func TestMonoFontsMatchTheStyleSheet(t *testing.T) {
	css, err := os.ReadFile("web/src/style.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), "--sl-mono: "+MonoFonts+";") {
		t.Fatalf("web/src/style.css does not set --sl-mono to MonoFonts (%s)", MonoFonts)
	}
}

// loud is a format whose images lie over the cells: it records what it is
// asked and has something to clear.
type loud struct{ drawn []graphics.Cells }

func (*loud) Name() string { return "loud" }
func (l *loud) Draw(dst, _ []byte, _, _, _ int, cells graphics.Cells) []byte {
	l.drawn = append(l.drawn, cells)
	return append(dst, "<image>"...)
}
func (*loud) Clear(dst []byte, cells graphics.Cells) []byte {
	return append(dst, fmt.Sprintf("<clear %d,%d %dx%d>", cells.X, cells.Y, cells.W, cells.H)...)
}
func (*loud) InCells() bool { return false }

func TestEditorDrawsInItsFormat(t *testing.T) {
	e := &Editor{block: block{col: 3, row: 5, cols: 4, rows: 2, cellW: 10, cellH: 20}}
	if e.Format() != "sixel" || e.Clear() != nil {
		t.Fatalf("an editor with no format set: %q, clear %q", e.Format(), e.Clear())
	}
	e.frame = solid(40, 40, 9)
	if seq := e.Draw(); !bytes.Contains(seq, []byte("\x1bP")) {
		t.Fatalf("the first draw is no Sixel image: %q", seq)
	}

	// A new format gets the whole block again, with the cells each image
	// covers, counted from 0.
	l := &loud{}
	e.SetFormat(func() graphics.Format { return l })
	if seq := e.Draw(); e.Format() != "loud" || string(seq) != "\x1b7\x1b[5;3H<image>\x1b8" {
		t.Fatalf("after SetFormat: %q draws %q", e.Format(), seq)
	}
	if len(l.drawn) != 1 || l.drawn[0] != (graphics.Cells{X: 2, Y: 4, W: 4, H: 2}) {
		t.Fatalf("the cells given to Draw: %+v", l.drawn)
	}
	if got := string(e.Clear()); got != "<clear 2,4 4x2>" {
		t.Fatalf("Clear: %q", got)
	}
	// After Clear nothing is on screen, so the next draw is whole again.
	if seq := e.Draw(); seq == nil {
		t.Fatal("no draw after Clear")
	}
}
