package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/bubble"
	"github.com/lawsmd/slate/internal/launch"
	"github.com/lawsmd/slate/internal/serve"
	"github.com/lawsmd/slate/internal/textfile"
	"github.com/lawsmd/slate/link"
)

// autosaveDelay is how long after the last change the file is written.
var autosaveDelay = time.Second

// checkEvery is how often the file on disk and the terminal's settings are
// read again.
var checkEvery = 2 * time.Second

// terminalTheme reads the colours and the font of the terminal's settings.
var terminalTheme = bubble.TerminalTheme

// stamp is what a file was on disk when it was last read or written.
type stamp struct {
	exists bool
	size   int64
	mod    int64 // the time of the last change, in nanoseconds
}

func stampOf(path string) stamp {
	info, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{true, info.Size(), info.ModTime().UnixNano()}
}

// document is what a session needs of the server that holds the text.
type document interface {
	Text() (markdown string, rev uint64)
	SetMarkdown(markdown string)
	SetName(name string)
	SetState(serve.State)
	SetTheme(slate.Theme)
	Connected() bool
}

// status is what the pane shows about a session.
type status struct {
	title     string
	connected bool
	dirty     bool
	conflict  bool
	savedAt   time.Time
	note      string // the last message
	alert     bool   // the message reports a problem
}

// session is one file open in a browser tab. It writes the file a moment
// after each change, and never over a change another program made to it.
type session struct {
	doc  document
	file textfile.File
	reg  *link.Registration // nil when other programs are not told of the document

	seen     stamp // the file as this session last read or wrote it
	dirty    bool  // the text has changes the file does not
	conflict bool  // the file changed on disk under unsaved text
	due      bool  // a save is waiting for its delay
	savedAt  time.Time
	note     string
	alert    bool

	settings slate.Theme // as the terminal's settings last gave it
	reported slate.Theme // the colours the terminal reported itself

	events  chan slate.Event
	colours chan slate.Theme
	stop    chan struct{}
	done    chan struct{}
	report  func(status)
}

func (b *session) say(text string, alert bool) { b.note, b.alert = text, alert }

// theme returns the terminal's theme: its settings, under the background and
// foreground it reported itself, if it reported any.
func (b *session) theme() slate.Theme {
	t := b.settings
	if b.reported.Background != "" {
		t.Background = b.reported.Background
	}
	if b.reported.Foreground != "" {
		t.Foreground = b.reported.Foreground
	}
	return t
}

// changed takes one event from the page.
func (b *session) changed(ev slate.Event) (arm bool) {
	switch ev := ev.(type) {
	case slate.Changed:
		// The host's own changes are the file's text, loaded.
		if ev.Origin == "host" {
			return false
		}
		b.dirty, b.due = true, true
		if !b.alert {
			b.say("", false)
		}
		return true
	case slate.Named:
		b.rename(ev.Name)
	}
	return false
}

// save writes the text to the file, unless the file has changed on disk
// since the session last read or wrote it.
func (b *session) save() {
	b.due = false
	if !b.dirty || b.conflict {
		return
	}
	if now := stampOf(b.file.Path); now.exists && now != b.seen {
		b.conflict = true
		return
	}
	text, _ := b.doc.Text()
	if err := b.file.Save(text); err != nil {
		b.say("not saved: "+err.Error(), true)
		return
	}
	b.seen = stampOf(b.file.Path)
	b.dirty, b.savedAt = false, time.Now()
	b.say("", false)
}

// load replaces the text with the file's.
func (b *session) load() {
	b.seen = stampOf(b.file.Path)
	file, text, err := textfile.Load(b.file.Path)
	if err != nil {
		b.say("not loaded: "+err.Error(), true)
		return
	}
	b.file = file
	if have, _ := b.doc.Text(); have != text {
		b.doc.SetMarkdown(text)
	}
	b.dirty, b.conflict, b.due = false, false, false
	b.say("loaded the file as it is on disk", false)
}

