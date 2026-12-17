// Package slate is a rich-text Markdown editing block for terminal
// applications. A headless browser runs the editor; slate forwards the
// host's keys and mouse events to it and returns each changed frame as Sixel
// for the host to write into a rectangle of the terminal.
//
// One browser serves every editor of a process, each in its own page. Calls
// that change the editor return at once and reach the page in the order they
// were made. Calls that return something from the page wait for it and take
// a context.
package slate

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lawsmd/slate/browser"
	"github.com/lawsmd/slate/graphics"
)

//go:generate npm --prefix web run build

//go:embed web/dist/index.html
var pageHTML string

// Page returns the editor's page: one HTML document with its script and
// styles inside it. A host that shows the editor in a browser of its own
// serves it. The page then sends its messages through the function the host
// names, where a terminal's page calls the DevTools binding. See
// web/src/host.ts and web/src/served.ts.
func Page() string { return pageHTML }

// ErrClosed is returned by calls on an editor after Close.
var ErrClosed = errors.New("slate: the editor is closed")

// Style is how one Markdown construct is drawn.
type Style string

const (
	// Live hides syntax characters until the cursor reaches them, as
	// Obsidian's live preview does.
	Live Style = "live"
	// Block draws the construct as a box or widget, as Jira's editor does.
	// Its syntax shows only while the cursor is on the syntax line itself.
	// Code blocks and tables have a block renderer; other constructs are
	// drawn as Live.
	Block Style = "block"
	// Raw shows the Markdown text as typed.
	Raw Style = "raw"
)

// Render chooses a Style per construct. An empty field keeps the default:
// Block for Code and Table, Live for the others.
type Render struct {
	Heading  Style `json:"heading,omitempty"`
	Emphasis Style `json:"emphasis,omitempty"`
	Link     Style `json:"link,omitempty"`
	List     Style `json:"list,omitempty"`
	Quote    Style `json:"quote,omitempty"`
	Callout  Style `json:"callout,omitempty"`
	Code     Style `json:"code,omitempty"`
	Table    Style `json:"table,omitempty"`
	Rule     Style `json:"rule,omitempty"`
	Mention  Style `json:"mention,omitempty"`
	// WikiLink is for the "obsidian" target's links, embeds, tags and block
	// names.
	WikiLink Style `json:"wikilink,omitempty"`
}

// Mention is one user offered when "@" is typed.
type Mention struct {
	ID   string `json:"id"`   // the platform's account ID
	Name string `json:"name"` // the display name
}

// Link is one note or file offered when "[[" is typed.
type Link struct {
	Text   string `json:"text"`             // what goes between the brackets
	Name   string `json:"name"`             // what the list shows
	Detail string `json:"detail,omitempty"` // shown beside the name, such as the note's folder
}

// Options configures New. The zero value is an 80 by 24 cell block with the
// default theme.
type Options struct {
	// Markdown is the initial document.
	Markdown string
	// Target names where the document goes when it is done: "markdown",
	// the default, "jira", "obsidian" or "text". The target sets the syntax
	// the editor accepts and draws, marks what it cannot carry, and makes
	// the Export. An "obsidian" document is Markdown with Obsidian's wiki
	// links, embeds, tags and block names. A "text" document is plain text:
	// nothing in it is read as Markdown. See web/src/targets.
	Target string
	// Name is the document's name. The editor shows it above the text as a
	// title, as Obsidian shows a note's file name, and the user can edit it
	// there: see Named. Empty shows no title.
	Name   string
	Theme  Theme
	Render Render
	// Mentions searches users for the text typed after "@". Nil turns
	// mention completion off.
	Mentions func(ctx context.Context, query string) ([]Mention, error)
	// Follow makes a click on a link, and alt+enter with the cursor in one,
	// report Followed in place of moving the cursor. The host opens what the
	// link names. The arrow keys still take the cursor into a link.
	Follow bool
	// Links searches notes for the text typed after "[[" and completes the
	// link from the choice. embed is set after "![[", where a picture or
	// another file is as likely as a note. Nil turns the completion off.
	Links func(ctx context.Context, query string, embed bool) ([]Link, error)
	// Linked reports whether a wiki link's target names something. The
	// target is the text before any "#" or "|", such as "Note" or
	// "folder/Note". A link whose target names nothing is drawn dimmed, as
	// Obsidian draws it. Nil draws every link alike. See RefreshLinks.
	Linked func(target string) bool
	// Assets returns a picture the document shows: an embed such as
	// "![[map.png]]" in the "obsidian" target, or in any target an image
	// with a relative path such as "![map](map.png)". name is the embed's
	// target or the image's path. maxWidth is the widest the editor can
	// show the picture, in pixels. The host does well to scale a larger
	// picture down to it, since the editor keeps what it is sent. mime is
	// the picture's type, such as "image/png". With an error the embed
	// stays a link. Nil shows no pictures. The editor fetches no picture
	// itself, and none from the web.
	Assets func(ctx context.Context, name string, maxWidth int) (mime string, data []byte, err error)
	// StoreImage keeps an image the user pastes and returns its name, which
	// the editor writes into the document as a relative path: see
	// PasteImage. mime is the image's type, such as "image/png". The host
	// returns the same image from Assets under that name. Nil turns the
	// pasting of images off.
	//
	// With StoreImage set, the "jira" target exports an image with a
	// relative path as a media node whose id is the path. The host uploads
	// the file and puts the ID Jira gave it in the node before it sends the
	// document.
	StoreImage func(ctx context.Context, mime string, data []byte) (name string, err error)

	// Col and Row are the terminal cell of the block's top-left corner,
	// counted from 1. Cols and Rows are its size in cells.
	Col, Row, Cols, Rows int
	// CellWidth and CellHeight are the pixel size of one terminal cell.
	// The default is 10 by 20.
	CellWidth, CellHeight int
	// Format makes the image format that Draw writes. Nil means
	// graphics.Sixel. SetFormat changes it later.
	Format func() graphics.Format

	// SteadyCursor shows the cursor without blinking. By default it blinks
	// while the editor has focus.
	SteadyCursor bool

	// BrowserPath is the browser executable. Empty means the one that
	// browser.Find returns: the Chromium browser the environment variable
	// SLATE_BROWSER names, or else an installed one. The editors of a
	// process share one browser, so the path counts only when it starts
	// that browser.
	BrowserPath string
}

