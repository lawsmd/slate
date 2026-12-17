// Package bubble embeds a slate editor in a Bubble Tea v2 program.
//
// Bubble Tea draws in cells and knows nothing of the image, so the block is
// drawn in two layers. View returns blank cells, which reserve the
// rectangle. The image is written straight to the terminal whenever the
// editor's picture changes. Bubble Tea rewrites only cells that change, so
// the blank cells, and the image over them, stay put between frames.
//
// Where the host's output does not reach the terminal unchanged, as in a
// Herdr pane, Through gives the model a Painter that writes the image
// another way.
package bubble

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/graphics"
	"github.com/lawsmd/slate/link"
)

// requestCellSize asks the terminal for the pixel size of one cell.
const requestCellSize = "\x1b[16t"

// requestAttributes asks the terminal for its primary device attributes.
// Attribute 4 in the answer says that it shows Sixel images. A multiplexer
// answers for its pane: with 4 only where it passes the image on.
const (
	requestAttributes = "\x1b[c"
	sixelAttribute    = 4
)

// redrawDelay lets Bubble Tea flush the frame that changed the block's cells
// before the image is written over them.
const redrawDelay = 50 * time.Millisecond

// eraseDelay lets a detached painter's terminal finish repainting after a
// change of view before the remains of the image are looked for.
const eraseDelay = 150 * time.Millisecond

// settleDelay is how long after the last changed rows a detached painter
// gets the whole image, which it keeps to write again after a wipe.
const settleDelay = 250 * time.Millisecond

type (
	updateMsg int // the count of Show calls when the wait began
	redrawMsg int
	wipedMsg  struct{}
	againMsg  struct{}
	outerMsg  struct{}
	eraseMsg  Rect
	settleMsg int
)

// ownMsg is a message of one model. A host with several blocks, or with one
// block after another, passes every message to each of them, and a block
// acts only on its own: a wait that another block began, or one a closed
// block left behind, would otherwise start a second wait in this one.
type ownMsg struct {
	m   *Model
	msg tea.Msg
}

// own marks a message as this model's.
func (m *Model) own(msg tea.Msg) tea.Msg { return ownMsg{m: m, msg: msg} }

// shown is what the block draws: an editor or a mail viewer.
type shown interface {
	Updates() <-chan struct{}
	Draw() []byte
	Blinked() bool
	Invalidate()
	SetRect(col, row, cols, rows int)
	SetCellSize(width, height int)
	SetFormat(format func() graphics.Format)
	SetTheme(t slate.Theme)
	Key(k slate.Key)
	Mouse(m slate.Mouse)
	Selected(cut bool) <-chan string
	Close() error
}

// Model is the block: an editor, or a mail viewer. Create it with Open or
// OpenViewer, or with New, and use it by pointer.
type Model struct {
	ed         shown
	x, y, w, h int // the rectangle in window cells, counted from 0
	done       chan struct{}
	dragging   slate.MouseButton
	draws      int
	drawBytes  int

	paint      Painter
	reg        *link.Registration // nil when the link is off
	painted    *Rect              // where the painter last wrote the image
	winW, winH int                // the host's window in cells
	redraws    int                // counts calls to Redraw; only the newest one draws
	partials   int                // counts draws of changed rows; the newest one settles
	covered    bool               // the host shows something over the block
	moving     bool               // the host moved the block; nothing draws before the redraw
	shows      int                // counts calls to Show; a wait on an editor shown before is dropped
	cellW      int                // the cell size last set, for an editor shown later
	cellH      int
	format     func() graphics.Format // the image format of the block's editors; nil leaves each its own
	notice     string                 // shown in place of the image where the terminal shows none

	// Set by Open, which made the editor and chose the painter.
	owned     bool        // Close closes the editor Open made and the host's painter
	first     shown       // the editor or viewer that Open or OpenViewer made
	closeHost func()      // closes the painter Open chose
	mute      bool        // the host answers no colour query
	term      Terminal    // the terminal whose settings are read; no Theme when none is known
	host      string      // the name of the host the program runs in, or empty
	terminal  slate.Theme // as last read from the terminal's settings
	reported  slate.Theme // the colours the terminal itself reported
	custom    slate.Theme // the host's own theme, kept on top of the terminal's
}