// check reads the terminal's settings and looks at the file again. A file
// another program changed is loaded when the text has no changes of its own.
// Otherwise the user chooses, in the tab, which of the two to keep.
func (b *session) check() {
	if t, ok := terminalTheme(); ok && !reflect.DeepEqual(t, b.settings) {
		b.settings = t
		b.doc.SetTheme(b.theme())
	}
	now := stampOf(b.file.Path)
	switch {
	case now == b.seen:
		// A save that failed is tried again.
		if b.dirty && !b.due && !b.conflict {
			b.save()
		}
	case !now.exists:
		// The file was removed. The next save writes it again.
		b.seen = now
	case b.dirty:
		b.conflict = true
	case !b.conflict:
		b.load()
	}
}

// signalled takes what the tab did besides changing the text.
func (b *session) signalled(sig serve.Signal) {
	switch sig {
	case serve.Save, serve.Detached:
		b.save()
	case serve.KeepText:
		if b.conflict {
			b.conflict, b.dirty = false, true
			b.seen = stampOf(b.file.Path)
			b.save()
		}
	case serve.LoadFile:
		if b.conflict {
			b.load()
		}
	}
}

// rename gives the file the name the user typed in the title, and tells the
// page which name holds now.
func (b *session) rename(name string) {
	old := textfile.Title(b.file.Path)
	if name == old {
		return
	}
	b.save() // under the old name, so that the file moves with its newest text
	to, err := textfile.Rename(b.file.Path, name)
	if err != nil {
		b.doc.SetName(old)
		b.say("not renamed: "+err.Error(), true)
		return
	}
	b.file.Path = to
	b.seen = stampOf(to)
	b.doc.SetName(name)
	if b.reg != nil {
		b.reg.Describe(info(to))
	}
	b.say("renamed to "+filepath.Base(to), false)
}

// info describes the file to programs that reach it through package link.
func info(path string) link.Info {
	abs, _ := filepath.Abs(path)
	return link.Info{Title: filepath.Base(path), Meta: map[string]string{"file": abs, "browser": "1"}}
}

// publish tells the tab and the pane how things stand.
func (b *session) publish() {
	title := filepath.Base(b.file.Path)
	b.doc.SetState(serve.State{Title: title, Saved: !b.dirty, Conflict: b.conflict})
	if b.report != nil {
		b.report(status{title, b.doc.Connected(), b.dirty, b.conflict, b.savedAt, b.note, b.alert})
	}
}

// run carries out what the page, the tab and the clock ask for, one at a
// time, until stop is closed. It then saves once more.
func (b *session) run(signals <-chan serve.Signal) {
	defer close(b.done)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	b.publish()
	for {
		select {
		case ev := <-b.events:
			if b.changed(ev) {
				timer.Reset(autosaveDelay)
			}
		case sig := <-signals:
			b.signalled(sig)
		case <-timer.C:
			b.save()
		case <-tick.C:
			b.check()
		case t := <-b.colours:
			if t.Background != "" {
				b.reported.Background = t.Background
			}
			if t.Foreground != "" {
				b.reported.Foreground = t.Foreground
			}
			b.doc.SetTheme(b.theme())
		case <-b.stop:
			// What the page sent before the stop still counts.
			for {
				select {
				case ev := <-b.events:
					b.changed(ev)
					continue
				default:
				}
				break
			}
			b.save()
			b.publish()
			return
		}
		b.publish()
	}
}