// Event is something an editor reports through Events: Changed, Named,
// Followed, Restarted or Failed.
type Event interface{ event() }

// Followed says the user clicked a link, or pressed alt+enter with the
// cursor in one. An Editor reports it only with Options.Follow; a Viewer
// reports every click on a link. The block opens nothing: the host does.
type Followed struct {
	// Href is what the link names. For a wiki link it is the text before
	// the divider, such as "Note", "Note#Heading" or "#Heading". For any
	// other link it is the URL as written.
	Href string
	// Wiki says the link is a wiki link: Href names a note or a file.
	Wiki bool
	// Embed says the link is an embed or an image.
	Embed bool
	// Text is the link's text as a Viewer's message shows it, for a host
	// that asks the user before it opens Href. An Editor leaves it empty.
	Text string
}

// Named says the user edited the title to Name, which is never empty. The
// editor still holds the old name. The host renames what the name stands
// for, such as a file, and calls SetName with the name that now holds: the
// new one, or the old one to refuse the change.
type Named struct {
	Name string
}

// Changed says the document changed.
type Changed struct {
	// Rev is the document's revision after the change. It rises by one
	// with each change.
	Rev uint64
	// Origin is who made the change: "user" for the keyboard and mouse,
	// "host" for SetMarkdown, or the name given to Edit.
	Origin string
}

// Restarted says the browser or the editor's page stopped and slate started
// it again with the same document, theme and place.
type Restarted struct{}

// Failed says the editor could not carry out a call that returns no error
// itself, such as Key or SetTheme. Op names the call. With Op "restart" the
// editor could not be started again and is of no further use.
type Failed struct {
	Op  string
	Err error
}

func (Changed) event()   {}
func (Named) event()     {}
func (Followed) event()  {}
func (Restarted) event() {}
func (Failed) event()    {}

// Editor is one editing block backed by a page of the shared browser.
type Editor struct {
	block
	opts     Options
	modified atomic.Bool

	// What a new page needs to look like the old one. The block's mutex
	// guards these.
	render Render
	target string
	name   string
	doc    string // the document as the page last sent it
	head   int    // the cursor's offset in doc

	rev     uint64 // the revision of the newest change
	docRev  uint64 // the revision that doc holds
	revBase uint64 // rev when the current page was loaded; the page counts from 0
	loading bool   // the page is being loaded; its changes are not the user's
}

// New opens an editor. The first editor of a process starts the browser,
// unless Warm did so before.
func New(opts Options) (*Editor, error) {
	e := &Editor{opts: opts, render: opts.Render, target: opts.Target, name: opts.Name, doc: opts.Markdown}
	at := place{opts.Col, opts.Row, opts.Cols, opts.Rows, opts.CellWidth, opts.CellHeight, opts.Format}
	if err := e.setup(e, at, opts.Theme, opts.BrowserPath); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *Editor) html() string { return pageHTML }