// New wraps an editor. The caller still owns the editor and closes it, and
// chooses the painter with Through. Open does all of that for a host that
// has no reason to do it by hand.
func New(ed *slate.Editor) *Model { return newModel(ed, true) }

func newModel(ed shown, linked bool) *Model {
	m := &Model{ed: ed, paint: stdout{}, done: make(chan struct{})}
	// Other programs of this user can read and edit the document through
	// package link, unless SLATE_LINK=0 is set. They cannot save or send it.
	// A mail viewer is not listed: a message is not a document to edit.
	if doc, ok := ed.(*slate.Editor); ok && linked && link.Enabled() {
		m.reg, _ = link.Register(doc, link.Info{})
	}
	return m
}

// NewViewer wraps a mail viewer as New wraps an editor. The caller still
// owns the viewer and closes it. OpenViewer does all of that for a host that
// has no reason to do it by hand.
func NewViewer(v *slate.Viewer) *Model { return newModel(v, false) }

// Describe tells programs that reach the editor through package link what
// the document is, such as "comment on PROJ-123", and whatever else helps
// them choose it among several.
func (m *Model) Describe(title string, meta map[string]string) {
	if m.reg != nil {
		m.reg.Describe(link.Info{Title: title, Meta: meta})
	}
}

// Through makes the model write the image with p. Call it before the
// program starts. A painter that knows the image format of its screen (see
// Painter) gives it to the editor.
func (m *Model) Through(p Painter) {
	m.paint = p
	if format, known := formatOf(p); known {
		m.format = format
		m.ed.SetFormat(format)
	}
}

// Close stops the model's waiting commands. With a detached painter it also
// removes the image, which would stay behind. It closes the editor or the
// viewer only for a model that Open or OpenViewer made.
func (m *Model) Close() {
	defer func() {
		if m.owned {
			m.first.Close()
			m.closeHost()
		}
	}()
	close(m.done)
	if m.reg != nil {
		m.reg.Close()
	}
	if m.paint.Detached() && m.painted != nil {
		time.Sleep(eraseDelay)
		m.paint.Erase(*m.painted)
	}
}

// Init starts listening for frames and asks the terminal for its cell size.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.cellSize(), m.wait(), m.Redraw()}
	if m.asksTerminal() {
		cmds = append(cmds, tea.Raw(requestCellSize))
	}
	if asksImages(m.paint) {
		cmds = append(cmds, tea.Raw(requestAttributes))
	}
	if m.paint.Changes() != nil {
		cmds = append(cmds, m.waitOuter())
	}
	if m.paint.Wiped() != nil {
		cmds = append(cmds, m.waitWiped())
	}
	if m.owned {
		cmds = append(cmds, tea.RequestBackgroundColor, tea.RequestForegroundColor)
		if m.mute && m.term.Theme != nil {
			cmds = append(cmds, m.watchTheme())
		}
	}
	return tea.Batch(cmds...)
}

// asksImages reports whether a block asks the terminal what images it shows.
// The answer is for the screen the default painter writes to. A detached
// painter writes to another, and a painter that names its format knows what
// its screen shows. SLATE_FORCE=1 draws whatever the answer.
func asksImages(p Painter) bool {
	_, known := formatOf(p)
	return !known && !p.Detached() && !forced()
}

// noImage returns the notice for a terminal that answered attrs to
// requestAttributes, or "" when it shows the images slate draws. host names
// the multiplexer the program runs in, if any.
func noImage(attrs []int, host string) string {
	if slices.Contains(attrs, sixelAttribute) {
		return ""
	}
	where := "This terminal"
	if host != "" {
		where = "This " + host + " pane"
	}
	return where + " reports that it shows no Sixel images, so slate has nothing to draw with here. " +
		"Set SLATE_FORCE=1 to draw all the same."
}

