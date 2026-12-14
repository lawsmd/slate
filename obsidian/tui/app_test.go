package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/browser/browsertest"
	"github.com/lawsmd/slate/bubble"
	"github.com/lawsmd/slate/obsidian"
)

// screen is a painter that draws nowhere.
type screen struct{ draws int }

func (s *screen) Place(_, _ int, r bubble.Rect) (bubble.Rect, bool) { return r, true }
func (s *screen) Changes() <-chan struct{}                          { return nil }
func (s *screen) Draw(bubble.Rect, []byte, bubble.Kind) tea.Cmd     { s.draws++; return nil }
func (s *screen) Leave()                                            {}
func (s *screen) Erase(bubble.Rect)                                 {}
func (s *screen) Wiped() <-chan struct{}                            { return nil }
func (s *screen) CellSize() (int, int, bool)                        { return 0, 0, false }
func (s *screen) Detached() bool                                    { return false }

// harness runs an app without a terminal: it carries out the app's commands
// and gives their messages back to Update, as Bubble Tea does.
type harness struct {
	t    *testing.T
	a    *app
	msgs chan tea.Msg
	quit bool
}

func (h *harness) do(cmd tea.Cmd) {
	if cmd != nil {
		go func() { h.msgs <- cmd() }()
	}
}

// send gives the app a message.
func (h *harness) send(msg tea.Msg) {
	_, cmd := h.a.Update(msg)
	h.do(cmd)
}