func (e *Editor) prepare(*page) error { return nil }

// start gives a new page the editor's settings and its document.
func (e *Editor) start(pg *page) error {
	e.mu.Lock()
	settings := map[string]any{"theme": maps.Clone(e.theme), "render": e.render}
	if e.target != "" {
		settings["target"] = e.target
	}
	if e.opts.SteadyCursor {
		settings["steady"] = true
	}
	if e.name != "" {
		settings["name"] = e.name
	}
	if e.opts.Follow {
		settings["follow"] = true
	}
	if e.opts.Links != nil {
		settings["links"] = true
	}
	if e.opts.Linked != nil {
		settings["linked"] = true
	}
	if e.opts.Assets != nil {
		settings["assets"] = true
	}
	if e.opts.StoreImage != nil {
		settings["stores"] = true
	}
	doc, head := e.doc, e.head
	e.loading, e.revBase = true, e.rev
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.loading = false
		e.mu.Unlock()
	}()

	if err := e.eval(pg, nil, "slate.configure", settings); err != nil {
		return err
	}
	if doc != "" {
		return e.eval(pg, nil, "slate.setMarkdown", doc, head, true)
	}
	return nil
}

// message handles one message from the editor page's script.
func (e *Editor) message(pg *page, kind string, payload []byte) {
	var msg struct {
		ID      int      `json:"id"`
		Query   string   `json:"query"`
		Name    string   `json:"name"`
		Rev     uint64   `json:"rev"`
		Origin  string   `json:"origin"`
		Head    int      `json:"head"`
		Doc     *string  `json:"doc"`
		Href    string   `json:"href"`
		Wiki    bool     `json:"wiki"`
		Embed   bool     `json:"embed"`
		Targets []string `json:"targets"`
		Width   int      `json:"width"`
	}
	if json.Unmarshal(payload, &msg) != nil {
		return
	}
	switch kind {
	case "change":
		e.touched.Store(true)
		e.mu.Lock()
		e.rev = e.revBase + msg.Rev
		e.head = msg.Head
		if msg.Doc != nil {
			e.doc, e.docRev = *msg.Doc, e.rev
		}
		rev, loading := e.rev, e.loading
		e.mu.Unlock()
		if !loading {
			e.modified.Store(true)
			e.emit(Changed{Rev: rev, Origin: msg.Origin})
		}
	case "mentions":
		go e.answerMentions(pg, msg.ID, msg.Query)
	case "links":
		go e.answerLinks(pg, msg.ID, msg.Query, msg.Embed)
	case "linked":
		go e.answerLinked(pg, msg.ID, msg.Targets)
	case "asset":
		go e.answerAsset(pg, msg.ID, msg.Name, msg.Width)
	case "name":
		if msg.Name != "" {
			e.emit(Named{Name: msg.Name})
		}
	case "follow":
		if msg.Href != "" {
			e.emit(Followed{Href: msg.Href, Wiki: msg.Wiki, Embed: msg.Embed})
		}
	}
}

func (e *Editor) answerMentions(pg *page, id int, query string) {
	users := []Mention{}
	if e.opts.Mentions != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if found, err := e.opts.Mentions(ctx, query); err == nil && found != nil {
			users = found
		}
	}
	e.touched.Store(true)
	e.eval(pg, nil, "slate.resolve", id, users)
}

func (e *Editor) answerLinks(pg *page, id int, query string, embed bool) {
	found := []Link{}
	if e.opts.Links != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if links, err := e.opts.Links(ctx, query, embed); err == nil && links != nil {
			found = links
		}
	}
	e.touched.Store(true)
	e.eval(pg, nil, "slate.resolve", id, found)
}

// answerAsset sends the page a picture, or null when the host has none.
func (e *Editor) answerAsset(pg *page, id int, name string, width int) {
	var picture any
	if e.opts.Assets != nil && name != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		mime, data, err := e.opts.Assets(ctx, name, width)
		if err == nil && len(data) > 0 && strings.HasPrefix(mime, "image/") {
			picture = map[string]string{"mime": mime, "data": base64.StdEncoding.EncodeToString(data)}
		}
	}
	e.touched.Store(true)
	e.eval(pg, nil, "slate.resolve", id, picture)
}

// answerLinked tells the page which of the targets name nothing.
func (e *Editor) answerLinked(pg *page, id int, targets []string) {
	missing := []string{}
	if e.opts.Linked != nil {
		for _, t := range targets {
			if !e.opts.Linked(t) {
				missing = append(missing, t)
			}
		}
	}
	e.touched.Store(true)
	e.eval(pg, nil, "slate.resolve", id, missing)
}