// Notice returns the text the block shows in place of the editor, or "" when
// the editor is drawn. The block has a notice when the terminal, or the
// multiplexer's pane, reports that it shows no image slate can draw.
func (m *Model) Notice() string { return m.notice }

// attributes takes the terminal's answer to requestAttributes.
func (m *Model) attributes(attrs []int) tea.Cmd {
	if !asksImages(m.paint) {
		return nil
	}
	notice := noImage(attrs, m.host)
	if notice == m.notice {
		return nil
	}
	m.notice = notice
	if notice != "" {
		m.painted = nil
		return nil
	}
	return m.Redraw()
}

// wrap breaks text into lines of at most w characters, at spaces where it
// can.
func wrap(text string, w int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		for len(word) > w {
			if line != "" {
				lines, line = append(lines, line), ""
			}
			lines, word = append(lines, word[:w]), word[w:]
		}
		switch {
		case line == "":
			line = word
		case len(line)+1+len(word) <= w:
			line += " " + word
		default:
			lines, line = append(lines, line), word
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// cellMsg is a cell size from SLATE_CELL or from the painter.
type cellMsg struct{ w, h int }

// cellSize reports the cell size that SLATE_CELL names, or else the one the
// painter knows.
func (m *Model) cellSize() tea.Cmd {
	return func() tea.Msg {
		if w, h, ok := slate.EnvCellSize(); ok {
			return m.own(cellMsg{w, h})
		}
		if w, h, ok := m.paint.CellSize(); ok {
			return m.own(cellMsg{w, h})
		}
		return nil
	}
}

// asksTerminal reports whether the answer to CSI 16 t is the size of the
// cells the image is drawn on. A detached painter writes to another screen
// than the one that answers, and SLATE_CELL settles the size by itself.
func (m *Model) asksTerminal() bool {
	_, _, fixed := slate.EnvCellSize()
	return !fixed && !m.paint.Detached()
}

func (m *Model) setCell(w, h int) tea.Cmd {
	m.cellW, m.cellH = w, h
	m.ed.SetCellSize(w, h)
	// Text is sized to the cell so that it tracks the terminal's zoom.
	m.ed.SetTheme(slate.Theme{FontSize: h * 3 / 4})
	return m.Redraw()
}

func (m *Model) waitOuter() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-m.paint.Changes():
			return m.own(outerMsg{})
		case <-m.done:
			return nil
		}
	}
}

func (m *Model) waitWiped() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-m.paint.Wiped():
			return m.own(wipedMsg{})
		case <-m.done:
			return nil
		}
	}
}

// target returns the cells the painter draws the block in and whether it
// can be drawn now.
func (m *Model) target() (Rect, bool) {
	return m.paint.Place(m.winW, m.winH, Rect{m.x, m.y, m.w, m.h})
}

// place tells the editor where the painter draws the block.
func (m *Model) place() {
	at, _ := m.target()
	m.ed.SetRect(at.X+1, at.Y+1, m.w, m.h)
}

// moved handles a change in where a detached painter draws the block or
// whether it shows.
func (m *Model) moved() tea.Cmd {
	now, visible := m.target()
	m.place()
	if m.painted != nil && (!visible || *m.painted != now) {
		// The terminal shows another view. Parts of the image remain in it.
		m.paint.Leave()
		old := *m.painted
		m.painted = nil
		return tea.Tick(eraseDelay, func(time.Time) tea.Msg { return m.own(eraseMsg(old)) })
	}
	if visible {
		return m.Redraw()
	}
	return nil
}

func (m *Model) wait() tea.Cmd {
	ed, n := m.ed, m.shows
	return func() tea.Msg {
		select {
		case <-ed.Updates():
			return m.own(updateMsg(n))
		case <-m.done:
			return nil
		}
	}
}

