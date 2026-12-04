// Package tui is the terminal app for an Obsidian vault: notes open in tabs,
// each in a slate editor, and a click on a link opens the note it names.
//
// The window has a row of tabs, the editor, a rule and a status line. One
// block shows the editor of the tab in front. Every tab keeps its own
// editor, so its undo history, cursor and scroll position stay with it.
package tui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/bubble"
	"github.com/lawsmd/slate/internal/textfile"
	"github.com/lawsmd/slate/link"
	"github.com/lawsmd/slate/obsidian"
)

// tab is one open note.
type tab struct {
	id     int
	file   textfile.File
	target string             // how the file is read: "obsidian" or "text"
	ed     *slate.Editor      // nil until the editor is open
	reg    *link.Registration // nil when the link is off
	done   chan struct{}      // closed when the tab closes
	anchor string             // the place in the note to go to once the editor is open
	from   *tab               // the tab that was in front when this one opened
	// at is file.Path for the editor's goroutines, which ask where the note
	// is to resolve its links while the program renames it.
	at atomic.Value
}

// moved records the path of the tab's file.
func (t *tab) moved(path string) {
	t.file.Path = path
	t.at.Store(path)
}

func (t *tab) title() string  { return textfile.Title(t.file.Path) }
func (t *tab) modified() bool { return t.ed != nil && t.ed.Modified() }

// info is what other programs see of the tab through package link.
func (a *app) info(t *tab) link.Info {
	return link.Info{
		Title: filepath.Base(t.file.Path),
		Meta:  map[string]string{"file": t.file.Path, "vault": a.vault.Root},
	}
}

type app struct {
	vault *obsidian.Vault
	block *bubble.Model

	tabs   []*tab
	active int  // the tab in front; -1 with no tab
	shown  *tab // the tab whose editor the block draws
	nextID int

	w, h     int
	bar      bar  // the tab bar as last drawn, for the mouse
	scroll   int  // how far the tab bar is scrolled
	reveal   bool // the next frame scrolls the bar to the tab in front
	dragging *tab // the tab the mouse holds
	hover    int  // the cell of the tab bar the mouse is over, or -1

	help   bool
	finder *finder // the note search, while it is open
	status string  // the last message, in place of the key hints
	alert  bool    // the message reports a problem
	asked  string  // the key pressed with unsaved changes, which asks before it acts
	// renamed is the last rename, from one path to another, whose links
	// wait for the user to ask for them.
	renamed *[2]string

	pictures obsidian.Pictures // the pictures the notes show, scaled for the block
	closing  sync.WaitGroup    // editors being closed
}

// noteTarget returns the target a vault's file is edited with. ok is false
// for a file the app does not edit.
func noteTarget(path string) (target string, ok bool) {
	target, ok = textfile.Target(path)
	if target == "markdown" {
		target = "obsidian"
	}
	return target, ok
}

// Run opens the app on a vault. file is the note to start with. Without
// one the app starts with the note search.
func Run(v *obsidian.Vault, file string) error {
	a, err := newApp(v, file, nil)
	if err != nil {
		return err
	}
	defer a.close()
	_, err = tea.NewProgram(a).Run()
	return err
}

// newApp opens the block and the first note. A nil painter lets the block
// choose one for the terminal.
func newApp(v *obsidian.Vault, file string, painter bubble.Painter) (*app, error) {
	a := &app{vault: v, active: -1, reveal: true, hover: -1}
	cfg := bubble.Config{Private: true, Painter: painter}
	cfg.Options = slate.Options{Target: "text"}
	var first *tab
	if file != "" {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		if first, err = a.newTab(abs, ""); err != nil {
			return nil, err
		}
		f, text, err := textfile.Load(abs)
		if err != nil {
			return nil, err
		}
		first.file = f
		cfg.Options = a.options(first, text)
	}
	block, err := bubble.Open(cfg)
	if err != nil {
		return nil, err
	}
	a.block = block
	if first == nil {
		// The editor the block opened with shows no note. It stays under the
		// search until a note takes its place.
		block.Editor().Focus(false)
		a.finder = newFinder(a.vault)
		return a, nil
	}
	a.tabs, a.active, a.shown = []*tab{first}, 0, first
	a.attach(first, block.Editor())
	return a, nil
}