// Markdown returns the document. It asks the page, after every call made
// before it has been carried out.
func (e *Editor) Markdown(ctx context.Context) (string, error) {
	s, err := get[string](ctx, e, "slate.getMarkdown")
	if errors.Is(err, browser.ErrClosed) {
		// The browser has gone. The copy kept here is the document unless
		// it was too long to be sent with its last change.
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.docRev == e.rev {
			return e.doc, nil
		}
	}
	return s, err
}

// Text returns the document as the page last reported it, with its
// revision, and asks the page nothing. A key just sent may not show in it
// yet. A document longer than 256 KB is not reported with each change, and
// Text then returns an older revision than Changed events name.
func (e *Editor) Text() (markdown string, rev uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.doc, e.docRev
}

// Snapshot is the document at one moment.
type Snapshot struct {
	Markdown string `json:"markdown"`
	Rev      uint64 `json:"rev"`
	// Selected is the text the user has selected, empty when none is.
	Selected string `json:"selected,omitempty"`
	// Written holds, for each writer that has edited the document, the text
	// its latest edit put in, as it stands now with the user's changes inside
	// it. A writer whose text has been deleted or undone is left out.
	Written []Written `json:"written,omitempty"`
}

// Written is the text one writer's latest edit put in.
type Written struct {
	By   string `json:"by"`
	Text string `json:"text"`
}

// Snapshot returns the document with its revision and the user's selection,
// read from the page in one step.
func (e *Editor) Snapshot(ctx context.Context) (Snapshot, error) {
	return ask(ctx, e, func(pg *page) (Snapshot, error) {
		var s Snapshot
		if err := e.eval(pg, &s, "slate.read"); err != nil {
			return s, err
		}
		e.mu.Lock()
		s.Rev += e.revBase
		e.mu.Unlock()
		return s, nil
	})
}

// Target returns the name of the target the document is written for.
func (e *Editor) Target() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.target == "" {
		return "markdown"
	}
	return e.target
}

// SetMarkdown replaces the document and puts the cursor at its start.
func (e *Editor) SetMarkdown(markdown string) {
	e.post("SetMarkdown", func(pg *page) error { return e.eval(pg, nil, "slate.setMarkdown", markdown) })
}

// Edit is one replacement of exact text.
type Edit struct {
	// Old is the text to replace. It must occur exactly once in the
	// document. Empty adds New at the end.
	Old string `json:"old"`
	New string `json:"new"`
	// Own replaces the text the writer's latest edit put in, as it stands
	// now, instead of Old. The writer is the origin given to Edit.
	Own bool `json:"own,omitempty"`
	// IfRev, when not 0, refuses the edit unless the document is at that
	// revision, so that a change made since the writer read it is not lost.
	IfRev uint64 `json:"ifRev,omitempty"`
}

// Edit replaces one piece of the document, as another writer than the user
// would: the change is one undo step, the user's cursor keeps its place in
// the text around it, and the new text is highlighted for a few seconds.
// origin names the writer in the Changed event and in Snapshot.Written.
// Edit returns the document's new revision, or an error when Old is absent
// or occurs more than once, when Own is set and the writer has no text, or
// when the document is not at IfRev.
func (e *Editor) Edit(ctx context.Context, edit Edit, origin string) (uint64, error) {
	return ask(ctx, e, func(pg *page) (uint64, error) {
		e.mu.Lock()
		base := e.revBase
		e.mu.Unlock()
		// The page counts revisions from when it loaded.
		arg := map[string]any{"old": edit.Old, "new": edit.New, "own": edit.Own}
		if edit.IfRev != 0 {
			if edit.IfRev < base {
				return 0, fmt.Errorf("the document has changed since revision %d; read it again", edit.IfRev)
			}
			arg["ifRev"] = edit.IfRev - base
		}
		var rev uint64
		if err := e.eval(pg, &rev, "slate.edit", arg, origin); err != nil {
			return 0, err
		}
		return base + rev, nil
	})
}

// Payload is the document in the form its destination takes.
type Payload struct {
	Mime string `json:"mime"` // the media type of Body
	Body string `json:"body"`
}

// Export returns the document in the form of a target: the editor's own
// when target is empty, or the named one.
func (e *Editor) Export(ctx context.Context, target string) (Payload, error) {
	return get[Payload](ctx, e, "slate.export", target)
}

// Import replaces the document with one in the form of the editor's target,
// such as a Jira comment fetched for editing. It fails for a target that has
// no way back to Markdown.
//
// left names what the document held that Markdown has no form for and the
// editor does not show: for "jira", "media" for attached images and files.
// Exporting the edited document and sending it over the original removes
// those, so a host should warn the user first when left is not empty.
func (e *Editor) Import(ctx context.Context, body string) (left []string, err error) {
	return get[[]string](ctx, e, "slate.import", body)
}