// NewEditor makes another editor for the block to show: one with the block's
// size, cell size and colours. The caller closes it. Show puts it on screen.
// A block that Open made gives it the terminal's colours as its own editor
// has them, and opts.Theme is left out.
func (m *Model) NewEditor(opts slate.Options) (*slate.Editor, error) {
	return slate.New(m.EditorOptions(opts))
}

// EditorOptions returns opts with the block's place, size, cell size and
// colours filled in, for a host that calls slate.New itself: in a command,
// away from the goroutine that runs Update, which is where EditorOptions,
// like every method of the model, must be called. Show gives the editor
// whatever of these changed in between.
func (m *Model) EditorOptions(opts slate.Options) slate.Options {
	at, _ := m.target()
	opts.Col, opts.Row, opts.Cols, opts.Rows = at.X+1, at.Y+1, m.w, m.h
	opts.CellWidth, opts.CellHeight = m.cellW, m.cellH
	if opts.Format == nil {
		opts.Format = m.format
	}
	opts.Theme = m.terminal
	if m.owned {
		if m.reported.Background != "" {
			opts.Theme.Background = m.reported.Background
		}
		if m.reported.Foreground != "" {
			opts.Theme.Foreground = m.reported.Foreground
		}
	}
	if m.cellH > 0 {
		opts.Theme.FontSize = m.cellH * 3 / 4
	}
	return opts
}

// dress gives an editor the colours and text size the block has now.
func (m *Model) dress(ed shown) {
	if m.owned {
		ed.SetTheme(m.terminal)
		ed.SetTheme(m.reported)
	}
	if m.cellH > 0 {
		ed.SetCellSize(m.cellW, m.cellH)
		ed.SetTheme(slate.Theme{FontSize: m.cellH * 3 / 4})
	}
	if m.owned {
		ed.SetTheme(m.custom)
	}
}

// Show makes the block draw ed in place of the editor it shows, as a tab
// bar does. The block's rectangle, painter and colours stay. Keys, the mouse
// and pastes go to ed from now on. The editor shown before keeps its
// document, cursor and undo history, and Show brings it back. A host takes
// the focus from an editor it hides, which stops its cursor from blinking.
func (m *Model) Show(ed *slate.Editor) tea.Cmd { return m.show(ed) }

// ShowViewer makes the block draw a mail viewer in place of what it shows,
// as Show does with an editor. A mail program keeps one block for the
// message it shows and the editor it writes a reply in, and changes between
// them. NewViewer and ViewerOptions make a viewer that fits the block.
func (m *Model) ShowViewer(v *slate.Viewer) tea.Cmd { return m.show(v) }

func (m *Model) show(ed shown) tea.Cmd {
	if ed == m.ed {
		return nil
	}
	m.ed = ed
	m.shows++
	m.dragging = slate.NoButton
	m.place()
	m.dress(ed)
	return tea.Batch(m.wait(), m.Redraw())
}

// SetRect places the block at window cell (x, y), counted from 0, with the
// given size. Call it from the host's layout, then show View at that place.
func (m *Model) SetRect(x, y, w, h int) tea.Cmd {
	if w < 1 || h < 1 {
		return nil
	}
	m.x, m.y, m.w, m.h = x, y, w, h
	m.place()
	if at, _ := m.target(); m.painted != nil && *m.painted != at {
		// The host's next frame blanks the cells the block leaves. The
		// painter must not take that for a wipe and write the image there
		// again. A draw before the redraw could be left behind too: the
		// terminal may never show the frame for this place.
		m.paint.Leave()
		m.moving = true
	}
	return m.Redraw()
}

// Redraw repaints the whole block shortly after the current frame. Calls
// made close together end in one repaint. For a popup over the block, use
// Cover.
func (m *Model) Redraw() tea.Cmd {
	m.redraws++
	n := m.redraws
	return tea.Tick(redrawDelay, func(time.Time) tea.Msg { return m.own(redrawMsg(n)) })
}

