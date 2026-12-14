package slate

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lawsmd/slate/graphics"
	"github.com/lawsmd/slate/internal/picture"
)

//go:embed web/dist/mail.html
var mailHTML string

// MaxMessage is the most bytes of a message's HTML, or of its text, that a
// Viewer shows. What is longer is cut there, and Loaded says so.
const MaxMessage = 8 << 20

// Message is one mail message as a Viewer shows it. Package mail makes one
// from a message as it arrives.
//
// A message is not trusted. Its HTML is shown with nothing that runs and
// nothing that reaches a server: see Viewer.
type Message struct {
	// HTML is the message's text/html body. Empty shows Text.
	HTML string
	// Text is the message's text/plain body.
	Text string
	// Flowed says Text is format=flowed (RFC 3676): a line that ends in a
	// space goes on in the next. With DelSp that space is not part of the
	// text.
	Flowed, DelSp bool
	// Part returns a picture that came with the message, by the Content-ID
	// the HTML names it with in an address such as "cid:logo@example": cid
	// is "logo@example". mime is not relied on. Nil shows no such picture.
	Part func(ctx context.Context, cid string) (mime string, data []byte, err error)
	// Remote shows the message's pictures from the web from the start, as
	// LoadRemote does later. A host sets it for a sender the user trusts.
	Remote bool
}

// ViewerOptions configures NewViewer. The zero value is an 80 by 24 cell
// block with the default theme that shows no picture from the web.
type ViewerOptions struct {
	// Theme sets the colours and fonts of plain-text messages and of the
	// block while it is empty. An HTML message is shown in its own colours
	// on white.
	Theme Theme
	// Zoom shows a message larger or smaller than its own sizes. 0 means 1.
	// A message's sizes follow the terminal's text size besides.
	Zoom float64
	// Remote fetches a picture a message has on the web, for a message
	// whose remote pictures are to be shown: see Message.Remote and
	// LoadRemote. url is an http or https address. The browser itself
	// fetches nothing. Nil shows no picture from the web. Package mail has
	// a Fetcher for it.
	Remote func(ctx context.Context, url string) (mime string, data []byte, err error)

	// Col and Row are the terminal cell of the block's top-left corner,
	// counted from 1. Cols and Rows are its size in cells.
	Col, Row, Cols, Rows int
	// CellWidth and CellHeight are the pixel size of one terminal cell.
	// The default is 10 by 20.
	CellWidth, CellHeight int
	// Format makes the image format that Draw writes. Nil means
	// graphics.Sixel.
	Format func() graphics.Format
	// BrowserPath is the browser executable, as in Options.
	BrowserPath string
}

// Loaded says the viewer shows the message given to Show: its text, and
// every picture it may show for now. It is reported again after LoadRemote.
type Loaded struct {
	// Blocked counts the pictures on the web that are not shown because
	// remote pictures are not allowed for the message. LoadRemote shows
	// them.
	Blocked int
	// Failed counts the pictures that could not be had or read.
	Failed int
	// Background is the colour behind the message, as "#rrggbb". See
	// Viewer.Background.
	Background string
	// Truncated says the message was longer than MaxMessage and is shown
	// cut.
	Truncated bool
}

// Hovered says the mouse is over a link to Href, or with an empty Href that
// it has left the link. A host shows the address, which a link's text may
// misstate.
type Hovered struct {
	Href string
}

// Scrolled says where the view is in the message, in pixels: the message is
// Height tall, the block shows View of it, from Top down.
type Scrolled struct {
	Top, Height, View int
}

// Blocked says the browser tried to load URL for a message and was stopped.
// It is reported for what the viewer's other guards let through, and a host
// need do nothing about it.
type Blocked struct {
	URL string
}

func (Loaded) event()   {}
func (Hovered) event()  {}
func (Scrolled) event() {}
func (Blocked) event()  {}

// showWait is how long a message has to be drawn before the viewer takes
// its page for stuck.
var showWait = 20 * time.Second