// until handles messages until ok holds.
func (h *harness) until(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.After(30 * time.Second)
	for !ok() {
		select {
		case msg := <-h.msgs:
			switch msg := msg.(type) {
			case nil:
			case tea.BatchMsg:
				for _, c := range msg {
					h.do(c)
				}
			case tea.QuitMsg:
				h.quit = true
			default:
				h.send(msg)
			}
		case <-deadline:
			h.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// settle handles the messages of the next moment.
func (h *harness) settle() {
	end := time.Now().Add(300 * time.Millisecond)
	h.until("a moment to pass", func() bool { return time.Now().After(end) })
}

func (h *harness) key(code rune, mod tea.KeyMod) {
	msg := tea.KeyPressMsg{Code: code, Mod: mod}
	if mod == 0 && code >= ' ' && code < 0x7f {
		msg.Text = string(code)
	}
	h.send(msg)
}

func (h *harness) keys(text string) {
	for _, r := range text {
		h.key(r, 0)
	}
}

// text returns a tab's note as its editor holds it.
func (h *harness) text(t *tab) string {
	h.t.Helper()
	md, err := t.ed.Markdown(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return md
}

// screen returns the window as text.
func (h *harness) screen() []string {
	return strings.Split(ansi.Strip(h.a.View().Content), "\n")
}

// testVault makes a vault with the given notes, each a path and its text.
func testVault(t *testing.T, notes map[string]string) *obsidian.Vault {
	t.Helper()
	root := t.TempDir()
	notes[".obsidian/app.json"] = `{"alwaysUpdateLinks": true}`
	for rel, text := range notes {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	v, err := obsidian.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func startApp(t *testing.T, v *obsidian.Vault, file string) *harness {
	t.Helper()
	browsertest.Need(t)
	t.Setenv("SLATE_CELL", "")
	t.Setenv("SLATE_KEYLOG", "")
	if file != "" {
		file = filepath.Join(v.Root, filepath.FromSlash(file))
	}
	a, err := newApp(v, file, &screen{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	h := &harness{t: t, a: a, msgs: make(chan tea.Msg, 1024)}
	h.do(a.Init())
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	return h
}

func TestTabsAndLinks(t *testing.T) {
	v := testVault(t, map[string]string{
		"Home.md":      "Go to [[Other]] or [[Other#Deep|deep]], [[Missing note]], ![[pic.png]].\n",
		"sub/Other.md": "# Other\n\n" + strings.Repeat("filler\n\n", 40) + "## Deep\n\ntext\n",
		"pic.png":      "not really a picture",
		"Far.md":       "\xEF\xBB\xBFfar from [[Other]]\r\n",
	})
	// Each command runs on a goroutine of its own, so two can open at once.
	var opening sync.Mutex
	var launched []string
	saved := launch
	launch = func(target string) error {
		opening.Lock()
		defer opening.Unlock()
		launched = append(launched, target)
		return nil
	}
	opened := func() []string {
		opening.Lock()
		defer opening.Unlock()
		return append([]string(nil), launched...)
	}
	t.Cleanup(func() { launch = saved })

	h := startApp(t, v, "Home.md")
	a := h.a
	home := a.tabs[0]
	other := filepath.Join(v.Root, "sub", "Other.md")
	// open reports whether the tab in front shows the note at path.
	front := func(path string, tabs int) func() bool {
		return func() bool {
			t := a.cur()
			return len(a.tabs) == tabs && t != nil && t.ed != nil && t == a.shown && t.file.Path == path
		}
	}

	// alt+enter with the cursor in a link opens the note in a tab beside this one.
	for range len("Go to [[Ot") {
		h.key(tea.KeyRight, 0)
	}
	h.key(tea.KeyEnter, tea.ModAlt)
	h.until("the linked note to open", front(other, 2))
	if got := h.screen()[0]; !strings.HasPrefix(got, " Home × │ Other × ") {
		t.Fatalf("the tab bar reads %q", got)
	}
	if got := h.screen()[23]; !strings.Contains(got, "sub/Other.md") {
		t.Errorf("the status line reads %q", got)
	}

	// Keys go to the tab in front, and each note keeps its own text.
	h.keys("x")
	h.settle()
	if a, b := h.text(home), h.text(a.tabs[1]); !strings.HasPrefix(a, "Go to") || !strings.HasPrefix(b, "x# Other") {
		t.Fatalf("after a key in the second tab: %q and %q", a[:8], b[:8])
	}
	if got := h.screen()[0]; !strings.HasPrefix(got, " Home × │ Other ● ") {
		t.Errorf("the bar of a changed note reads %q", got)
	}

	// The link again, from the first tab, goes to the tab that is open.
	h.key(tea.KeyPgUp, tea.ModCtrl)
	if a.active != 0 || a.shown != home {
		t.Fatalf("ctrl+pgup left tab %d in front", a.active)
	}
	h.key(tea.KeyEnter, tea.ModAlt)
	h.until("the open note to come to the front", front(other, 2))

	// A link to a heading goes to it.
	h.do(a.follow(home, slate.Followed{Href: "Other#Deep", Wiki: true}))
	h.settle()
	h.keys("y")
	h.settle()
	if got := h.text(a.cur()); !strings.Contains(got, "y## Deep") {
		t.Errorf("after a link to a heading the cursor was not there: %q", got[len(got)-20:])
	}

	// Closing a changed note asks first.
	h.key(tea.KeyF4, tea.ModCtrl)
	if len(a.tabs) != 2 || !strings.Contains(a.status, "unsaved changes") {
		t.Fatalf("ctrl+f4 on a changed note: %d tabs, %q", len(a.tabs), a.status)
	}
	h.key(tea.KeyF4, tea.ModCtrl)
	h.until("the first tab to come back", front(home.file.Path, 1))

	// A link to no note starts it, and the first save makes the file.
	missing := filepath.Join(v.Root, "Missing note.md")
	h.do(a.follow(home, slate.Followed{Href: "Missing note", Wiki: true}))
	h.until("the new note to open", front(missing, 2))
	// Ctrl+W, which a terminal can send for Ctrl+Backspace, deletes a word
	// and leaves the tab open.
	h.keys("hello there")
	h.settle()
	h.key('w', tea.ModCtrl)
	h.key('w', tea.ModCtrl)
	h.settle()
	if len(a.tabs) != 2 || h.text(a.cur()) != "" {
		t.Fatalf("ctrl+w twice: %d tabs, %q", len(a.tabs), h.text(a.cur()))
	}
	h.keys("hello")
	h.settle()
	h.key('s', tea.ModCtrl)
	if got, err := os.ReadFile(missing); err != nil || string(got) != "hello" {
		t.Fatalf("the new note's file holds %q, %v", got, err)
	}
	if _, ok := v.Resolve(home.file.Path, "Missing note"); !ok {
		t.Error("the new note does not resolve after its save")
	}

	// A picture and a web address open elsewhere, and other schemes do not.
	h.do(a.follow(home, slate.Followed{Href: "pic.png", Wiki: true, Embed: true}))
	h.do(a.follow(home, slate.Followed{Href: "https://example.com/a%20b"}))
	h.until("the two to be opened", func() bool { return len(opened()) == 2 })
	if all := strings.Join(opened(), "|"); !strings.Contains(all, filepath.Join(v.Root, "pic.png")) ||
		!strings.Contains(all, "https://example.com/a%20b") {
		t.Errorf("opened elsewhere: %q", all)
	}
	for href, wiki := range map[string]bool{"file:///c:/windows/x.exe": false, "gone.png": true} {
		if cmd := a.follow(home, slate.Followed{Href: href, Wiki: wiki, Embed: wiki}); cmd != nil || !a.alert {
			t.Errorf("following %q: command %v, status %q", href, cmd != nil, a.status)
		}
	}
	// A Markdown link names a file by its path.
	h.do(a.follow(home, slate.Followed{Href: "sub/Other.md#Deep"}))
	h.until("the note of a Markdown link to open", front(other, 3))

	// The notes offered after "[[" are written as the shortest link to them.
	if got := a.links("oth", false); len(got) != 1 || got[0].Text != "Other" || got[0].Detail != "sub" {
		t.Errorf("the notes offered for oth: %+v", got)
	}
	if got := a.links("pic", true); len(got) != 1 || got[0].Text != "pic.png" {
		t.Errorf("the files offered for an embed of pic: %+v", got)
	}
	if got := a.links("pic", false); len(got) != 0 {
		t.Errorf("a picture was offered for a link: %+v", got)
	}

	// The title renames the file.
	h.send(eventMsg{id: a.cur().id, ev: slate.Named{Name: "Another"}})
	renamed := filepath.Join(v.Root, "sub", "Another.md")
	if _, err := os.Stat(renamed); err != nil || a.cur().file.Path != renamed {
		t.Fatalf("after a rename the tab's file is %q, %v", a.cur().file.Path, err)
	}
	// The links to it follow: in the open note through its editor, which is
	// saved again, and in the other note on disk.
	h.until("the links to follow the rename", func() bool { return strings.HasPrefix(a.status, "updated") })
	if a.status != "updated 3 links in 2 notes" || a.alert {
		t.Errorf("after the rename: %q", a.status)
	}
	h.settle()
	wantHome := "Go to [[Another]] or [[Another#Deep|deep]], [[Missing note]], ![[pic.png]].\n"
	if got := h.text(home); got != wantHome || home.modified() {
		t.Errorf("the open note holds %q, modified %v", got, home.modified())
	}
	if got, _ := os.ReadFile(home.file.Path); string(got) != wantHome {
		t.Errorf("the open note's file holds %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(v.Root, "Far.md")); string(got) != "\xEF\xBB\xBFfar from [[Another]]\r\n" {
		t.Errorf("the other note's file holds %q", got)
	}
	if !strings.HasPrefix(a.status, "updated") {
		t.Errorf("the report was taken away: %q", a.status)
	}

	// The search opens a note by name, in its own tab.
	h.key('o', tea.ModCtrl)
	h.keys("hom")
	if a.finder == nil || len(a.finder.results) == 0 || a.finder.results[0].Name != "Home" {
		t.Fatalf("the search for hom found %+v", a.finder)
	}
	if got := strings.Join(h.screen(), "\n"); !strings.Contains(got, "open a note") || !strings.Contains(got, "> hom") {
		t.Errorf("the search is not on screen:\n%s", got)
	}
	h.key(tea.KeyEnter, 0)
	h.until("the found note to come to the front", front(home.file.Path, 3))
	if a.finder != nil {
		t.Error("the search stayed open")
	}

	// Quitting with a changed note asks first.
	h.keys("z")
	h.settle()
	h.key('q', tea.ModCtrl)
	h.settle()
	if h.quit || !strings.Contains(a.status, "1 note has unsaved changes") {
		t.Fatalf("ctrl+q with a changed note: quit %v, %q", h.quit, a.status)
	}
	h.key('q', tea.ModCtrl)
	h.until("the app to quit", func() bool { return h.quit })
}

func TestStartOnTheVault(t *testing.T) {
	v := testVault(t, map[string]string{"Home.md": "home\n", "Other.md": "other\n"})
	h := startApp(t, v, "")
	a := h.a
	if a.finder == nil || len(a.tabs) != 0 {
		t.Fatalf("started with %d tabs and search %v", len(a.tabs), a.finder != nil)
	}
	h.keys("oth")
	h.key(tea.KeyEnter, 0)
	h.until("the note to open", func() bool {
		t := a.cur()
		return t != nil && t.ed != nil && t == a.shown
	})
	h.keys("more ")
	h.settle()
	if got := h.text(a.cur()); got != "more other\n" {
		t.Errorf("the note holds %q", got)
	}
	// With no note open, leaving the search quits.
	v2 := testVault(t, map[string]string{"Home.md": "home\n"})
	h2 := startApp(t, v2, "")
	h2.key(tea.KeyEscape, 0)
	h2.until("the app to quit", func() bool { return h2.quit })
}

func TestDragMovesATab(t *testing.T) {
	a := &app{w: 80, h: 24, active: 0}
	for _, name := range []string{"One", "Two", "Three"} {
		tb, err := a.newTab(filepath.Join("vault", name+".md"), "")
		if err != nil {
			t.Fatal(err)
		}
		a.tabs = append(a.tabs, tb)
	}
	a.bar = a.layout()
	names := func() string {
		var out []string
		for _, tb := range a.tabs {
			out = append(out, tb.title())
		}
		return strings.Join(out, " ")
	}
	a.dragging = a.tabs[0]
	a.drag(a.bar.spans[2].to - 2)
	if got := names(); got != "Two Three One" || a.cur().title() != "One" {
		t.Errorf("after a drag to the end: %s, front %s", got, a.cur().title())
	}
	a.drag(1)
	if got := names(); got != "One Two Three" {
		t.Errorf("after a drag back: %s", got)
	}
}