// Cover tells the model that the host shows something over the block, such
// as a popup, or has stopped doing so. While the block is covered the model
// writes no image, which would hide what the host drew. The editor keeps
// its changes and the model draws them when the cover is gone.
//
// The image also goes from the cells the cover leaves blank. The host's
// frame writes only the cells that changed, the ones with the cover's text,
// and the image would stay in the rest. A detached painter erases it. In
// the host's own terminal the screen is cleared and drawn again in full.
func (m *Model) Cover(on bool) tea.Cmd {
	if m.covered == on {
		return nil
	}
	m.covered = on
	if !on {
		return m.Redraw()
	}
	m.paint.Leave() // a painter that writes again after a wipe would draw over the cover
	if m.painted == nil {
		return nil
	}
	old := *m.painted
	m.painted = nil
	if !m.paint.Detached() {
		return tea.ClearScreen
	}
	return tea.Tick(eraseDelay, func(time.Time) tea.Msg { return m.own(eraseMsg(old)) })
}

// Contains reports whether window cell (x, y) is inside the block.
func (m *Model) Contains(x, y int) bool {
	return x >= m.x && x < m.x+m.w && y >= m.y && y < m.y+m.h
}

// View returns the blank cells that reserve the block's rectangle. A block
// that cannot be drawn has its notice in them: see Notice.
func (m *Model) View() string {
	if m.w < 1 || m.h < 1 {
		return ""
	}
	var text []string
	if m.notice != "" {
		text = wrap(m.notice, m.w)
	}
	rows := make([]string, m.h)
	for i := range rows {
		if i < len(text) {
			rows[i] = text[i]
		}
		rows[i] += strings.Repeat(" ", m.w-len(rows[i]))
	}
	return strings.Join(rows, "\n")
}

