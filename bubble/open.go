package bubble

import (
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/graphics"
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
	opts := cfg.Options
	m, err := open(cfg.Painter, opts.Theme, !cfg.Private, func(terminal slate.Theme, format func() graphics.Format) (shown, error) {
		opts.Theme = terminal
		if opts.Format == nil {
			opts.Format = format
		}
		ed, err := slate.New(opts)
		if err != nil {
			return nil, err // a nil editor in the interface would not be nil
		}
		return ed, nil
	})
	if err != nil {
		return nil, err
	}
	if cfg.Title != "" || cfg.Meta != nil {
		m.Describe(cfg.Title, cfg.Meta)
	}
	return m, nil
}

// ViewerConfig describes the block that OpenViewer makes.
type ViewerConfig struct {
	// ViewerOptions are the viewer's. Fields set in its Theme win over the
	// terminal's colours and font.
	slate.ViewerOptions

	// Painter puts the image on the screen, as in Config.
	Painter Painter
}

// OpenViewer makes a mail viewer and its block, as Open makes an editor's:
// with the painter of the terminal or multiplexer the program runs in, the
// terminal's colours for plain-text messages, and a notice where the
// terminal shows no image. Viewer returns the viewer, which shows nothing
// until its Show is called.
//
// The block is used as an editor's is: Init, Update, View, SetRect, Cover
// and Close. Keys scroll the message and nothing is typed into it. Ctrl+C
// copies the selected text. The model owns the viewer: Close closes it.
func OpenViewer(cfg ViewerConfig) (*Model, error) {
	opts := cfg.ViewerOptions
	return open(cfg.Painter, opts.Theme, false, func(terminal slate.Theme, format func() graphics.Format) (shown, error) {
		opts.Theme = terminal
		if opts.Format == nil {
			opts.Format = format
		}
		v, err := slate.NewViewer(opts)
		if err != nil {
			return nil, err
		}
		return v, nil
	})
}

// open chooses the painter and reads the terminal's theme for a block, and
// makes what the block shows with them.
func open(paint Painter, custom slate.Theme, linked bool,
	make func(terminal slate.Theme, format func() graphics.Format) (shown, error)) (*Model, error) {
	given, host := paint != nil, Host{}
	if paint == nil {
		var err error
		if paint, host, err = findPainter(); err != nil {
			return nil, err
		}
	}
	closeHost := func() {}
	if c, ok := paint.(interface{ Close() }); ok && !given {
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
	format, _ := formatOf(paint)
	if host.Name != "" && host.Pane != nil {
		link.SetPlace(host.Name, host.Pane())
	}
	ed, err := make(terminal, format)
	if err != nil {
		closeHost()
		return nil, err
	}
	ed.SetTheme(custom)

	m := newModel(ed, linked)
	m.owned, m.first, m.closeHost, m.mute, m.terminal, m.custom = true, ed, closeHost, host.Mute, terminal, custom
	m.paint, m.term, m.host, m.format = paint, term, host.Name, format
	return m, nil
}

// Editor returns the editor the block shows: the one Open made, until Show
// names another. It is nil while the block shows a mail viewer.
func (m *Model) Editor() *slate.Editor {
	ed, _ := m.ed.(*slate.Editor)
	return ed
}

// Viewer returns the mail viewer the block shows: the one OpenViewer made,
// until ShowViewer names another. It is nil while the block shows an editor.
func (m *Model) Viewer() *slate.Viewer {
	v, _ := m.ed.(*slate.Viewer)
	return v
}

// NewViewer makes a mail viewer for the block to show, as NewEditor makes
// an editor: one with the block's size, cell size and colours. The caller
// closes it. ShowViewer puts it on screen.
func (m *Model) NewViewer(opts slate.ViewerOptions) (*slate.Viewer, error) {
	return slate.NewViewer(m.ViewerOptions(opts))
}

// ViewerOptions returns opts with the block's place, size, cell size and
// colours filled in, as EditorOptions does for an editor.
func (m *Model) ViewerOptions(opts slate.ViewerOptions) slate.ViewerOptions {
	of := m.EditorOptions(slate.Options{Format: opts.Format})
	opts.Col, opts.Row, opts.Cols, opts.Rows = of.Col, of.Row, of.Cols, of.Rows
	opts.CellWidth, opts.CellHeight = of.CellWidth, of.CellHeight
	opts.Format, opts.Theme = of.Format, of.Theme
	return opts
}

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
// colour is known, and for a model that New made. For a mail viewer it is
// the colour behind the message shown, once the viewer has reported Loaded:
// a host reads it again then.
//
// A host draws the cells of the block in this colour. The place of the
// block then has the editor's colour before the image is written, and
// after it is removed.
func (m *Model) Background() string {
	// A message stands on its own colour: white, unless it sets another or
	// is plain text.
	if v, ok := m.ed.(*slate.Viewer); ok {
		if bg := v.Background(); bg != "" {
			return bg
		}
	}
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
