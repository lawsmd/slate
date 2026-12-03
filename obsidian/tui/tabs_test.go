package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestLayout(t *testing.T) {
	labels := []label{{title: "Home"}, {title: "Eye of Felix", modified: true}, {title: "Lugsden"}}
	b := layout(labels, 1, 60, 0, true, -1)
	if got, want := ansi.Strip(b.text), " Home × │ Eye of Felix ● │ Lugsden × "; strings.TrimRight(got, " ") != strings.TrimRight(want, " ") {
		t.Fatalf("the bar reads %q, want %q", got, want)
	}
	if w := ansi.StringWidth(b.text); w != 60 {
		t.Errorf("the bar is %d cells wide, want 60", w)
	}
	want := []span{{0, 8, 6}, {9, 25, 23}, {26, 37, 35}}
	if !slices.Equal(b.spans, want) {
		t.Errorf("spans %v, want %v", b.spans, want)
	}
	for x, c := range map[int]struct {
		tab   int
		close bool
	}{0: {0, false}, 6: {0, true}, 7: {0, false}, 8: {-1, false}, 9: {1, false}, 23: {1, true}, 36: {2, false}, 37: {-1, false}, 59: {-1, false}} {
		if tab, close := b.at(x); tab != c.tab || close != c.close {
			t.Errorf("at(%d) = %d, %v; want %d, %v", x, tab, close, c.tab, c.close)
		}
	}
}

func TestLayoutScrollsToTheActiveTab(t *testing.T) {
	var labels []label
	for _, name := range []string{"One", "Two", "Three", "Four", "Five", "Six"} {
		labels = append(labels, label{title: name})
	}
	// Every tab is shown whole when it is the one in front.
	offset := 0
	for _, active := range []int{0, 5, 2, 4, 0} {
		b := layout(labels, active, 20, offset, true, -1)
		offset = b.offset
		s := b.spans[active]
		if s.from < b.offset || s.to > b.offset+20 {
			t.Errorf("tab %d spans %d-%d and the bar shows %d-%d", active, s.from, s.to, b.offset, b.offset+20)
		}
		if w := ansi.StringWidth(b.text); w != 20 {
			t.Errorf("the bar is %d cells wide", w)
		}
		if i, _ := b.at(s.from - b.offset); i != active {
			t.Errorf("the cell where tab %d starts belongs to tab %d", active, i)
		}
	}
	// A scroll by the wheel stays, and stops at the bar's end.
	if b := layout(labels, 0, 20, 7, false, -1); b.offset != 7 {
		t.Errorf("offset %d after a scroll to 7", b.offset)
	}
	if b := layout(labels, 0, 20, 500, false, -1); b.offset != b.width-20 {
		t.Errorf("offset %d, want the end at %d", b.offset, b.width-20)
	}
	// A long name is cut.
	b := layout([]label{{title: strings.Repeat("long ", 20)}}, 0, 80, 0, true, -1)
	if w := b.spans[0].to; w != maxTitle+4 {
		t.Errorf("a long name makes a tab of %d cells, want %d", w, maxTitle+4)
	}
}

func TestDropAt(t *testing.T) {
	// A narrow tab between two wide ones.
	b := layout([]label{{title: "A wide tab name"}, {title: "x"}, {title: "Another wide one"}}, 1, 80, 0, true, -1)
	narrow, right := b.spans[1], b.spans[2]
	if got := b.dropAt(1, narrow.from+1); got != 1 {
		t.Errorf("over itself the tab moves to %d", got)
	}
	// Over the near part of the wide tab it stays, and over the far part it moves.
	if got := b.dropAt(1, right.from+1); got != 1 {
		t.Errorf("just inside the next tab it moves to %d", got)
	}
	if got := b.dropAt(1, right.to-2); got != 2 {
		t.Errorf("at the far end of the next tab it moves to %d, want 2", got)
	}
	if got := b.dropAt(1, b.spans[0].to-2); got != 1 {
		t.Errorf("just inside the tab before it moves to %d", got)
	}
	if got := b.dropAt(1, 1); got != 0 {
		t.Errorf("at the start of the tab before it moves to %d, want 0", got)
	}
	if got := b.dropAt(1, 79); got != 1 {
		t.Errorf("past the last tab it moves to %d", got)
	}
}

func TestMove(t *testing.T) {
	for _, c := range []struct {
		from, to int
		want     string
	}{{0, 2, "bca"}, {2, 0, "cab"}, {1, 1, "abc"}, {0, 1, "bac"}, {5, 0, "abc"}} {
		if got := strings.Join(move([]string{"a", "b", "c"}, c.from, c.to), ""); got != c.want {
			t.Errorf("move(%d, %d) = %s, want %s", c.from, c.to, got, c.want)
		}
	}
}

// The close mark under the mouse reads × in a cell of its own colour, also
// on a note with unsaved changes, and no other cell of the bar changes.
func TestLayoutMarksTheCloseUnderTheMouse(t *testing.T) {
	labels := []label{{title: "Home"}, {title: "Eye of Felix", modified: true}, {title: "Lugsden"}}
	plain := layout(labels, 0, 60, 0, true, -1)
	for _, x := range []int{0, 5, 7, 8, 22, 40} {
		if b := layout(labels, 0, 60, 0, true, x); b.text != plain.text {
			t.Errorf("the mouse at cell %d changes the bar to %q", x, b.text)
		}
	}
	for x, want := range map[int]string{
		6:  " Home × │ Eye of Felix ● │ Lugsden × ",
		23: " Home × │ Eye of Felix × │ Lugsden × ",
	} {
		b := layout(labels, 0, 60, 0, true, x)
		if got := strings.TrimRight(ansi.Strip(b.text), " "); got != strings.TrimRight(want, " ") {
			t.Errorf("with the mouse at cell %d the bar reads %q", x, got)
		}
		if !strings.Contains(b.text, hot.Render("×")) || b.text == plain.text {
			t.Errorf("with the mouse at cell %d no mark is drawn hot: %q", x, b.text)
		}
		if !slices.Equal(b.spans, plain.spans) {
			t.Errorf("with the mouse at cell %d the tabs move: %v", x, b.spans)
		}
	}
	// A bar scrolled to the left counts the mouse's cell from the pane's edge.
	b := layout(labels, 2, 20, 0, true, 37-2-17)
	if b.offset != 17 || !strings.Contains(b.text, hot.Render("×")) {
		t.Errorf("scrolled %d cells, the bar reads %q", b.offset, b.text)
	}
}