// Update handles keys, mouse events, pastes and the model's own messages.
// Pass it every message the host does not consume itself. A message of
// another block is ignored, so a host with several blocks passes each of
// them every message.
func (m *Model) Update(msg tea.Msg) tea.Cmd {
	if own, ok := msg.(ownMsg); ok {
		if own.m != m {
			return nil
		}
		msg = own.msg
	}
	if cmd, ok := m.terminalTheme(msg); ok {
		return cmd
	}
	if m.notice != "" {
		switch msg.(type) {
		case tea.PasteMsg, tea.KeyPressMsg, tea.MouseClickMsg, tea.MouseReleaseMsg, tea.MouseMotionMsg, tea.MouseWheelMsg:
			return nil // the editor is not on screen, and nobody types into it unseen
		}
	}
	switch msg := msg.(type) {
	case updateMsg:
		if int(msg) != m.shows {
			return nil // from an editor shown before; Show waits on the new one
		}
		cmds := []tea.Cmd{m.draw(Rows), m.wait()}
		// A blink of the cursor is not worth a whole image: the painter's
		// copy may show the cursor in its other state.
		if m.paint.Detached() && !m.ed.Blinked() {
			m.partials++
			n := m.partials
			cmds = append(cmds, tea.Tick(settleDelay, func(time.Time) tea.Msg { return m.own(settleMsg(n)) }))
		}
		return tea.Batch(cmds...)
	case settleMsg:
		// The painter's copy of the image is older than the block. A wipe
		// now would bring the old one back for a moment.
		if int(msg) == m.partials && m.painted != nil {
			return m.draw(Whole)
		}
	case redrawMsg:
		if int(msg) != m.redraws {
			return nil // a later Redraw is on its way
		}
		m.moving = false
		return m.draw(Placed)
	case wipedMsg:
		// Something repainted the block's cells, as Herdr does when its
		// window gets the keyboard focus back, and the image went with them.
		if m.painted != nil {
			return tea.Batch(m.draw(Placed), m.waitWiped())
		}
		return m.waitWiped()
	case outerMsg:
		return tea.Batch(m.moved(), m.waitOuter())
	case eraseMsg:
		m.paint.Erase(Rect(msg))
		if _, visible := m.target(); visible {
			return m.Redraw() // the erased cells may lie under the block's new place
		}
	case tea.FocusMsg:
		// The window's return to the keyboard focus is when a detached
		// image is most often lost. The painter reports a loss it can see.
		// These two draws cover one it cannot.
		if !m.paint.Detached() {
			return nil
		}
		again := func(time.Time) tea.Msg { return m.own(againMsg{}) }
		return tea.Batch(tea.Tick(200*time.Millisecond, again), tea.Tick(time.Second, again))
	case againMsg:
		if m.painted != nil {
			return m.draw(Whole)
		}
	case cellMsg:
		return m.setCell(msg.w, msg.h)
	case uv.CellSizeEvent:
		if m.asksTerminal() {
			return m.setCell(msg.Width, msg.Height)
		}
	case uv.PrimaryDeviceAttributesEvent:
		return m.attributes(msg)
	case tea.WindowSizeMsg:
		m.winW, m.winH = msg.Width, msg.Height
		if m.paint.Detached() {
			return m.moved()
		}
		// A zoom changes the cell size and reports as a resize.
		if m.asksTerminal() {
			return tea.Raw(requestCellSize)
		}
	case tea.PasteMsg:
		// A terminal can paste text alone. One with nothing to paste, because
		// the clipboard holds an image, sends an empty paste.
		if ed, ok := m.ed.(*slate.Editor); ok && msg.Content != "" {
			ed.Paste(msg.Content)
		} else if ok {
			ed.PasteImage()
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	case tea.MouseClickMsg:
		if m.Contains(msg.X, msg.Y) {
			m.dragging = button(msg.Button)
			m.mouse(msg.X, msg.Y, m.dragging, slate.Press, msg.Mod)
		}
	case tea.MouseReleaseMsg:
		if m.dragging != slate.NoButton {
			m.mouse(msg.X, msg.Y, m.dragging, slate.Release, msg.Mod)
			m.dragging = slate.NoButton
		}
	case tea.MouseMotionMsg:
		if m.dragging != slate.NoButton {
			m.mouse(msg.X, msg.Y, m.dragging, slate.Motion, msg.Mod)
		} else if _, mail := m.ed.(*slate.Viewer); mail && m.Contains(msg.X, msg.Y) {
			// A viewer says which link the mouse is over: see slate.Hovered.
			// A terminal reports the mouse without a button held only where
			// the host asks for every motion.
			m.mouse(msg.X, msg.Y, slate.NoButton, slate.Motion, msg.Mod)
		}
	case tea.MouseWheelMsg:
		if m.Contains(msg.X, msg.Y) {
			switch msg.Button {
			case tea.MouseWheelUp:
				m.mouse(msg.X, msg.Y, slate.NoButton, slate.WheelUp, msg.Mod)
			case tea.MouseWheelDown:
				m.mouse(msg.X, msg.Y, slate.NoButton, slate.WheelDown, msg.Mod)
			}
		}
	}
	return nil
}

// draw writes the editor's picture: the rows that changed, or every row
// for the other kinds.
func (m *Model) draw(kind Kind) tea.Cmd {
	if m.covered || m.moving {
		return nil // Cover(false) or the redraw after the move draws the whole block
	}
	if m.notice != "" {
		return nil // the terminal shows no image; the block's cells hold the notice
	}
	if kind != Rows {
		m.ed.Invalidate()
	}
	at, visible := m.target()
	if !visible {
		return nil // the editor keeps the frame until the block shows again
	}
	seq := m.ed.Draw()
	if seq == nil {
		return nil
	}
	m.draws++
	m.drawBytes += len(seq)
	m.painted = &at
	return m.paint.Draw(at, seq, kind)
}

// Stats returns how many times the image was written and the bytes sent, for
// diagnostics.
func (m *Model) Stats() (draws, bytes int) { return m.draws, m.drawBytes }

func (m *Model) mouse(x, y int, b slate.MouseButton, action slate.MouseAction, mod tea.KeyMod) {
	// A drag may leave the block; the editor gets the nearest cell.
	ev := slate.Mouse{
		Col:    min(max(x-m.x, 0), m.w-1),
		Row:    min(max(y-m.y, 0), m.h-1),
		Button: b, Action: action, Mod: mods(mod),
	}
	m.ed.Mouse(ev)
}

func button(b tea.MouseButton) slate.MouseButton {
	switch b {
	case tea.MouseLeft:
		return slate.LeftButton
	case tea.MouseMiddle:
		return slate.MiddleButton
	case tea.MouseRight:
		return slate.RightButton
	}
	return slate.NoButton
}

func mods(m tea.KeyMod) slate.Mod {
	var out slate.Mod
	if m&tea.ModShift != 0 {
		out |= slate.Shift
	}
	if m&tea.ModAlt != 0 {
		out |= slate.Alt
	}
	if m&tea.ModCtrl != 0 {
		out |= slate.Ctrl
	}
	if m&tea.ModMeta != 0 {
		out |= slate.Meta
	}
	return out
}

var keyNames = map[rune]string{
	tea.KeyEnter: "Enter", tea.KeyBackspace: "Backspace", tea.KeyTab: "Tab", tea.KeyEscape: "Escape",
	tea.KeyUp: "ArrowUp", tea.KeyDown: "ArrowDown", tea.KeyLeft: "ArrowLeft", tea.KeyRight: "ArrowRight",
	tea.KeyHome: "Home", tea.KeyEnd: "End", tea.KeyPgUp: "PageUp", tea.KeyPgDown: "PageDown",
	tea.KeyInsert: "Insert", tea.KeyDelete: "Delete", tea.KeySpace: " ",
}

// key forwards a key press. Ctrl+C and Ctrl+X copy and cut to the system
// clipboard, because the terminal cannot select text inside an image.
func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	mod := mods(k.Mod)
	if mod == slate.Ctrl && (k.Code == 'c' || k.Code == 'x') {
		result := m.ed.Selected(k.Code == 'x')
		return func() tea.Msg {
			if s := <-result; s != "" {
				return tea.SetClipboard(s)()
			}
			return nil
		}
	}

	// A terminal that binds ctrl+v sends no key for it, and some then send
	// nothing at all for an image. alt+v reaches the block in those.
	if ed, ok := m.ed.(*slate.Editor); ok && k.Code == 'v' && (mod == slate.Ctrl || mod == slate.Alt) && ed.StoresImages() {
		ed.PasteImage()
		return nil
	}

	switch key, text, ok := translate(k); {
	case text != "":
		if ed, isEditor := m.ed.(*slate.Editor); isEditor {
			ed.Paste(text)
		}
	case ok:
		m.ed.Key(key)
	}
	return nil
}