// Viewer is a block that shows one mail message at a time, read-only,
// backed by a page of the shared browser. Draw, SetRect, Mouse and the rest
// work as an Editor's do.
//
// The message is not trusted, and the viewer keeps it from doing anything
// but be read:
//
//   - The message is shown in a frame that runs no script. Before that, its
//     scripts, frames, forms and event handlers are taken out.
//   - The browser loads nothing for it. The page's policy allows only
//     pictures the page already holds, every request the browser still
//     makes is failed and reported as Blocked, and the browser has no
//     network (see browser.Options).
//   - A picture that came with the message is had from Message.Part, and
//     one on the web from ViewerOptions.Remote, only once the host allows
//     that. Each is decoded here and sent to the page as a still picture.
//   - A link is not followed. A click on one reports Followed, and the host
//     decides what to open.
//
// A terminal reports the mouse by the cell, and a link in the small type of
// a footer is lower than a cell. The mouse is over a link, and a click
// follows it, when the link is the nearest one inside the cell the mouse is
// in. Hovered names that link before any click.
type Viewer struct {
	block
	opts ViewerOptions

	// The block's mutex guards these.
	msg        Message
	has        bool    // Show has been called
	gen        int     // counts the messages shown
	stood      int     // the newest message the page said it had drawn
	falls      int     // how often the page went down with the message standing
	remote     bool    // the message's pictures from the web are shown
	truncated  bool    // the message is shown cut
	zoom       float64 // as ViewerOptions.Zoom
	background string  // as the page last reported it
}

// NewViewer opens a viewer that shows nothing yet. The first block of a
// process starts the browser, unless Warm did so before.
func NewViewer(opts ViewerOptions) (*Viewer, error) {
	v := &Viewer{opts: opts, zoom: opts.Zoom}
	at := place{opts.Col, opts.Row, opts.Cols, opts.Rows, opts.CellWidth, opts.CellHeight, opts.Format}
	if err := v.setup(v, at, opts.Theme, opts.BrowserPath); err != nil {
		return nil, err
	}
	return v, nil
}

func (v *Viewer) html() string { return mailHTML }

// prepare fails every request the page makes. The page is meant to make
// none: this stops one that the page's policy let through.
func (v *Viewer) prepare(pg *page) error {
	pg.conn.Handle(pg.sess, "Fetch.requestPaused", func(raw json.RawMessage) {
		var ev struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		// The handler runs where the browser's answers are read, and must
		// not wait for one.
		go func() {
			pg.conn.Send(pg.sess, "Fetch.failRequest",
				map[string]any{"requestId": ev.RequestID, "errorReason": "BlockedByClient"})
			v.emit(Blocked{URL: ev.Request.URL})
		}()
	})
	return pg.conn.Call(pg.sess, "Fetch.enable",
		map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}, nil)
}

// start gives a new page the viewer's settings and its message. A page that
// takes the place of one that went down gets the message again only when
// the old page had drawn it: a message that brings the page down as it is
// shown would do so again.
func (v *Viewer) start(pg *page) error {
	v.mu.Lock()
	settings := map[string]any{"theme": maps.Clone(v.theme), "cell": []int{v.cellW, v.cellH}}
	if v.zoom > 0 {
		settings["zoom"] = v.zoom
	}
	gen, show, fell := v.gen, v.has, false
	if show && (v.stood < gen || v.falls >= 2) {
		show, fell = false, true
		v.has, v.msg = false, Message{}
	} else if show {
		v.falls++
	}
	v.mu.Unlock()

	if err := v.eval(pg, nil, "slate.configure", settings); err != nil {
		return err
	}
	if fell {
		v.emit(Failed{Op: "show", Err: errors.New("slate: the message brought its page down and is not shown")})
	}
	if show {
		return v.send(pg, gen)
	}
	return nil
}

// send gives the page message gen, unless a later one has been given since.
func (v *Viewer) send(pg *page, gen int) error {
	v.mu.Lock()
	m, now := v.msg, v.gen
	v.mu.Unlock()
	if gen != now {
		return nil
	}
	arg := map[string]any{"gen": gen, "remote": m.Remote && v.opts.Remote != nil}
	if m.HTML != "" {
		arg["html"] = m.HTML
	} else {
		arg["text"], arg["flowed"], arg["delsp"] = m.Text, m.Flowed, m.DelSp
	}
	// A page that does not draw the message in time is taken for one that
	// went down, and is replaced.
	time.AfterFunc(showWait, func() {
		v.mu.Lock()
		stuck := v.gen == gen && v.stood < gen && v.has
		v.mu.Unlock()
		if stuck && v.pg.Load() == pg {
			pg.crashOnce.Do(func() { close(pg.crashed) })
		}
	})
	return v.eval(pg, nil, "slate.show", arg)
}

