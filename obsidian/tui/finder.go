package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lawsmd/slate/obsidian"
)

// finderRows is the most notes the search lists.
const finderRows = 10

// finder is the note search: a line to type in and the notes whose names
// match, best first. With nothing typed it lists the notes changed last.
type finder struct {
	vault   *obsidian.Vault
	query   string
	results []obsidian.Note
	cursor  int
}

func newFinder(v *obsidian.Vault) *finder {
	v.Refresh() // a note made in Obsidian since the last look is found too
	f := &finder{vault: v}
	f.search()
	return f
}

func (f *finder) search() {
	f.results = f.vault.Search(f.query, finderRows, false)
	f.cursor = 0
}

// typed adds text to the query.
func (f *finder) typed(text string) {
	f.query += strings.NewReplacer("\r", "", "\n", " ").Replace(text)
	f.search()
}

// erase removes the query's last character, or with word set its last word.
func (f *finder) erase(word bool) {
	r := []rune(f.query)
	if len(r) == 0 {
		return
	}
	n := len(r) - 1
	if word {
		for n > 0 && r[n-1] == ' ' {
			n--
		}
		for n > 0 && r[n-1] != ' ' {
			n--
		}
	}
	f.query = string(r[:n])
	f.search()
}

// choice returns the file to open: the note the cursor is on, or with no
// match the new note that the query names. from is the note in front.
func (f *finder) choice(from string) string {
	if len(f.results) > 0 {
		return f.results[f.cursor].Path
	}
	name := strings.TrimSpace(f.query)
	if name == "" {
		return ""
	}
	if path, ok := f.vault.Resolve(from, name); ok && obsidian.IsNote(path) {
		return path // a note made while the search was open
	}
	return f.vault.NewNotePath(from, name)
}

// lines draws the search for a box of width cells inside.
func (f *finder) lines(width int) []string {
	out := []string{fit("> "+f.query, width-1) + reverse.Render(" ")}
	if len(f.results) == 0 {
		hint := "type a note's name"
		if strings.TrimSpace(f.query) != "" {
			hint = "no such note: enter starts it"
		}
		return append(out, dim.Render(hint))
	}
	for i, n := range f.results {
		name := fit(n.Name, width)
		folder := ""
		if room := width - ansi.StringWidth(name) - 2; n.Folder != "" && room > 4 {
			folder = "  " + fit(n.Folder, room)
		}
		pad := strings.Repeat(" ", max(width-ansi.StringWidth(name)-ansi.StringWidth(folder), 0))
		if i == f.cursor {
			out = append(out, reverse.Render(name+folder+pad))
		} else {
			out = append(out, name+dim.Render(folder)+pad)
		}
	}
	return out
}

// findKey handles a key while the search is open.
func (a *app) findKey(msg tea.KeyPressMsg) tea.Cmd {
	f := a.finder
	switch msg.String() {
	case "esc":
		a.finder = nil
		if len(a.tabs) == 0 {
			return tea.Quit // the app was started on the vault and no note was chosen
		}
		return a.cover()
	case "enter":
		from := ""
		if t := a.cur(); t != nil {
			from = t.file.Path
		}
		path := f.choice(from)
		if path == "" {
			return nil
		}
		a.finder = nil
		open := a.open(path, "")
		return tea.Batch(open, a.cover())
	case "up", "ctrl+p":
		f.cursor = max(f.cursor-1, 0)
	case "down", "ctrl+n":
		f.cursor = max(min(f.cursor+1, len(f.results)-1), 0)
	case "backspace":
		f.erase(false)
	case "ctrl+backspace", "ctrl+h", "ctrl+w", "alt+backspace":
		f.erase(true)
	case "ctrl+u":
		f.query = ""
		f.search()
	default:
		if msg.Text != "" {
			f.typed(msg.Text)
		}
	}
	return nil
}
