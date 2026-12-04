package tui

import (
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// helpLines lists the keys.
var helpLines = []string{
	"ctrl+s        save the note",
	"ctrl+o        open a note by name, or start one",
	"ctrl+f4       close the tab",
	"ctrl+pgdn/up  next and previous tab",
	"alt+1 … 9     go to a tab by its place",
	"ctrl+q        quit; asks first when there are unsaved changes",
	"f1            show or hide this help",
	"",
	"click         on a link opens the note it names in a tab;",
	"alt+enter     does that for the link the cursor is in",
	"click, up     edit the name at the top; enter renames the file",
	"              and the links to it, esc keeps the old name",
	"",
	"tabs          click to show, × or middle click to close, drag to move",
	"",
	"ctrl+b/i/e    bold, italic, inline code",
	"alt+l         choose a code block's language",
	"ctrl+c/x/v    copy, cut, paste",
	"ctrl+z/y      undo, redo",
}

// layout lays the tabs out for the window as it is now.
func (a *app) layout() bar {
	labels := make([]label, len(a.tabs))
	for i, t := range a.tabs {
		labels[i] = label{title: t.title(), modified: t.modified()}
	}
	// A click does nothing to a close mark under a popup, and a tab that is
	// dragged passes over the marks of the others.
	hover := a.hover
	if a.popup() || a.dragging != nil {
		hover = -1
	}
	return layout(labels, a.active, a.w, a.scroll, a.reveal, hover)
}

// box frames lines, each at most width cells, under a title.
func box(title string, lines []string, width int) []string {
	top := "╭─ " + title + " "
	out := []string{dim.Render(top + strings.Repeat("─", max(width+3-ansi.StringWidth(top), 0)) + "╮")}
	for _, l := range lines {
		pad := strings.Repeat(" ", max(width-ansi.StringWidth(l), 0))
		out = append(out, dim.Render("│")+" "+l+pad+" "+dim.Render("│"))
	}
	return append(out, dim.Render("╰"+strings.Repeat("─", width+2)+"╯"))
}

// statusLine is the window's last row: the note's name on the left, and on
// the right the last message or else the keys.
func (a *app) statusLine() string {
	name, folder, modified := "", "", ""
	if t := a.cur(); t != nil {
		name = filepath.Base(t.file.Path)
		if rel, err := filepath.Rel(a.vault.Root, filepath.Dir(t.file.Path)); err == nil && rel != "." {
			folder = filepath.ToSlash(rel) + "/"
		}
		if t.modified() {
			modified = " (modified)"
		}
	}
	right, style := "ctrl+s save   ctrl+o open   ctrl+f4 close   f1 help", dim
	if a.status != "" {
		right, style = a.status, lipgloss.NewStyle()
		if a.alert {
			style = warn
		}
	}
	// The message counts for more than the name when both do not fit, and
	// the name for more than its folder.
	right = fit(right, a.w-2)
	room := max(a.w-3-ansi.StringWidth(modified)-ansi.StringWidth(right), 0)
	name = fit(name, room)
	if ansi.StringWidth(folder)+ansi.StringWidth(name) > room {
		folder = ""
	}
	left := " " + dim.Render(folder) + bold.Render(name) + warn.Render(modified)
	gap := a.w - 1 - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return " " + style.Render(right)
	}
	return left + strings.Repeat(" ", gap) + style.Render(right)
}

func (a *app) View() tea.View {
	// The terminal reports every move of the mouse, for the close mark
	// under it.
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeAllMotion, ReportFocus: true}
	if a.w < 20 || a.h < barRows+4 {
		v.Content = "window too small"
		return v
	}
	a.bar = a.layout()
	a.scroll, a.reveal = a.bar.offset, false
	rows := a.h - barRows - 2
	rule := dim.Render(strings.Repeat("─", a.w))

	// A popup is drawn over the block's blank cells.
	var frame []string
	top := 0
	switch {
	case a.help:
		width := 0
		for _, l := range helpLines {
			width = max(width, ansi.StringWidth(l))
		}
		frame = box("keys", helpLines, width)
		top = max((rows-len(frame))/2, 0)
	case a.finder != nil:
		width := max(min(a.w-6, 64), 14)
		frame = box("open a note", a.finder.lines(width), width)
		top = min(1, max(rows-len(frame), 0))
	}

	var b strings.Builder
	b.WriteString(a.bar.text + "\n" + rule + "\n")
	blank := strings.Repeat(" ", a.w)
	for r := 0; r < rows; r++ {
		content := blank
		if i := r - top; frame != nil && i >= 0 && i < len(frame) {
			left := max((a.w-ansi.StringWidth(frame[i]))/2, 0)
			line := strings.Repeat(" ", left) + frame[i]
			content = line + strings.Repeat(" ", max(a.w-ansi.StringWidth(line), 0))
		}
		b.WriteString(content + "\n")
	}
	b.WriteString(rule + "\n")
	b.WriteString(a.statusLine())
	v.Content = b.String()
	return v
}