// newTab makes the tab for a file, with no editor yet.
func (a *app) newTab(path, anchor string) (*tab, error) {
	target, ok := noteTarget(path)
	if !ok {
		return nil, fmt.Errorf("%s: unsupported file type; slate opens .md and .txt files", filepath.Base(path))
	}
	a.nextID++
	t := &tab{id: a.nextID, target: target, done: make(chan struct{}), anchor: anchor}
	t.moved(path)
	return t, nil
}

// options are the editor's options for a tab's note.
func (a *app) options(t *tab, text string) slate.Options {
	opts := slate.Options{Markdown: text, Target: t.target, Name: t.title(), Follow: true}
	if t.target != "obsidian" {
		return opts
	}
	opts.Links = func(_ context.Context, query string, embed bool) ([]slate.Link, error) {
		return a.links(query, embed), nil
	}
	opts.Linked = func(target string) bool {
		_, ok := a.vault.Resolve(t.at.Load().(string), target)
		return ok
	}
	opts.Assets = func(_ context.Context, name string, maxWidth int) (string, []byte, error) {
		path, ok := a.vault.Resolve(t.at.Load().(string), name)
		if !ok {
			return "", nil, errors.New("the vault has no file named " + name)
		}
		return a.pictures.Get(path, maxWidth)
	}
	return opts
}

// linkChoices is the most notes offered after "[[".
const linkChoices = 12

// links are the notes offered for the text typed after "[[". After "![["
// pictures and other files are offered too.
func (a *app) links(query string, embed bool) []slate.Link {
	var out []slate.Link
	for _, n := range a.vault.Search(query, linkChoices, embed) {
		out = append(out, slate.Link{Text: a.vault.LinkTo(n.Path), Name: n.Name, Detail: n.Folder})
	}
	return out
}

// relink has every open note look again for links that name nothing, after
// a note is made or renamed.
func (a *app) relink() {
	a.vault.Refresh()
	for _, t := range a.tabs {
		if t.ed != nil {
			t.ed.RefreshLinks()
		}
	}
}

// attach gives a tab its editor and lists it for other programs.
func (a *app) attach(t *tab, ed *slate.Editor) {
	t.ed = ed
	if link.Enabled() {
		t.reg, _ = link.Register(ed, a.info(t))
	}
}

// close closes every editor and the block, when the program has ended.
func (a *app) close() {
	for _, t := range a.tabs {
		a.retire(t)
	}
	a.tabs = nil
	a.closing.Wait()
	a.block.Close()
}

// retire closes a tab's editor. It runs beside the program: closing waits
// for the browser.
func (a *app) retire(t *tab) {
	select {
	case <-t.done:
	default:
		close(t.done)
	}
	if t.ed == nil {
		return
	}
	a.closing.Add(1)
	go func() {
		defer a.closing.Done()
		if t.reg != nil {
			t.reg.Close()
		}
		t.ed.Close()
	}()
}

// cur returns the tab in front, or nil.
func (a *app) cur() *tab {
	if a.active < 0 || a.active >= len(a.tabs) {
		return nil
	}
	return a.tabs[a.active]
}

// popup reports whether something is drawn over the block.
func (a *app) popup() bool { return a.help || a.finder != nil }

// say shows a message in the status line until the note next changes.
func (a *app) say(text string, alert bool) { a.status, a.alert = text, alert }

// quiet takes the last message away, as when the user goes to another note.
func (a *app) quiet() {
	if a.asked == "" {
		a.say("", false)
	}
}

