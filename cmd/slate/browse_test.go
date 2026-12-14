package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/internal/serve"
	"github.com/lawsmd/slate/internal/textfile"
)

// page stands in for the server and the tab: it holds the text the tab has.
type page struct {
	text  string
	name  string
	state serve.State
	theme slate.Theme
}

func (p *page) Text() (string, uint64)  { return p.text, 0 }
func (p *page) SetMarkdown(text string) { p.text = text }
func (p *page) SetName(name string)     { p.name = name }
func (p *page) SetState(s serve.State)  { p.state = s }
func (p *page) SetTheme(t slate.Theme)  { p.theme = t }
func (p *page) Connected() bool         { return true }
func (p *page) types(b *session, text string) {
	p.text = text
	b.changed(slate.Changed{Origin: "user"})
}

// sessionOn opens a session on a file with the given bytes, or on a file
// that is not there when content is empty.
func sessionOn(t *testing.T, content string) (*session, *page, string) {
	t.Helper()
	terminalTheme = func() (slate.Theme, bool) { return slate.Theme{}, false }
	path := filepath.Join(t.TempDir(), "note.md")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file, text, err := textfile.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := &page{text: text}
	return &session{doc: p, file: file, seen: stampOf(path)}, p, path
}

func onDisk(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// rewrite changes a file as another program would, at a time the session
// can tell from its own.
func rewrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func TestSaveKeepsLineEndsAndMark(t *testing.T) {
	b, p, path := sessionOn(t, "\xef\xbb\xbfone\r\ntwo\r\n")
	if p.text != "one\ntwo\n" {
		t.Fatalf("the page got %q", p.text)
	}
	b.save()
	if b.dirty || !b.savedAt.IsZero() {
		t.Fatal("a save with nothing changed wrote the file")
	}
	// The host's own change is the file's text, loaded.
	if b.changed(slate.Changed{Origin: "host"}) || b.dirty {
		t.Fatal("the host's change counts as the user's")
	}
	p.text = "one\ntwo\nthree\n"
	if !b.changed(slate.Changed{Origin: "user"}) || !b.dirty || !b.due {
		t.Fatal("a change asked for no save")
	}
	b.save()
	if got := onDisk(t, path); got != "\xef\xbb\xbfone\r\ntwo\r\nthree\r\n" {
		t.Fatalf("file %q", got)
	}
	b.publish()
	if b.dirty || b.due || p.state != (serve.State{Title: "note.md", Saved: true}) {
		t.Fatalf("after the save: dirty %v, state %+v", b.dirty, p.state)
	}
}

func TestFirstSaveMakesTheFile(t *testing.T) {
	b, p, path := sessionOn(t, "")
	p.types(b, "new\n")
	b.save()
	if got := onDisk(t, path); got != "new\n" || b.dirty {
		t.Fatalf("file %q, dirty %v", got, b.dirty)
	}
	// A file removed under the session is written again by the next save.
	os.Remove(path)
	b.check()
	p.types(b, "new\nagain\n")
	b.save()
	if got := onDisk(t, path); got != "new\nagain\n" || b.conflict {
		t.Fatalf("file %q, conflict %v", got, b.conflict)
	}
}

func TestFileChangedOnDisk(t *testing.T) {
	b, p, path := sessionOn(t, "one\n")

	// With no changes of its own the tab takes the file's text.
	rewrite(t, path, "from disk\r\n")
	b.check()
	if p.text != "from disk\n" || b.dirty || b.conflict || !b.file.CRLF {
		t.Fatalf("text %q, dirty %v, conflict %v, CRLF %v", p.text, b.dirty, b.conflict, b.file.CRLF)
	}

	// With changes of its own a save leaves the file alone.
	p.types(b, "mine\n")
	rewrite(t, path, "theirs\n")
	b.save()
	b.publish()
	if got := onDisk(t, path); got != "theirs\n" || !b.conflict || !b.dirty || !p.state.Conflict || p.state.Saved {
		t.Fatalf("file %q, conflict %v, state %+v", got, b.conflict, p.state)
	}
	b.check()
	b.signalled(serve.Detached)
	if got := onDisk(t, path); got != "theirs\n" || p.text != "mine\n" {
		t.Fatalf("while the user had not chosen: file %q, text %q", got, p.text)
	}

	// The user keeps the tab's text.
	b.signalled(serve.KeepText)
	if got := onDisk(t, path); got != "mine\r\n" || b.conflict || b.dirty {
		t.Fatalf("after keeping: file %q, conflict %v, dirty %v", got, b.conflict, b.dirty)
	}

	// The check finds the change too, and the user takes the file's text.
	p.types(b, "mine again\n")
	rewrite(t, path, "theirs again\n")
	b.check()
	if !b.conflict {
		t.Fatal("the check missed the change")
	}
	b.signalled(serve.LoadFile)
	if p.text != "theirs again\n" || b.conflict || b.dirty || onDisk(t, path) != "theirs again\n" {
		t.Fatalf("after loading: text %q, conflict %v, dirty %v", p.text, b.conflict, b.dirty)
	}
}

func TestCheckTriesAFailedSaveAgain(t *testing.T) {
	b, p, path := sessionOn(t, "")
	// A folder in the file's place refuses the write.
	blocked := filepath.Join(filepath.Dir(path), "blocked")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	b.file.Path, b.seen = blocked, stampOf(blocked)
	p.types(b, "two\n")
	b.save()
	if !b.dirty || !b.alert {
		t.Fatalf("a save into a folder: dirty %v, note %q", b.dirty, b.note)
	}
	b.file.Path, b.seen = path, stampOf(path)
	b.check()
	if got := onDisk(t, path); got != "two\n" || b.dirty || b.alert {
		t.Fatalf("file %q, dirty %v, note %q", got, b.dirty, b.note)
	}
}

func TestRenameMovesTheFile(t *testing.T) {
	b, p, path := sessionOn(t, "one\n")
	p.types(b, "two\n")
	b.changed(slate.Named{Name: "other"})
	to := filepath.Join(filepath.Dir(path), "other.md")
	if got := onDisk(t, to); got != "two\n" || p.name != "other" || b.file.Path != to || b.dirty {
		t.Fatalf("file %q, name %q, path %q", got, p.name, b.file.Path)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the old file is still there")
	}
	// The next save goes to the new name, and finds no change it did not make.
	p.types(b, "three\n")
	b.save()
	if got := onDisk(t, to); got != "three\n" || b.conflict {
		t.Fatalf("file %q, conflict %v", got, b.conflict)
	}
	// A name a file cannot have is refused, and the page gets the old one back.
	b.changed(slate.Named{Name: "a/b"})
	if p.name != "other" || !b.alert || b.file.Path != to {
		t.Fatalf("name %q, note %q", p.name, b.note)
	}
}

func TestThemeIsTheTerminals(t *testing.T) {
	b, p, _ := sessionOn(t, "one\n")
	terminalTheme = func() (slate.Theme, bool) {
		return slate.Theme{Background: "#111111", Foreground: "#eeeeee", Accent: "#0000ff"}, true
	}
	b.check()
	if p.theme.Background != "#111111" || p.theme.Accent != "#0000ff" {
		t.Fatalf("theme %+v", p.theme)
	}
	// What the terminal reports itself counts for more than its settings.
	b.reported.Background = "#222222"
	if got := b.theme(); got.Background != "#222222" || got.Foreground != "#eeeeee" {
		t.Fatalf("theme %+v", got)
	}
}

// TestRunSavesAfterTheDelay runs the session's loop on a real clock.
func TestRunSavesAfterTheDelay(t *testing.T) {
	b, p, path := sessionOn(t, "one\n")
	autosaveDelay, checkEvery = 40*time.Millisecond, time.Hour
	t.Cleanup(func() { autosaveDelay, checkEvery = time.Second, 2*time.Second })
	b.events, b.colours = make(chan slate.Event, 8), make(chan slate.Theme, 1)
	b.stop, b.done = make(chan struct{}), make(chan struct{})
	states := make(chan status, 64)
	b.report = func(st status) { states <- st }
	signals := make(chan serve.Signal, 1)
	go b.run(signals)

	p.text = "one\ntwo\n"
	b.events <- slate.Changed{Origin: "user"}
	for st := range states {
		if !st.dirty && !st.savedAt.IsZero() {
			break
		}
	}
	if got := onDisk(t, path); got != "one\ntwo\n" {
		t.Fatalf("file %q", got)
	}

	// A change that has not waited out the delay is saved when the session stops.
	p.text = "one\ntwo\nthree\n"
	b.events <- slate.Changed{Origin: "user"}
	close(b.stop)
	<-b.done
	if got := onDisk(t, path); got != "one\ntwo\nthree\n" {
		t.Fatalf("file %q after the stop", got)
	}
}