// SetTarget changes where the document goes. The syntax the editor accepts
// and draws follows.
func (e *Editor) SetTarget(target string) {
	e.mu.Lock()
	e.target = target
	e.mu.Unlock()
	e.post("SetTarget", func(pg *page) error {
		return e.eval(pg, nil, "slate.configure", map[string]any{"target": target})
	})
}

// SetName changes the document's name, which the editor shows above the text
// as a title. An empty name takes the title away. A host calls it after
// Named, with the new name to accept it or the old one to refuse it.
func (e *Editor) SetName(name string) {
	e.mu.Lock()
	e.name = name
	e.mu.Unlock()
	e.post("SetName", func(pg *page) error {
		return e.eval(pg, nil, "slate.configure", map[string]any{"name": name})
	})
}

// Retarget rewrites the wiki links whose target is a key of targets to name
// the key's value, as a host does when a note is renamed. A target is the
// text before any "#" and "|". A link's alias and the place it names in the
// note stay. The change is one undo step, and origin names its writer in
// the Changed event. Retarget returns how many links it changed.
func (e *Editor) Retarget(ctx context.Context, targets map[string]string, origin string) (int, error) {
	return get[int](ctx, e, "slate.retarget", targets, origin)
}

// RefreshLinks asks Options.Linked about the document's links again, and
// Options.Assets for the pictures it did not have. A host calls it when a
// file is made, renamed or deleted, which changes the links that name
// something.
func (e *Editor) RefreshLinks() {
	e.post("RefreshLinks", func(pg *page) error {
		return e.eval(pg, nil, "slate.refreshLinks")
	})
}

// Reveal puts the cursor at the place a link names and scrolls it to the top
// of the block. anchor is a heading's text, or "^id" for the line that ends
// in that block name: what follows the "#" in Followed.Href. found is false
// when the document has no such place.
func (e *Editor) Reveal(ctx context.Context, anchor string) (found bool, err error) {
	return get[bool](ctx, e, "slate.reveal", anchor)
}

// Tree returns the document's syntax tree as JSON, for a host that writes
// its own export:
//
//	{"markdown": "...", "root": {"type": "Document", "from": 0, "to": 12, "children": [...]}}
//
// A node's type is its name in the Markdown grammar, such as "Paragraph" or
// "Emphasis". from and to are byte offsets into markdown.
func (e *Editor) Tree(ctx context.Context) (json.RawMessage, error) {
	return get[json.RawMessage](ctx, e, "slate.tree")
}

// Loss is a stretch of the document that the target cannot carry as
// written. The editor underlines it.
type Loss struct {
	From   int    `json:"from"` // offsets in UTF-16 units, as the page counts
	To     int    `json:"to"`
	Reason string `json:"reason"` // what the export makes of it
}

// Unsupported returns what the editor's target changes or drops on export.
func (e *Editor) Unsupported(ctx context.Context) ([]Loss, error) {
	return get[[]Loss](ctx, e, "slate.unsupported")
}

// ADF returns the document as Atlassian Document Format JSON, the body of a
// Jira Cloud comment. It is Export for the "jira" target.
func (e *Editor) ADF(ctx context.Context) (json.RawMessage, error) {
	p, err := e.Export(ctx, "jira")
	return json.RawMessage(p.Body), err
}

// Modified reports whether the document changed since New or MarkSaved.
func (e *Editor) Modified() bool { return e.modified.Load() }

// MarkSaved resets Modified.
func (e *Editor) MarkSaved() { e.modified.Store(false) }

// SetRender changes how constructs are drawn.
func (e *Editor) SetRender(r Render) {
	e.mu.Lock()
	e.render = r
	e.mu.Unlock()
	e.post("SetRender", func(pg *page) error {
		return e.eval(pg, nil, "slate.configure", map[string]any{"render": r})
	})
}

// EnvCellSize returns the cell size that the environment variable SLATE_CELL
// names, as "10x20": the pixels of one terminal cell, for a terminal or
// multiplexer that does not report them. ok is false when the variable is
// unset or is not two positive numbers.
func EnvCellSize() (w, h int, ok bool) {
	a, b, found := strings.Cut(os.Getenv("SLATE_CELL"), "x")
	if !found {
		return 0, 0, false
	}
	w, errW := strconv.Atoi(a)
	h, errH := strconv.Atoi(b)
	if errW != nil || errH != nil || w < 1 || h < 1 {
		return 0, 0, false
	}
	return w, h, true
}
