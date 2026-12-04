package slate

import (
	"context"
	"strings"
	"testing"
)

func TestCtrlBackspaceDeletesAWord(t *testing.T) {
	browserTest(t)
	ed, err := New(Options{Markdown: "one two three", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ed.Key(Key{Name: "End", Mod: Ctrl})
	ed.Key(Key{Name: "Backspace", Mod: Ctrl})
	md, err := ed.Markdown(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if md != "one two " {
		t.Fatalf("got %q", md)
	}
}

// Ctrl+B and Ctrl+I each turn their own mark on or off and keep the other.
func TestBoldAndItalicCombine(t *testing.T) {
	browserTest(t)
	ctx := context.Background()
	ed, err := New(Options{Markdown: "one two\n", Cols: 40, Rows: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ed.Key(Key{Name: "Home", Mod: Ctrl})
	ed.Key(Key{Name: "End", Mod: Shift})
	for _, step := range []struct{ key, want string }{
		{"b", "**one two**\n"},
		{"i", "***one two***\n"},
		{"b", "*one two*\n"},
		{"b", "***one two***\n"},
		{"i", "**one two**\n"},
		{"b", "one two\n"},
		{"i", "*one two*\n"},
		{"i", "one two\n"},
	} {
		ed.Key(Key{Name: step.key, Mod: Ctrl})
		if md, err := ed.Markdown(ctx); err != nil || md != step.want {
			t.Fatalf("after Ctrl+%s: got %q, want %q, %v", step.key, md, step.want, err)
		}
	}
	if sel, err := ed.Copy(ctx); err != nil || sel != "one two" {
		t.Fatalf("selection is %q, %v", sel, err)
	}
}

// The page's keys are the same on every system. CodeMirror gives a browser
// on a Mac the Mac's own keys, where Cmd does what Ctrl does elsewhere and
// Ctrl+A, Ctrl+B and Ctrl+E move the cursor. A terminal sends no Cmd, so the
// page takes the keys of one system everywhere (web/src/platform.ts). The
// test tells the browser to report a Mac.
func TestCtrlKeysOnAMac(t *testing.T) {
	browserTest(t)
	beforeDocument = func(pg *page) error {
		return pg.conn.Call(pg.sess, "Emulation.setUserAgentOverride", map[string]any{
			"userAgent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
			"platform":  "MacIntel",
		}, nil)
	}
	defer func() { beforeDocument = nil }()
	ctx := context.Background()
	ed, err := New(Options{Markdown: "one two\n", Cols: 40, Rows: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	// The browser's own answer, which the page's Navigator object hides.
	reported, err := get[string](ctx, ed, "(() => Object.getOwnPropertyDescriptor(Navigator.prototype, 'platform').get.call(navigator))")
	if err != nil || reported != "MacIntel" {
		t.Fatalf("the browser does not report a Mac: %q, %v", reported, err)
	}

	ed.Key(Key{Name: "a", Mod: Ctrl})
	if sel, err := ed.Copy(ctx); err != nil || strings.TrimSpace(sel) != "one two" {
		t.Fatalf("Ctrl+A selected %q, %v", sel, err)
	}
	ed.Key(Key{Name: "Home", Mod: Ctrl})
	ed.Key(Key{Name: "End", Mod: Shift})
	ed.Key(Key{Name: "b", Mod: Ctrl})
	if md, err := ed.Markdown(ctx); err != nil || md != "**one two**\n" {
		t.Fatalf("after Ctrl+B: %q, %v", md, err)
	}
	ed.Key(Key{Name: "z", Mod: Ctrl})
	if md, err := ed.Markdown(ctx); err != nil || md != "one two\n" {
		t.Fatalf("after Ctrl+Z: %q, %v", md, err)
	}
}