type (
	// eventMsg is something a tab's editor reported.
	eventMsg struct {
		id int
		ev slate.Event
	}
	// openedMsg is the editor of a tab that was opening, or why there is none.
	openedMsg struct {
		id   int
		ed   *slate.Editor
		file textfile.File
		err  error
	}
	// revealedMsg says whether a note has the place a link named.
	revealedMsg struct {
		title, anchor string
		found         bool
	}
	// relinkedMsg is the outcome of updating the links to a renamed note.
	relinkedMsg struct {
		links, notes int
		skipped      []string // the notes left as they were, by name
		save         []int    // the tabs to save: they had no unsaved changes
		err          error
	}
	// launchedMsg is the outcome of opening a file or a web address in
	// another program.
	launchedMsg struct {
		what string
		err  error
	}
)

func (a *app) waitEvent(t *tab) tea.Cmd {
	ed, done, id := t.ed, t.done, t.id
	return func() tea.Msg {
		select {
		case ev := <-ed.Events():
			return eventMsg{id, ev}
		case <-done:
			return nil
		}
	}
}

func (a *app) Init() tea.Cmd {
	cmds := []tea.Cmd{a.block.Init()}
	if t := a.cur(); t != nil {
		cmds = append(cmds, a.waitEvent(t))
	} else {
		cmds = append(cmds, a.block.Cover(true))
	}
	return tea.Batch(cmds...)
}

// samePath reports whether two absolute paths name one file.
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// open shows the note at path in a tab: its own if it has one, and a new
// one beside the tab in front otherwise. anchor is a place in the note to
// go to.
func (a *app) open(path, anchor string) tea.Cmd {
	a.quiet()
	for i, t := range a.tabs {
		if !samePath(t.file.Path, path) {
			continue
		}
		a.active = i
		cmd := a.front()
		if t.ed == nil {
			t.anchor = anchor
			return cmd
		}
		return tea.Batch(cmd, a.revealIn(t, anchor))
	}
	t, err := a.newTab(path, anchor)
	if err != nil {
		a.say(err.Error(), true)
		return nil
	}
	t.from = a.cur()
	a.active++
	a.tabs = append(a.tabs[:a.active], append([]*tab{t}, a.tabs[a.active:]...)...)
	a.reveal = true
	// The block's size and colours are read here. The editor opens beside
	// the program, which takes a third of a second.
	opts := a.block.EditorOptions(a.options(t, ""))
	id := t.id
	return func() tea.Msg {
		f, text, err := textfile.Load(path)
		if err != nil {
			return openedMsg{id: id, err: err}
		}
		opts.Markdown = text
		ed, err := slate.New(opts)
		return openedMsg{id: id, ed: ed, file: f, err: err}
	}
}

// opened takes the editor of a tab that was opening.
func (a *app) opened(msg openedMsg) tea.Cmd {
	var t *tab
	at := -1
	for i, o := range a.tabs {
		if o.id == msg.id {
			t, at = o, i
		}
	}
	if t == nil {
		// The tab was closed while its editor opened.
		if msg.ed != nil {
			a.retire(&tab{ed: msg.ed, done: make(chan struct{})})
		}
		return nil
	}
	if msg.err != nil {
		a.say("not opened: "+msg.err.Error(), true)
		return a.remove(at, t.from)
	}
	t.file = msg.file
	a.attach(t, msg.ed)
	cmds := []tea.Cmd{a.waitEvent(t)}
	if t == a.cur() {
		cmds = append(cmds, a.front())
	} else {
		t.ed.Focus(false)
	}
	if _, err := os.Stat(t.file.Path); errors.Is(err, os.ErrNotExist) {
		a.say(filepath.Base(t.file.Path)+" is new: ctrl+s makes the file", false)
	}
	cmds = append(cmds, a.revealIn(t, t.anchor))
	t.anchor = ""
	return tea.Batch(cmds...)
}

