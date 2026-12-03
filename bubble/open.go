package bubble

import (
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/link"
)

// Config describes the block that Open makes.
type Config struct {
	// Options are the editor's: the document, its target, the mention
	// search. Fields set in Options.Theme win over the terminal's colours
	// and font.
	slate.Options

	// Title and Meta tell programs that reach the editor through package
	// link what the document is, as Describe does.
	Title string
	Meta  map[string]string

	// Private keeps the document out of package link: no other program can
	// read or edit it.
	Private bool

	// Painter puts the image on the screen. Leave it nil and Open chooses
	// one for the terminal or multiplexer the program runs in. The caller
	// closes a painter it sets here.
	Painter Painter
}

// Open makes an editor and its block, ready for the terminal the host runs
// in. It is what a host needs in place of slate.New, New and Through:
//
//   - It finds the multiplexer the program runs in among the hosts slate
//     knows and those added with Register, and takes that host's painter. In
//     a Herdr pane on Windows it draws around Herdr (see package herdr).
//     Config.Painter names the painter and skips the search.
//   - It takes colours and the code font from the settings of the terminal
//     the program runs in, where slate can read them (see Terminal), follows
//     a change of colour scheme in a host that answers no colour query, and
//     otherwise uses the background and foreground the terminal itself
//     reports. Where the settings are read, the colours of links, code
//     syntax and callouts are the scheme's own; elsewhere they are slate's
//     defaults.
//   - The model asks the terminal, or the multiplexer's pane, whether it
//     shows images. Where the answer is no, the block shows a notice in
//     place of the editor (see Model.Notice), unless SLATE_FORCE=1 is set.
//
// The model owns what Open made: Close closes the editor as well. Editor
// returns the editor, for reading and exporting the document. A host with
// several documents makes the others with NewEditor and changes between
// them with Show.
func Open(cfg Config) (*Model, error) {
	paint, host := cfg.Painter, Host{}
	if paint == nil {
		var err error
		if paint, host, err = findPainter(); err != nil {
			return nil, err
		}
	}
	closeHost := func() {}
	if c, ok := paint.(interface{ Close() }); ok && cfg.Painter == nil {
		closeHost = c.Close
	}
	// The terminal has no escape sequence that reports its font, and a mute
	// host answers no colour query, so both start from the terminal's
	// settings. Elsewhere the terminal reports its colours itself.
	term, _ := findTerminal(host.Mute)
	var terminal slate.Theme
	if term.Theme != nil {
		terminal, _ = term.Theme()
	}
	if !host.Mute {
		terminal.Background, terminal.Foreground, terminal.Selection = "", "", ""
	}
	opts := cfg.Options
	custom := opts.Theme
	opts.Theme = terminal
	if opts.Format == nil {
		opts.Format, _ = formatOf(paint)
	}
	if host.Name != "" && host.Pane != nil {
		link.SetPlace(host.Name, host.Pane())
	}
	ed, err := slate.New(opts)
	if err != nil {
		closeHost()
		return nil, err
	}
	ed.SetTheme(custom)

	m := newModel(ed, !cfg.Private)
	m.owned, m.first, m.closeHost, m.mute, m.terminal, m.custom = true, ed, closeHost, host.Mute, terminal, custom
	m.paint, m.term, m.host, m.format = paint, term, host.Name, opts.Format
	if cfg.Title != "" || cfg.Meta != nil {
		m.Describe(cfg.Title, cfg.Meta)
	}
	return m, nil
}

// Editor returns the editor the block shows: the one Open made, until Show
// names another.
func (m *Model) Editor() *slate.Editor { return m.ed }

// themeMsg is the theme read again from the terminal's settings.
type themeMsg slate.Theme

// themeEvery is how often a block in a mute host reads the settings again.
var themeEvery = 2 * time.Second

// watchTheme reads the settings of the model's terminal again after a while.
// A closed model reads nothing more.
func (m *Model) watchTheme() tea.Cmd {
	read := m.term.Theme
	return tea.Tick(themeEvery, func(time.Time) tea.Msg {
		select {
		case <-m.done:
			return nil
		default:
		}
		t, _ := read()
		return m.own(themeMsg(t))
	})
}

// Background returns the colour behind the editor's text, as "#rrggbb": the
// one the host set in Options.Theme, or else the terminal's, as the
// terminal reported it or as its settings give it. It is empty until the
// colour is known, and for a model that New made.
//
// A host draws the cells of the block in this colour. The place of the
// block then has the editor's colour before the image is written, and
// after it is removed.
func (m *Model) Background() string {
	for _, t := range []slate.Theme{m.custom, m.reported, m.terminal} {
		if t.Background != "" {
			return t.Background
		}
	}
	return ""
}

// setTheme applies colours from the terminal. The host's own stay on top.
func (m *Model) setTheme(t slate.Theme) {
	m.ed.SetTheme(t)
	m.ed.SetTheme(m.custom)
}

// terminalTheme handles what the terminal says about its colours, for a
// model that Open made. It reports whether msg was one of those messages.
func (m *Model) terminalTheme(msg tea.Msg) (tea.Cmd, bool) {
	if !m.owned {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.reported.Background = msg.String()
		m.setTheme(slate.Theme{Background: msg.String()})
	case tea.ForegroundColorMsg:
		m.reported.Foreground = msg.String()
		m.setTheme(slate.Theme{Foreground: msg.String()})
	case themeMsg:
		if t, old := slate.Theme(msg), m.terminal; t.Background != old.Background || t.Foreground != old.Foreground ||
			t.Selection != old.Selection || t.MonoFont != old.MonoFont || t.Accent != old.Accent ||
			!maps.Equal(t.Vars, old.Vars) {
			m.terminal = t
			m.setTheme(t)
		}
		return m.watchTheme(), true
	default:
		return nil, false
	}
	return nil, true
}