// translate turns a Bubble Tea key press into the editor's key, or into
// text to insert when the press carries more than one character. ok is false
// for a press the editor has no use for.
func translate(k tea.KeyPressMsg) (key slate.Key, text string, ok bool) {
	key.Mod = mods(k.Mod)
	if (k.Code == 'h' || k.Code == 'w') && key.Mod == slate.Ctrl {
		// A terminal sends Ctrl+Backspace as the byte Ctrl+H makes. Ctrl+W
		// deletes a word in a shell, and some terminal settings send it for
		// Ctrl+Backspace. The editor has no other use for either.
		return slate.Key{Name: "Backspace", Mod: slate.Ctrl}, "", true
	}
	switch name, special := keyNames[k.Code]; {
	case special:
		key.Name = name
	case utf8.RuneCountInString(k.Text) > 1:
		// Composed input arrives as a string.
		return slate.Key{}, k.Text, false
	case k.Text != "":
		key.Name, key.Text = k.Text, k.Text
		key.Mod &^= slate.Shift // the shift is already in the character
	case k.Code >= 0x20 && k.Code < utf8.MaxRune && utf8.ValidRune(k.Code) && k.Code < 0xE000:
		key.Name = string(k.Code)
	default:
		return slate.Key{}, "", false
	}
	return key, "", true
}