// revealIn goes to a place in a tab's note.
func (a *app) revealIn(t *tab, anchor string) tea.Cmd {
	if anchor == "" || t.ed == nil {
		return nil
	}
	ed, title := t.ed, t.title()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		found, err := ed.Reveal(ctx, anchor)
		return revealedMsg{title: title, anchor: anchor, found: found || err != nil}
	}
}

// front makes the block show the tab in front and gives it the keyboard.
func (a *app) front() tea.Cmd {
	a.reveal = true
	t := a.cur()
	if t == nil || t.ed == nil {
		return nil // the block keeps the tab before until this one's editor is open
	}
	if a.shown != nil && a.shown != t && a.shown.ed != nil {
		a.shown.ed.Focus(false)
	}
	a.shown = t
	t.ed.Focus(!a.popup())
	return tea.Batch(a.block.Show(t.ed), a.block.Cover(a.popup()))
}

// cover follows a popup that opened or closed.
func (a *app) cover() tea.Cmd {
	if t := a.cur(); t != nil && t.ed != nil && t == a.shown {
		t.ed.Focus(!a.popup())
	}
	return a.block.Cover(a.popup() || a.shown == nil)
}

// remove takes the tab at i away and closes its editor. next is the tab to
// bring to the front if the one in front goes, where it is still open.
func (a *app) remove(i int, next *tab) tea.Cmd {
	t := a.tabs[i]
	wasFront := i == a.active
	a.tabs = append(a.tabs[:i:i], a.tabs[i+1:]...)
	if a.dragging == t {
		a.dragging = nil
	}
	if len(a.tabs) == 0 {
		a.active = -1
		a.retire(t)
		return tea.Quit
	}
	if i < a.active || a.active >= len(a.tabs) {
		a.active--
	}
	if wasFront {
		for j, o := range a.tabs {
			if o == next {
				a.active = j
			}
		}
	}
	cmd := a.front()
	if a.shown == t {
		a.shown = nil // the tab now in front is still opening
	}
	a.retire(t)
	return cmd
}

// closeTab closes the tab at i, and asks first when its note has unsaved
// changes.
func (a *app) closeTab(i int) tea.Cmd {
	if i < 0 || i >= len(a.tabs) {
		return nil
	}
	if t := a.tabs[i]; t.modified() && a.asked != "close" {
		a.active = i
		a.asked = "close"
		a.say(t.title()+" has unsaved changes: ctrl+s saves, ctrl+f4 again closes without saving", true)
		return a.front()
	}
	a.asked = ""
	a.say("", false)
	return a.remove(i, nil)
}

// write puts the tab's note in its file.
func (a *app) write(t *tab) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text, err := t.ed.Markdown(ctx)
	if err == nil {
		err = t.file.Save(text)
	}
	if err == nil {
		t.ed.MarkSaved()
	}
	return err
}

// save writes the tab's note to its file and says so.
func (a *app) save(t *tab) {
	if t == nil || t.ed == nil {
		return
	}
	_, statErr := os.Stat(t.file.Path)
	if err := a.write(t); err != nil {
		a.say("not saved: "+err.Error(), true)
		return
	}
	if statErr != nil {
		a.relink() // a new note: links to it resolve from now on
	}
	a.say("saved "+filepath.Base(t.file.Path), false)
}

// rename gives the tab's file the name the user typed in the title, and
// tells the editor which name holds now. The links to the note follow, at
// once in a vault set to update them and otherwise when the user asks.
func (a *app) rename(t *tab, name string) tea.Cmd {
	old := t.title()
	if name == old {
		return nil
	}
	from := t.file.Path
	to, err := textfile.Rename(from, name)
	if err != nil {
		t.ed.SetName(old)
		a.say("not renamed: "+err.Error(), true)
		return nil
	}
	t.moved(to)
	t.ed.SetName(name)
	if t.reg != nil {
		t.reg.Describe(a.info(t))
	}
	a.relink()
	if !a.vault.Settings.AlwaysUpdateLinks {
		a.renamed = &[2]string{from, to}
		a.say("renamed to "+filepath.Base(to)+": alt+u updates the links to it", false)
		return nil
	}
	a.say("renamed to "+filepath.Base(to), false)
	return a.updateLinks(from, to)
}

