package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The cells around the block take the terminal's own colours, as the block
// does.
var (
	dim     = lipgloss.NewStyle().Faint(true)
	bold    = lipgloss.NewStyle().Bold(true)
	warn    = lipgloss.NewStyle().Foreground(lipgloss.Color("3")) // the scheme's yellow
	reverse = lipgloss.NewStyle().Reverse(true)
	// hot is the close mark under the mouse: a cell of the scheme's red.
	hot = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Reverse(true)
)

// barRows is the rows the tabs take at the top of the window: the tabs and
// the rule under them.
const barRows = 2

// maxTitle is the most cells of a note's name that a tab shows.
const maxTitle = 28

// label is one tab as the bar shows it.
type label struct {
	title    string
	modified bool
}

// span is where a tab sits in the bar: the cells from, up to and not
// including to, counted from the bar's start before it is scrolled, and the
// cell of its close mark.
type span struct{ from, to, close int }

// bar is the row of tabs laid out for one frame.
type bar struct {
	spans  []span
	width  int // the cells of all tabs together
	offset int // the cells scrolled off at the left
	view   int // the cells the pane has for the bar
	text   string
}

// fit cuts text to at most width cells.
func fit(text string, width int) string {
	if width < 1 {
		return ""
	}
	return ansi.Truncate(text, width, "…")
}

// layout places the tabs in a bar of view cells. offset is how far the bar
// was scrolled before. The result is scrolled no further than its end, and
// with reveal set as far as it takes to show the active tab whole. hover is
// the cell of the pane the mouse is over, or -1.
//
// A tab reads " Name × ", with ● in place of × while the note has unsaved
// changes. The active tab is in reverse video and the others are faint. The
// close mark under the mouse is a red cell that reads ×.
func layout(labels []label, active, view, offset int, reveal bool, hover int) bar {
	b := bar{view: view}
	names := make([]string, len(labels))
	at := 0
	for i, l := range labels {
		if i > 0 {
			at++ // the divider
		}
		names[i] = " " + fit(l.title, maxTitle) + " "
		w := ansi.StringWidth(names[i]) + 2 // the mark and a space
		b.spans = append(b.spans, span{from: at, to: at + w, close: at + w - 2})
		at += w
	}
	b.width = at
	if reveal && active >= 0 && active < len(b.spans) {
		if s := b.spans[active]; s.from < offset {
			offset = s.from
		} else if s.to > offset+view {
			offset = s.to - view
		}
	}
	b.offset = max(min(offset, b.width-view), 0)
	closing := -1
	if hover >= 0 {
		if i, onClose := b.at(hover); onClose {
			closing = i
		}
	}
	var parts []string
	for i, l := range labels {
		if i > 0 {
			parts = append(parts, dim.Render("│"))
		}
		style := dim
		if i == active {
			style = reverse
		}
		switch {
		case i == closing:
			parts = append(parts, style.Render(names[i])+hot.Render("×")+style.Render(" "))
		case l.modified:
			parts = append(parts, style.Render(names[i]+"● "))
		default:
			parts = append(parts, style.Render(names[i]+"× "))
		}
	}
	b.text = ansi.Cut(strings.Join(parts, ""), b.offset, b.offset+view)
	if pad := view - ansi.StringWidth(b.text); pad > 0 {
		b.text += strings.Repeat(" ", pad)
	}
	return b
}

// at returns the tab at cell x of the pane and whether x is its close mark.
// The tab is -1 for a cell with no tab.
func (b bar) at(x int) (tab int, close bool) {
	x += b.offset
	for i, s := range b.spans {
		if x >= s.from && x < s.to {
			return i, x == s.close
		}
	}
	return -1, false
}

// dropAt returns the place tab i moves to while it is dragged and the mouse
// is at cell x: its own place until the mouse is over the part of another
// tab that tab i would cover from there. That keeps a narrow tab dragged
// across a wide one from changing places with it at every move.
func (b bar) dropAt(i, x int) int {
	if i < 0 || i >= len(b.spans) {
		return i
	}
	j, _ := b.at(x)
	if j < 0 || j == i {
		return i
	}
	x += b.offset
	w := b.spans[i].to - b.spans[i].from
	if j > i && x >= b.spans[j].to-w {
		return j
	}
	if j < i && x < b.spans[j].from+w {
		return j
	}
	return i
}

// move returns list with the entry at from moved to the place to.
func move[T any](list []T, from, to int) []T {
	if from == to || from < 0 || to < 0 || from >= len(list) || to >= len(list) {
		return list
	}
	item := list[from]
	out := append(list[:from:from], list[from+1:]...)
	out = append(out[:to], append([]T{item}, out[to:]...)...)
	return out
}