// browse serves one file to a browser tab until the user quits the pane's
// program. A file that does not exist starts empty, and the first save makes
// it.
func browse(path, target string) error {
	file, text, err := textfile.Load(path)
	if err != nil {
		return err
	}
	b := &session{
		file: file, seen: stampOf(path),
		events: make(chan slate.Event, 256), colours: make(chan slate.Theme, 8),
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	b.settings, _ = terminalTheme()
	srv, err := serve.Start(serve.Options{Markdown: text, Target: target, Name: textfile.Title(path), Theme: b.theme()})
	if err != nil {
		return err
	}
	defer srv.Close()
	b.doc = srv
	defer srv.Watch(func(ev slate.Event) {
		select {
		case b.events <- ev:
		case <-b.stop:
		}
	})()
	if link.Enabled() {
		if b.reg, err = link.Register(srv, info(path)); err == nil {
			defer b.reg.Close()
		}
	}

	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		p := tea.NewProgram(&pane{url: srv.URL(), colours: b.colours, st: status{title: filepath.Base(path)}})
		b.report = func(st status) { p.Send(statusMsg(st)) }
		go b.run(srv.Signals())
		_, err = p.Run()
	} else {
		// No terminal to draw in or to take keys from: say where the
		// document is, and serve it until the process is told to stop.
		fmt.Println(srv.URL())
		said := ""
		b.report = func(st status) {
			if st.alert && st.note != said {
				fmt.Fprintln(os.Stderr, "slate:", st.note)
			}
			said = st.note
		}
		go b.run(srv.Signals())
		told := make(chan os.Signal, 1)
		signal.Notify(told, os.Interrupt, syscall.SIGTERM)
		<-told
	}
	close(b.stop)
	<-b.done
	if err == nil && b.dirty {
		why := b.note
		if b.conflict {
			why = "the file changed on disk"
		}
		err = fmt.Errorf("%s: the last changes were not saved: %s", filepath.Base(b.file.Path), why)
	}
	return err
}

// statusMsg is the session's state, for the pane to show.
type statusMsg status

// pane is the program in the terminal while the document is in a browser.
type pane struct {
	url     string
	colours chan<- slate.Theme
	st      status
	w       int
	asked   bool   // q was pressed while the tab holds text that cannot be saved
	said    string // what opening the browser came to
}

func openBrowser(url string) tea.Cmd {
	return func() tea.Msg {
		if err := launch.Start(url); err != nil {
			return openedMsg("the browser did not open: " + err.Error())
		}
		return openedMsg("")
	}
}

// openedMsg is the error from opening the browser, or empty.
type openedMsg string

func (p *pane) Init() tea.Cmd {
	// The terminal's colours are the tab's. A terminal that does not say
	// what they are leaves those of its settings.
	return tea.Batch(tea.RequestBackgroundColor, tea.RequestForegroundColor, openBrowser(p.url))
}

func (p *pane) tell(t slate.Theme) {
	select {
	case p.colours <- t:
	default:
	}
}

func (p *pane) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.w = msg.Width
	case statusMsg:
		p.st = status(msg)
		if !p.st.conflict {
			p.asked = false
		}
		if p.st.connected {
			p.said = "" // the user opened the address some other way
		}
	case openedMsg:
		p.said = string(msg)
	case tea.BackgroundColorMsg:
		p.tell(slate.Theme{Background: msg.String()})
	case tea.ForegroundColorMsg:
		p.tell(slate.Theme{Foreground: msg.String()})
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+q", "ctrl+c":
			if p.st.conflict && !p.asked {
				p.asked = true
				return p, nil
			}
			return p, tea.Quit
		case "o":
			return p, openBrowser(p.url)
		}
		p.asked = false
	}
	return p, nil
}

// line is the pane's word on the file: a problem if there is one, or else
// whether the text is saved and whether a tab has it.
func (p *pane) line() string {
	st := p.st
	switch {
	case p.asked:
		return warn.Render("the tab's text is not saved: choose there, or press q again to quit without it")
	case st.conflict:
		return warn.Render("the file changed on disk: choose in the tab which text to keep")
	case st.alert:
		return warn.Render(st.note)
	case p.said != "":
		return warn.Render(p.said)
	}
	var parts []string
	switch {
	case st.dirty:
		parts = append(parts, "unsaved changes")
	case st.note != "":
		parts = append(parts, st.note)
	case !st.savedAt.IsZero():
		parts = append(parts, "saved "+st.savedAt.Format("15:04:05"))
	}
	if st.connected {
		parts = append(parts, "open in a tab")
	} else {
		parts = append(parts, "no tab has it open")
	}
	return strings.Join(parts, ", ")
}

func (p *pane) View() tea.View {
	w := p.w
	if w < 1 {
		w = 80
	}
	lines := []string{
		bold.Render(fit(p.st.title, w-2)) + dim.Render("  in the browser"),
		p.url,
		p.line(),
		dim.Render(fit("o open it in the browser   q quit", w-2)),
	}
	var v tea.View
	v.Content = " " + strings.Join(lines, "\n ") + "\n"
	return v
}