// renamer is the writer named for the changes a rename makes to links.
const renamer = "rename"

// updateLinks rewrites the links to the note that was renamed from one path
// to the other. A note open in a tab changes in its editor, which keeps its
// undo history and unsaved text. Every other note changes on disk.
func (a *app) updateLinks(from, to string) tea.Cmd {
	type note struct {
		id    int
		path  string
		ed    *slate.Editor
		clean bool // without unsaved changes, so it is saved again after
	}
	var open []note
	for _, t := range a.tabs {
		if t.ed != nil && t.target == "obsidian" {
			open = append(open, note{t.id, t.file.Path, t.ed, !t.modified()})
		}
	}
	v := a.vault
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		texts := map[string]string{}
		for _, o := range open {
			text, err := o.ed.Markdown(ctx)
			if err != nil {
				return relinkedMsg{err: err}
			}
			texts[o.path] = text
		}
		links, err := v.Rename(from, to, texts)
		if err != nil {
			return relinkedMsg{err: err}
		}
		var msg relinkedMsg
	notes:
		for _, r := range links {
			for _, o := range open {
				if !samePath(o.path, r.Path) {
					continue
				}
				n, err := o.ed.Retarget(ctx, r.Targets, renamer)
				if err != nil {
					msg.skipped = append(msg.skipped, filepath.Base(r.Path))
					continue notes
				}
				msg.links, msg.notes = msg.links+n, msg.notes+1
				if o.clean {
					msg.save = append(msg.save, o.id)
				}
				continue notes
			}
			if err := v.Rewrite(r); err != nil {
				msg.skipped = append(msg.skipped, filepath.Base(r.Path))
				continue
			}
			msg.links, msg.notes = msg.links+r.Links, msg.notes+1
		}
		return msg
	}
}

// relinked reports the links a rename changed, and saves the open notes
// that changed and had no unsaved text before.
func (a *app) relinked(msg relinkedMsg) {
	if msg.err != nil {
		a.say("links not updated: "+msg.err.Error(), true)
		return
	}
	for _, id := range msg.save {
		for _, t := range a.tabs {
			if t.id == id && t.ed != nil {
				if err := a.write(t); err != nil {
					msg.skipped = append(msg.skipped, filepath.Base(t.file.Path)+" (not saved)")
				}
			}
		}
	}
	count := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	done := "updated " + count(msg.links, "link") + " in " + count(msg.notes, "note")
	switch {
	case len(msg.skipped) > 0:
		a.say(done+"; left alone: "+strings.Join(msg.skipped, ", "), true)
	case msg.links > 0:
		a.say(done, false)
	}
}

