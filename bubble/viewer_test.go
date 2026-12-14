package bubble

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/browser/browsertest"
)

// await returns the next event of type T from a viewer.
func await[T slate.Event](t *testing.T, v *slate.Viewer) T {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case ev := <-v.Events():
			if got, ok := ev.(T); ok {
				return got
			}
		case <-timeout:
			var zero T
			t.Fatalf("no %T event arrived", zero)
		}
	}
}

// TestViewerBlock runs a block that shows a mail message: the mouse and the
// keys reach the message, nothing is typed into it, and the same block
// shows an editor in its place, as a mail program does for a reply.
func TestViewerBlock(t *testing.T) {
	browsertest.Need(t)
	t.Setenv("SLATE_CELL", "")
	rec := &recorder{}
	m, err := OpenViewer(ViewerConfig{Painter: rec})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	v := m.Viewer()
	if v == nil || m.Editor() != nil {
		t.Fatalf("a viewer block has viewer %v and editor %v", v, m.Editor())
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.SetRect(0, 1, 40, 10)
	m.Update(cellMsg{10, 20})

	// One link fills the block, so the mouse is over it wherever it is.
	v.Show(slate.Message{HTML: `<body style="margin:0;background:#fafafa">` +
		`<a href="https://example.com/there" style="display:block;height:3000px">there</a>`})
	if l := await[slate.Loaded](t, v); l.Background != "#fafafa" {
		t.Fatalf("loaded: %+v", l)
	}
	if got := m.Background(); got != "#fafafa" {
		t.Errorf("the block of an HTML message reports the background %q", got)
	}

	// The mouse moving with no button held says which link it is over.
	m.Update(tea.MouseMotionMsg{X: 5, Y: 4})
	if h := await[slate.Hovered](t, v); h.Href != "https://example.com/there" {
		t.Errorf("hovered: %+v", h)
	}
	m.Update(tea.MouseMotionMsg{X: 5, Y: 0}) // above the block: not the viewer's
	m.Update(tea.MouseClickMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	if f := await[slate.Followed](t, v); f.Href != "https://example.com/there" || f.Text != "there" {
		t.Errorf("followed: %+v", f)
	}

	// Keys scroll. Text and pastes go nowhere.
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m.Update(tea.PasteMsg{Content: "pasted"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	var at slate.Scrolled
	for range 50 {
		if at = await[slate.Scrolled](t, v); at.Top > 0 {
			break
		}
	}
	if at.Top == 0 || at.View != 200 {
		t.Errorf("after a page down: %+v", at)
	}
	ctx := context.Background()
	if text, err := v.Text(ctx); err != nil || strings.TrimSpace(text) != "there" {
		t.Errorf("the message's text after typing at it: %q, %v", text, err)
	}

	// The block shows an editor for the reply, and the message again.
	ed, err := m.NewEditor(slate.Options{Markdown: "reply"})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	if cmd := m.Show(ed); cmd == nil || m.Editor() != ed || m.Viewer() != nil {
		t.Fatal("Show did not put the editor in the viewer's place")
	}
	m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if md, err := ed.Markdown(ctx); err != nil || md != "areply" {
		t.Errorf("the editor in a viewer's block holds %q, %v", md, err)
	}
	if cmd := m.ShowViewer(v); cmd == nil || m.Viewer() != v || m.Editor() != nil {
		t.Fatal("ShowViewer did not bring the message back")
	}

	// A second viewer made for the block has its size.
	other, err := m.NewViewer(slate.ViewerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.Show(slate.Message{Text: strings.Repeat("line\n", 200)})
	await[slate.Loaded](t, other)
	other.Key(slate.Key{Name: "End"})
	for range 50 {
		if at = await[slate.Scrolled](t, other); at.Top > 0 {
			break
		}
	}
	if at.View != 200 {
		t.Errorf("a viewer made for a block ten rows of 20 pixels high shows %d pixels", at.View)
	}
}