// message handles one message from the viewer page's script.
func (v *Viewer) message(pg *page, kind string, payload []byte) {
	var msg struct {
		ID         int    `json:"id"`
		Gen        int    `json:"gen"`
		URL        string `json:"url"`
		Width      int    `json:"width"`
		Href       string `json:"href"`
		Text       string `json:"text"`
		Top        int    `json:"top"`
		Height     int    `json:"height"`
		View       int    `json:"view"`
		Blocked    int    `json:"blocked"`
		Failed     int    `json:"failed"`
		Background string `json:"background"`
	}
	if json.Unmarshal(payload, &msg) != nil {
		return
	}
	if kind == "asset" {
		go v.answerAsset(pg, msg.ID, msg.Gen, msg.URL, msg.Width)
		return
	}
	v.mu.Lock()
	current := msg.Gen == v.gen
	truncated := v.truncated
	switch {
	case kind == "shown" && msg.Gen > v.stood:
		v.stood = msg.Gen
	case kind == "loaded" && current:
		v.background = msg.Background
	}
	v.mu.Unlock()
	if !current {
		return // about a message that is no longer shown
	}
	switch kind {
	case "loaded":
		v.touched.Store(true)
		v.emit(Loaded{Blocked: msg.Blocked, Failed: msg.Failed, Background: msg.Background, Truncated: truncated})
	case "follow":
		if msg.Href != "" {
			v.emit(Followed{Href: msg.Href, Text: msg.Text})
		}
	case "hover":
		v.emit(Hovered{Href: msg.Href})
	case "scroll":
		v.emit(Scrolled{Top: msg.Top, Height: msg.Height, View: msg.View})
	}
}

// answerAsset sends the page a picture of message gen, or null when there
// is none to show.
func (v *Viewer) answerAsset(pg *page, id, gen int, address string, width int) {
	var answer any
	defer func() {
		v.touched.Store(true)
		v.eval(pg, nil, "slate.resolve", id, answer)
	}()
	v.mu.Lock()
	m, now, remote := v.msg, v.gen, v.remote
	v.mu.Unlock()
	if gen != now {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var raw []byte
	var err error
	switch scheme, rest, _ := strings.Cut(address, ":"); strings.ToLower(scheme) {
	case "cid":
		if m.Part == nil {
			return
		}
		_, raw, err = m.Part(ctx, contentID(rest))
	case "data":
		raw, err = dataURL(rest)
	case "http", "https":
		if !remote || v.opts.Remote == nil {
			return
		}
		_, raw, err = v.opts.Remote(ctx, address)
	default:
		return
	}
	if err != nil || len(raw) == 0 {
		return
	}
	mime, data, err := picture.Fit(raw, min(max(width, 16), 4096))
	if err != nil {
		return
	}
	answer = map[string]string{"mime": mime, "data": base64.StdEncoding.EncodeToString(data)}
}

// contentID returns a Content-ID as a message part's header holds it, from
// what follows "cid:" in an address.
func contentID(s string) string {
	if plain, err := url.PathUnescape(s); err == nil {
		s = plain
	}
	return strings.Trim(strings.TrimSpace(s), "<>")
}

// dataURL returns the bytes of a "data:" address, given what follows the
// scheme.
func dataURL(rest string) ([]byte, error) {
	if len(rest) > picture.MaxBytes*4/3+1024 {
		return nil, picture.ErrTooLarge
	}
	head, body, found := strings.Cut(rest, ",")
	if !found {
		return nil, errors.New("slate: a data address without data")
	}
	plain, err := url.PathUnescape(body)
	if err != nil {
		plain = body
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(head)), ";base64") {
		return []byte(plain), nil
	}
	plain = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, plain)
	return base64.StdEncoding.WithPadding(base64.NoPadding).DecodeString(strings.TrimRight(plain, "="))
}