// scheme matches the start of a web address or another address with a
// scheme. A drive letter is not one.
var scheme = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]+):`)

// fileExt matches the extension of a file that is not a note, such as
// ".png". The end of a note's name such as "5. Eastpark" or "v1.2" is not one.
var fileExt = regexp.MustCompile(`^\.[A-Za-z0-9]{0,4}[A-Za-z][A-Za-z0-9]{0,4}$`)

// namesFile reports whether a link's target names a file that is not a note.
func namesFile(target string) bool {
	_, note := noteTarget(target)
	return !note && fileExt.MatchString(filepath.Ext(target))
}

// follow opens what a link in tab t names.
func (a *app) follow(t *tab, f slate.Followed) tea.Cmd {
	href := f.Href
	if !f.Wiki {
		if m := scheme.FindStringSubmatch(href); m != nil {
			switch strings.ToLower(m[1]) {
			case "http", "https", "mailto", "obsidian":
				return launchCmd(href, href)
			}
			a.say("slate does not open "+m[1]+": links", true)
			return nil
		}
		// A Markdown link to a file: a path, with spaces written %20.
		if plain, err := url.PathUnescape(href); err == nil {
			href = plain
		}
	}
	target, anchor := obsidian.SplitLink(href)
	path, ok := a.vault.Resolve(t.file.Path, target)
	if !ok {
		if f.Embed || namesFile(target) {
			a.say("the vault has no file named "+target, true)
			return nil
		}
		// As in Obsidian, a link to no note starts that note.
		return a.open(a.vault.NewNotePath(t.file.Path, target), "")
	}
	if _, note := noteTarget(path); note {
		return a.open(path, anchor)
	}
	return launchCmd(path, filepath.Base(path))
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
		a.reveal = true
		// The block fills the window between the rule under the tabs and
		// the rule over the status line.
		return a, tea.Batch(a.block.SetRect(0, barRows, a.w, a.h-barRows-2), a.block.Update(msg))

	case tea.BlurMsg:
		a.hover = -1 // the mouse is in another window for all slate hears

	case eventMsg:
		var t *tab
		for _, o := range a.tabs {
			if o.id == msg.id {
				t = o
			}
		}
		if t == nil {
			return a, nil
		}
		var cmd tea.Cmd
		switch ev := msg.ev.(type) {
		case slate.Changed:
			// What a rename writes is no reason to take its report away.
			if a.asked == "" && ev.Origin != renamer {
				a.say("", false)
			}
		case slate.Named:
			cmd = a.rename(t, ev.Name)
		case slate.Followed:
			cmd = a.follow(t, ev)
		case slate.Restarted:
			a.say("the editor's browser stopped and was started again", true)
		case slate.Failed:
			a.say(ev.Op+" failed: "+ev.Err.Error(), true)
		}
		return a, tea.Batch(cmd, a.waitEvent(t))

	case openedMsg:
		return a, a.opened(msg)

	case relinkedMsg:
		a.relinked(msg)
		return a, nil

	case revealedMsg:
		if !msg.found {
			a.say(msg.title+" has no place named "+msg.anchor, true)
		}
		return a, nil

	case launchedMsg:
		if msg.err != nil {
			a.say("could not open "+msg.what+": "+msg.err.Error(), true)
		} else {
			a.say("opened "+msg.what, false)
		}
		return a, nil

	case tea.KeyPressMsg:
		return a.key(msg)

	case tea.PasteMsg:
		if a.finder != nil {
			a.finder.typed(msg.Content)
			return a, nil
		}

	case tea.MouseClickMsg:
		if a.popup() {
			return a, nil
		}
		if msg.Y == 0 {
			return a, a.clickBar(msg)
		}

	case tea.MouseMotionMsg:
		a.hover = -1
		if msg.Y == 0 {
			a.hover = msg.X
		}
		if a.dragging != nil {
			a.drag(msg.X)
			return a, nil
		}

	case tea.MouseReleaseMsg:
		if a.dragging != nil {
			a.dragging = nil
			return a, nil
		}

	case tea.MouseWheelMsg:
		if msg.Y == 0 && !a.popup() {
			step := 6
			if msg.Button == tea.MouseWheelUp || msg.Button == tea.MouseWheelLeft {
				step = -step
			}
			a.scroll, a.reveal = max(a.scroll+step, 0), false
			return a, nil
		}
	}

	// Keys, the mouse and pastes are for the editor of the tab in front, and
	// for no editor while that one is opening or a popup is up. Everything
	// else is the block's own.
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg, tea.MouseWheelMsg:
		if t := a.cur(); a.popup() || t == nil || t != a.shown {
			return a, nil
		}
	}
	return a, a.block.Update(msg)
}

// key handles a key press: the app's own keys first, then the editor's.
func (a *app) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// SLATE_KEYLOG names a file that gets each key press as the terminal
	// reported it, for working out why a key does nothing.
	if path := os.Getenv("SLATE_KEYLOG"); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintf(f, "%s: %+v\n", msg.String(), tea.Key(msg))
			f.Close()
		}
	}
	key := msg.String()
	if a.asked != "" && key != map[string]string{"quit": "ctrl+q", "close": "ctrl+f4"}[a.asked] {
		// Any other key takes the question back.
		a.asked = ""
		a.say("", false)
	}
	if a.finder != nil && key != "ctrl+q" {
		return a, a.findKey(msg)
	}
	switch key {
	case "ctrl+q":
		if n := a.unsaved(); n > 0 && a.asked != "quit" {
			a.asked = "quit"
			what := "1 note has"
			if n > 1 {
				what = fmt.Sprintf("%d notes have", n)
			}
			a.say(what+" unsaved changes: ctrl+q again quits without saving", true)
			return a, nil
		}
		return a, tea.Quit
	case "f1":
		a.help = !a.help
		return a, a.cover()
	}
	if a.help {
		if key == "esc" {
			a.help = false
			return a, a.cover()
		}
		return a, nil
	}
	switch key {
	case "ctrl+s":
		a.save(a.cur())
		return a, nil
	case "ctrl+f4":
		// Not ctrl+w: a terminal can send Ctrl+Backspace as Ctrl+W, and the
		// editor takes it to delete a word.
		return a, a.closeTab(a.active)
	case "ctrl+o":
		a.finder = newFinder(a.vault)
		return a, a.cover()
	case "alt+u":
		if r := a.renamed; r != nil {
			a.renamed = nil
			return a, a.updateLinks(r[0], r[1])
		}
	case "ctrl+pgdown", "ctrl+pgup":
		if n := len(a.tabs); n > 1 {
			step := 1
			if key == "ctrl+pgup" {
				step = n - 1
			}
			a.active = (a.active + step) % n
			a.quiet()
			return a, a.front()
		}
		return a, nil
	}
	if msg.Mod == tea.ModAlt && msg.Code >= '1' && msg.Code <= '9' {
		if i := int(msg.Code - '1'); i < len(a.tabs) {
			a.active = i
			a.quiet()
			return a, a.front()
		}
		return a, nil
	}
	if t := a.cur(); t == nil || t != a.shown {
		return a, nil
	}
	return a, a.block.Update(msg)
}

// unsaved counts the notes with unsaved changes.
func (a *app) unsaved() int {
	n := 0
	for _, t := range a.tabs {
		if t.modified() {
			n++
		}
	}
	return n
}

// clickBar handles a click on the row of tabs.
func (a *app) clickBar(msg tea.MouseClickMsg) tea.Cmd {
	i, onClose := a.bar.at(msg.X)
	if i < 0 || i >= len(a.tabs) {
		return nil
	}
	switch msg.Button {
	case tea.MouseMiddle:
		return a.closeTab(i)
	case tea.MouseLeft:
		if onClose {
			return a.closeTab(i)
		}
		a.active = i
		a.dragging = a.tabs[i]
		a.quiet()
		return a.front()
	}
	return nil
}

// drag moves the tab the mouse holds to where the mouse is.
func (a *app) drag(x int) {
	from := -1
	for i, t := range a.tabs {
		if t == a.dragging {
			from = i
		}
	}
	to := a.bar.dropAt(from, x)
	if from < 0 || to == from {
		return
	}
	front := a.cur()
	a.tabs = move(a.tabs, from, to)
	for i, t := range a.tabs {
		if t == front {
			a.active = i
		}
	}
	a.bar = a.layout()
}

// launch opens a file or a web address in the program the system has for
// it. A test puts its own in its place.
var launch = func(target string) error {
	return start(target)
}

func launchCmd(target, what string) tea.Cmd {
	return func() tea.Msg { return launchedMsg{what: what, err: launch(target)} }
}