// cut returns s shortened to MaxMessage bytes, at the end of a character.
func cut(s string) (string, bool) {
	if len(s) <= MaxMessage {
		return s, false
	}
	n := MaxMessage
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

// Show shows a message in place of the one shown. Pictures from the web
// are held back again unless m.Remote is set. Loaded reports when the
// message stands.
func (v *Viewer) Show(m Message) {
	var long, longText bool
	m.HTML, long = cut(m.HTML)
	m.Text, longText = cut(m.Text)
	v.mu.Lock()
	v.gen++
	gen := v.gen
	v.msg, v.has, v.falls = m, true, 0
	v.remote = m.Remote
	v.truncated = long || (longText && m.HTML == "")
	v.mu.Unlock()
	v.post("Show", func(pg *page) error { return v.send(pg, gen) })
}

// LoadRemote shows the pictures that the message shown has on the web,
// which ViewerOptions.Remote fetches. It holds for that message only.
func (v *Viewer) LoadRemote() {
	v.mu.Lock()
	gen := v.gen
	v.remote = v.opts.Remote != nil
	v.mu.Unlock()
	v.post("LoadRemote", func(pg *page) error {
		v.mu.Lock()
		now := v.gen
		v.mu.Unlock()
		if now != gen {
			return nil
		}
		return v.eval(pg, nil, "slate.loadRemote")
	})
}

// SetZoom changes how much larger than its own sizes a message is shown.
func (v *Viewer) SetZoom(zoom float64) {
	if zoom <= 0 {
		return
	}
	v.mu.Lock()
	v.zoom = zoom
	v.mu.Unlock()
	v.post("SetZoom", func(pg *page) error {
		return v.eval(pg, nil, "slate.configure", map[string]any{"zoom": zoom})
	})
}

// SetCellSize sets the pixel size of one terminal cell, as a block's does.
// The page is told it too. The mouse is placed at the middle of the cell it
// is in, and a link lower than a cell is looked for through the whole of
// that cell: see Mouse.
func (v *Viewer) SetCellSize(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	v.block.SetCellSize(width, height)
	v.post("SetCellSize", func(pg *page) error {
		return v.eval(pg, nil, "slate.configure", map[string]any{"cell": []int{width, height}})
	})
}

// Background returns the colour behind the message shown, as "#rrggbb": a
// message's own, white for an HTML message that sets none, or the theme's
// for plain text. It is empty until the first Loaded. A host draws the
// cells of the block in it, as it does with an editor's background.
func (v *Viewer) Background() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.background
}

// Text returns the message as text, as it reads on screen.
func (v *Viewer) Text(ctx context.Context) (string, error) {
	return get[string](ctx, v, "slate.text")
}

// Anchor is one link of a message: the address it leads to, and the text it
// shows. Both were written by the sender, and the text may misstate the
// address.
type Anchor struct {
	Href string `json:"href"`
	Text string `json:"text"`
}

// Links returns the links of the message shown, in the message's order. A
// link the viewer would not report as Followed is left out: one that runs a
// script, and one to a place inside the message. A link around a picture
// has the picture's description for its text.
func (v *Viewer) Links(ctx context.Context) ([]Anchor, error) {
	return get[[]Anchor](ctx, v, "slate.links")
}

// Key scrolls the message: the arrow keys by a line, PageUp, PageDown and
// the space bar by a page, Home and End to either end. Ctrl+A selects the
// whole message. No other key does anything, and nothing is typed.
func (v *Viewer) Key(k Key) {
	how, n := "", 1
	switch k.Name {
	case "ArrowDown":
		how = "line"
	case "ArrowUp":
		how, n = "line", -1
	case "PageDown":
		how = "page"
	case "PageUp":
		how, n = "page", -1
	case " ":
		how = "page"
		if k.Mod&Shift != 0 {
			n = -1
		}
	case "Home":
		how = "home"
	case "End":
		how = "end"
	case "a":
		if k.Mod == Ctrl {
			v.post("Key", func(pg *page) error { return v.eval(pg, nil, "slate.selectAll") })
		}
		return
	default:
		return
	}
	v.post("Key", func(pg *page) error { return v.eval(pg, nil, "slate.scroll", how, n) })
}

// Copy returns the selected text. The terminal cannot select text inside the
// block, so the host puts this on the clipboard itself.
func (v *Viewer) Copy(ctx context.Context) (string, error) {
	return get[string](ctx, v, "slate.selection")
}

// Selected returns the selected text as Copy does, without waiting: the
// text arrives on the returned channel, empty when there is none. cut does
// nothing: a message is not changed. The method is an Editor's too, and a
// host calls either alike.
func (v *Viewer) Selected(cut bool) <-chan string {
	out := make(chan string, 1)
	run := func() {
		var s string
		v.eval(v.pg.Load(), &s, "slate.selection")
		out <- s
	}
	v.touched.Store(true)
	select {
	case v.queue <- run:
	case <-v.done:
		out <- ""
	}
	return out
}
