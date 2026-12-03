package slate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/lawsmd/slate/browser"
)

// solid returns a frame of the given size in one colour.
func solid(w, h int, c byte) frame {
	return frame{pix: bytes.Repeat([]byte{c, c, c, 255}, w*h), stride: w * 4, w: w, h: h}
}

func TestDrawSendsOnlyChangedRows(t *testing.T) {
	e := &Editor{col: 3, row: 5, cols: 4, rows: 3, cellW: 2, cellH: 6}
	if e.Draw() != nil {
		t.Fatal("Draw before the first frame should return nil")
	}

	e.frame = solid(8, 18, 10)
	first := string(e.Draw())
	if !strings.HasPrefix(first, "\x1b7\x1b[5;3H\x1bP") || !strings.HasSuffix(first, "\x1b\\\x1b8") {
		t.Fatalf("first draw should be one image at the block's corner inside a cursor save and restore: %q", first)
	}
	if strings.Count(first, "\x1bP") != 1 {
		t.Fatalf("first draw should be one image: %q", first)
	}
	if e.Draw() != nil {
		t.Fatal("Draw without a new frame should return nil")
	}

	// Change one pixel in the last cell row.
	next := solid(8, 18, 10)
	next.pix[(17*8+7)*4] = 200
	e.frame = next
	second := string(e.Draw())
	if !strings.HasPrefix(second, "\x1b7\x1b[7;3H\x1bP") || strings.Count(second, "\x1bP") != 1 {
		t.Fatalf("a change in the third row should draw at terminal row 7 only: %q", second)
	}
	if !strings.Contains(second, `"1;1;8;6`) {
		t.Fatalf("the image should be one cell row tall: %q", second)
	}

	e.Invalidate()
	if again := string(e.Draw()); !strings.HasPrefix(again, "\x1b7\x1b[5;3H") {
		t.Fatalf("Draw after Invalidate should send the whole block: %q", again)
	}
}

func TestDrawCropsAFrameLargerThanTheBlock(t *testing.T) {
	// A frame from before a resize can be larger than the block is now.
	e := &Editor{col: 1, row: 1, cols: 2, rows: 1, cellW: 2, cellH: 6}
	e.frame = solid(8, 18, 10)
	if out := string(e.Draw()); !strings.Contains(out, `"1;1;4;6`) {
		t.Fatalf("the image should be cropped to 4 by 6 pixels: %q", out)
	}
}

func TestThemeVars(t *testing.T) {
	got := Theme{Background: "#000", FontSize: 14, Vars: map[string]string{"warning": "#ff0"}}.vars()
	want := map[string]string{"bg": "#000", "size": "14px", "warning": "#ff0"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestWindowsTerminalTheme(t *testing.T) {
	settings := []byte(`{
		// comments and trailing commas are allowed
		"defaultProfile": "{a}",
		"profiles": {
			"defaults": {"colorScheme": "Night", "font": {"face": "Fira // Code",},},
			"list": [
				{"guid": "{a}", "name": "one"},
				{"guid": "{b}", "colorScheme": {"dark": "Day", "light": "Night"}, "background": "#010203"},
			],
		},
		"schemes": [
			{"name": "Night", "background": "#000000", "foreground": "#ffffff",
				"red": "#ff0000", "green": "#00ff00", "blue": "#0000ff", "brightCyan": "#aaffff"},
			{"name": "Day", "background": "#eeeeee", "foreground": "#111111", "selectionBackground": "#cccccc"},
		], /* the end */
	}`)
	got, ok := windowsTerminalTheme(settings, "")
	if !ok || got.Background != "#000000" || got.Foreground != "#ffffff" || !strings.HasPrefix(got.MonoFont, `"Fira // Code"`) {
		t.Fatalf("default profile: %+v, %v", got, ok)
	}
	// The scheme's colours set the accent, code syntax and callouts. A colour
	// the scheme leaves out sets nothing.
	wantVars := map[string]string{"syn-function": "#0000ff", "info": "#0000ff", "syn-string": "#00ff00",
		"success": "#00ff00", "syn-property": "#aaffff", "error": "#ff0000"}
	if got.Accent != "#0000ff" || !maps.Equal(got.Vars, wantVars) {
		t.Fatalf("palette: accent %q, vars %v, want %v", got.Accent, got.Vars, wantVars)
	}
	if got, ok := windowsTerminalTheme(append([]byte("\xef\xbb\xbf"), settings...), ""); !ok || got.Background != "#000000" {
		t.Fatalf("settings that start with a byte-order mark: %+v, %v", got, ok)
	}
	got, _ = windowsTerminalTheme(settings, "{B}")
	if got.Background != "#010203" || got.Foreground != "#111111" || got.Selection != "#cccccc" {
		t.Fatalf("profile with its own scheme and background: %+v", got)
	}
	if got.Accent != "" || got.Vars != nil {
		t.Fatalf("a profile's scheme replaces the palette of the defaults' scheme: %+v", got)
	}
	if _, ok := windowsTerminalTheme([]byte(`{"profiles": {}}`), ""); ok {
		t.Fatal("settings without colours or font should not be ok")
	}
}

// TestEditor runs the real editor in a headless browser.
func TestEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a browser")
	}
	if _, err := browser.Find(); err != nil {
		t.Skip(err)
	}
	ed, err := New(Options{
		Markdown: "# Title\n",
		Cols:     40, Rows: 10,
		Mentions: func(_ context.Context, query string) ([]Mention, error) {
			return []Mention{{ID: "id:1", Name: "Ada " + query}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()

	select {
	case <-ed.Updates():
	case <-time.After(5 * time.Second):
		t.Fatal("no frame arrived")
	}
	if out := ed.Draw(); !bytes.HasPrefix(out, []byte("\x1b7\x1b[1;1H\x1bP")) {
		t.Fatalf("first draw: %q", out[:min(len(out), 40)])
	}
	if ed.Modified() {
		t.Fatal("a fresh editor should not be modified")
	}

	// Go to the end and type a paragraph with a mention and a code block.
	keys := []Key{{Name: "End", Mod: Ctrl}, {Name: "Enter"}, {Name: "h"}, {Name: "i"}, {Name: " "}, {Name: "@"}, {Name: "l"}}
	for _, k := range keys {
		ed.Key(k)
	}
	time.Sleep(500 * time.Millisecond) // the completion list asks the host
	for _, k := range []Key{{Name: "Enter"}, {Name: "Enter"}, {Name: "`"}, {Name: "`"}, {Name: "`"}, {Name: "x"}} {
		ed.Key(k)
	}
	ed.Paste(" pasted")

	md, err := ed.Markdown(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Title\n\nhi [@Ada l](mention:id%3A1) \n```\nx pasted\n```"
	if md != want {
		t.Fatalf("Markdown:\n%q\nwant:\n%q", md, want)
	}
	if !ed.Modified() {
		t.Fatal("typing should mark the editor modified")
	}

	if text, rev := ed.Text(); text != want || rev == 0 {
		t.Fatalf("Text: %q at revision %d", text, rev)
	}

	raw, err := ed.ADF(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, n := range doc.Content {
		types = append(types, n.Type)
	}
	if got := strings.Join(types, " "); doc.Type != "doc" || got != "heading paragraph codeBlock" {
		t.Fatalf("ADF blocks: %s %q", doc.Type, got)
	}
	if !strings.Contains(string(raw), `"type":"mention","attrs":{"id":"id:1","text":"@Ada l"}`) {
		t.Fatalf("ADF has no mention: %s", raw)
	}

	// The cursor is in the code block: the first Ctrl+A selects the block's
	// text, the second the whole document.
	ed.Key(Key{Name: "a", Mod: Ctrl})
	if sel, err := ed.Copy(ctx); err != nil || sel != "x pasted" {
		t.Fatalf("Copy after one select-all: %q, %v", sel, err)
	}
	ed.Key(Key{Name: "a", Mod: Ctrl})
	if sel, err := ed.Copy(ctx); err != nil || sel != want {
		t.Fatalf("Copy after select-all: %q, %v", sel, err)
	}

	png, err := ed.Screenshot(ctx)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("Screenshot: %v", err)
	}
}

// browserTest skips a test that needs a browser when there is none.
func browserTest(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a browser")
	}
	if _, err := browser.Find(); err != nil {
		t.Skip(err)
	}
}

// awaitEvent returns the next event of type T, or fails after a wait.
func awaitEvent[T Event](t *testing.T, ed *Editor) T {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case ev := <-ed.Events():
			if got, ok := ev.(T); ok {
				return got
			}
		case <-timeout:
			var zero T
			t.Fatalf("no %T event arrived", zero)
		}
	}
}

func TestEdit(t *testing.T) {
	browserTest(t)
	ed, err := New(Options{Markdown: "one two three\n", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()
	if ed.Modified() {
		t.Fatal("loading the document should not mark the editor modified")
	}

	rev, err := ed.Edit(ctx, Edit{Old: "two", New: "2"}, "agent")
	if err != nil {
		t.Fatal(err)
	}
	var watched []Event
	stop := ed.Watch(func(ev Event) { watched = append(watched, ev) })
	defer stop()

	if ev := awaitEvent[Changed](t, ed); ev.Rev != rev || ev.Origin != "agent" {
		t.Fatalf("event %+v, want revision %d by agent", ev, rev)
	}
	if text, r := ed.Text(); text != "one 2 three\n" || r != rev {
		t.Fatalf("Text: %q at %d, want revision %d", text, r, rev)
	}
	if !ed.Modified() {
		t.Fatal("an edit should mark the editor modified")
	}

	if _, err := ed.Edit(ctx, Edit{Old: "absent", New: "x"}, "agent"); err == nil {
		t.Fatal("an edit of text that is not there should fail")
	}
	if _, err := ed.Edit(ctx, Edit{Old: "e", New: "x"}, "agent"); err == nil {
		t.Fatal("an edit of text that occurs twice should fail")
	}
	if _, err := ed.Edit(ctx, Edit{New: "four\n"}, "agent"); err != nil {
		t.Fatal(err)
	}
	if md, _ := ed.Markdown(ctx); md != "one 2 three\nfour\n" {
		t.Fatalf("after adding at the end: %q", md)
	}
	if len(watched) != 1 || watched[0].(Changed).Origin != "agent" {
		t.Fatalf("a watcher added after the first edit should have seen the second alone: %+v", watched)
	}

	// Each edit is one undo step.
	ed.Key(Key{Name: "z", Mod: Ctrl})
	if md, _ := ed.Markdown(ctx); md != "one 2 three\n" {
		t.Fatalf("after one undo: %q", md)
	}
	ed.Key(Key{Name: "z", Mod: Ctrl})
	if md, _ := ed.Markdown(ctx); md != "one two three\n" {
		t.Fatalf("after two undos: %q", md)
	}
}

func TestEditByWriter(t *testing.T) {
	browserTest(t)
	ed, err := New(Options{Markdown: "Hi @x\n", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()
	written := func(s Snapshot) map[string]string {
		m := map[string]string{}
		for _, w := range s.Written {
			m[w.By] = w.Text
		}
		return m
	}

	if _, err := ed.Edit(ctx, Edit{Own: true, New: "x"}, "handoff"); err == nil {
		t.Fatal("an own edit before the writer has written should fail")
	}
	if _, err := ed.Edit(ctx, Edit{New: "draft one\n"}, "handoff"); err != nil {
		t.Fatal(err)
	}
	// The user types before the draft and after it, and another writer
	// changes a word inside it.
	ed.Key(Key{Name: "Z"})
	ed.Key(Key{Name: "End", Mod: Ctrl})
	ed.Key(Key{Name: "!"})
	if _, err := ed.Edit(ctx, Edit{Old: "one", New: "ONE"}, "other"); err != nil {
		t.Fatal(err)
	}
	snap, err := ed.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Markdown != "ZHi @x\ndraft ONE\n!" {
		t.Fatalf("document: %q", snap.Markdown)
	}
	if w := written(snap); w["handoff"] != "draft ONE\n" || w["other"] != "ONE" || len(w) != 2 {
		t.Fatalf("written: %+v", snap.Written)
	}

	// A change after the read makes an edit at that revision fail.
	ed.Key(Key{Name: "?"})
	if _, err := ed.Edit(ctx, Edit{Own: true, New: "draft two\n", IfRev: snap.Rev}, "handoff"); err == nil {
		t.Fatal("an edit at an old revision should fail")
	}
	if snap, err = ed.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if snap.Markdown != "ZHi @x\ndraft ONE\n!?" {
		t.Fatalf("a refused edit changed the document: %q", snap.Markdown)
	}
	if _, err := ed.Edit(ctx, Edit{Own: true, New: "draft two\n", IfRev: snap.Rev}, "handoff"); err != nil {
		t.Fatal(err)
	}
	if snap, err = ed.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if snap.Markdown != "ZHi @x\ndraft two\n!?" {
		t.Fatalf("after replacing the writer's text: %q", snap.Markdown)
	}
	if w := written(snap); w["handoff"] != "draft two\n" || len(w) != 1 {
		t.Fatalf("written after the replacement: %+v", snap.Written)
	}

	// Undoing the replacement leaves the writer with the text it put back.
	ed.Key(Key{Name: "z", Mod: Ctrl})
	if snap, _ = ed.Snapshot(ctx); written(snap)["handoff"] != "draft ONE\n" {
		t.Fatalf("written after undo: %+v (%q)", snap.Written, snap.Markdown)
	}

	// Deleting all of a writer's text leaves it with none.
	if _, err := ed.Edit(ctx, Edit{Old: "draft ONE\n", New: ""}, "other"); err != nil {
		t.Fatal(err)
	}
	if snap, _ = ed.Snapshot(ctx); len(snap.Written) != 0 {
		t.Fatalf("written after deleting the text: %+v (%q)", snap.Written, snap.Markdown)
	}
}

func TestEditorsShareABrowserAndRestart(t *testing.T) {
	browserTest(t)
	start := time.Now()
	a, err := New(Options{Markdown: "first\n", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	first := time.Since(start)
	start = time.Now()
	b, err := New(Options{Markdown: "second\n", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	t.Logf("first editor ready in %v, second in %v", first.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
	ctx := context.Background()

	old := a.pg.Load().br
	if b.pg.Load().br != old {
		t.Fatal("two editors started two browsers")
	}
	a.Key(Key{Name: "End", Mod: Ctrl})
	a.Key(Key{Name: "x"})
	if md, err := a.Markdown(ctx); err != nil || md != "first\nx" {
		t.Fatalf("before the crash: %q, %v", md, err)
	}

	old.Conn.Send("", "Browser.crash", nil)
	awaitEvent[Restarted](t, a)
	awaitEvent[Restarted](t, b)

	if a.pg.Load().br == old || a.pg.Load().br != b.pg.Load().br {
		t.Fatal("after the crash the editors should share one new browser")
	}
	if md, err := a.Markdown(ctx); err != nil || md != "first\nx" {
		t.Fatalf("first editor after the restart: %q, %v", md, err)
	}
	if md, err := b.Markdown(ctx); err != nil || md != "second\n" {
		t.Fatalf("second editor after the restart: %q, %v", md, err)
	}
	// The cursor is where it was: the next character goes after the x.
	a.Key(Key{Name: "y"})
	if md, _ := a.Markdown(ctx); md != "first\nxy" {
		t.Fatalf("typing after the restart: %q", md)
	}
	select {
	case <-a.Updates():
	case <-time.After(5 * time.Second):
		t.Fatal("no frame arrived after the restart")
	}
}

func TestTargets(t *testing.T) {
	browserTest(t)
	ed, err := New(Options{Markdown: "Hello **there**.\n\n![chart](chart.png)\n", Target: "jira", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()

	p, err := ed.Export(ctx, "")
	if err != nil || p.Mime != "application/json" || !strings.Contains(p.Body, `"type":"strong"`) {
		t.Fatalf("export for the editor's target: %+v, %v", p, err)
	}
	md, err := ed.Export(ctx, "markdown")
	if err != nil || md.Mime != "text/markdown" || md.Body != "Hello **there**.\n\n![chart](chart.png)\n" {
		t.Fatalf("export as markdown: %+v, %v", md, err)
	}
	if _, err := ed.Export(ctx, "nowhere"); err == nil {
		t.Fatal("an export for an unknown target should fail")
	}

	losses, err := ed.Unsupported(ctx)
	if err != nil || len(losses) != 1 || !strings.Contains(losses[0].Reason, "link") {
		t.Fatalf("what jira cannot carry: %+v, %v", losses, err)
	}
	if _, err := ed.Import(ctx, "{}"); err == nil {
		t.Fatal("importing what is not an ADF document should fail")
	}
	comment := `{"version":1,"type":"doc","content":[
		{"type":"paragraph","content":[{"type":"text","text":"From "},{"type":"text","text":"Jira","marks":[{"type":"strong"}]}]},
		{"type":"mediaSingle","content":[{"type":"media","attrs":{"id":"1","type":"file","collection":""}}]}]}`
	left, err := ed.Import(ctx, comment)
	if err != nil || len(left) != 1 || left[0] != "media" {
		t.Fatalf("import of a comment with an attachment: %v, %v", left, err)
	}
	if got, err := ed.Markdown(ctx); err != nil || got != "From **Jira**" {
		t.Fatalf("the imported comment: %q, %v", got, err)
	}

	ed.SetTarget("markdown")
	if losses, err := ed.Unsupported(ctx); err != nil || len(losses) != 0 {
		t.Fatalf("markdown carries everything: %+v, %v", losses, err)
	}
	if _, err := ed.Import(ctx, "new *text*"); err != nil {
		t.Fatal(err)
	}

	raw, err := ed.Tree(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var tree struct {
		Markdown string
		Root     struct {
			Type     string
			From, To int
			Children []struct{ Type string }
		}
	}
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	if tree.Markdown != "new *text*" || tree.Root.Type != "Document" || tree.Root.To != len(tree.Markdown) ||
		len(tree.Root.Children) != 1 || tree.Root.Children[0].Type != "Paragraph" {
		t.Fatalf("tree: %s", raw)
	}

	// A text document is not Markdown: it is exported as typed, and a key
	// that writes Markdown does nothing.
	ed.SetTarget("text")
	ed.Key(Key{Name: "a", Mod: Ctrl})
	ed.Key(Key{Name: "b", Mod: Ctrl})
	if p, err := ed.Export(ctx, ""); err != nil || p.Mime != "text/plain" || p.Body != "new *text*" {
		t.Fatalf("export as text: %+v, %v", p, err)
	}
}

// TestName runs the title above the text: the user edits it, the editor
// reports the name, and the host's answer is the name that shows.
func TestName(t *testing.T) {
	browserTest(t)
	ed, err := New(Options{Markdown: "body\n", Name: "Old name", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()
	// named returns the name of the next Named event, or "" when none comes.
	named := func(wait time.Duration) string {
		deadline := time.After(wait)
		for {
			select {
			case ev := <-ed.Events():
				if n, ok := ev.(Named); ok {
					return n.Name
				}
			case <-deadline:
				return ""
			}
		}
	}
	text := func() string {
		md, err := ed.Markdown(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return md
	}
	click := func() {
		ed.Mouse(Mouse{Col: 5, Row: 1, Button: LeftButton, Action: Press})
		ed.Mouse(Mouse{Col: 5, Row: 1, Button: LeftButton, Action: Release})
	}

	// A click puts the cursor in the title. What is typed and pasted there
	// stays out of the text, and Enter ends the edit.
	click()
	ed.Key(Key{Name: "End"})
	ed.Key(Key{Name: "!"})
	ed.Paste(" and\nmore")
	ed.Key(Key{Name: "Enter"})
	if got := named(5 * time.Second); got != "Old name! and more" {
		t.Fatalf("the name after an edit: %q", got)
	}
	ed.SetName("Old name! and more")
	if got := text(); got != "body\n" || ed.Modified() {
		t.Fatalf("an edit of the title changed the text: %q, modified %v", got, ed.Modified())
	}

	// After Enter the cursor is at the start of the text. Arrow up from the
	// first line goes back into the title, and Escape drops what was typed.
	ed.Key(Key{Name: "x"})
	ed.Key(Key{Name: "ArrowUp"})
	ed.Key(Key{Name: "z"})
	ed.Key(Key{Name: "Escape"})
	ed.Key(Key{Name: "y"})
	if got := text(); got != "yxbody\n" {
		t.Fatalf("the text after keys in and out of the title: %q", got)
	}
	if got := named(300 * time.Millisecond); got != "" {
		t.Fatalf("Escape should report no name, got %q", got)
	}

	// The host refuses a name by setting the old one: the next edit starts
	// from that. Arrow down leaves the title, which reports the name too.
	click()
	ed.Key(Key{Name: "a", Mod: Ctrl})
	ed.Key(Key{Name: "N"})
	ed.Key(Key{Name: "ArrowDown"})
	if got := named(5 * time.Second); got != "N" {
		t.Fatalf("the name after a second edit: %q", got)
	}
	ed.SetName("Old name! and more")
	click()
	ed.Key(Key{Name: "End"})
	ed.Key(Key{Name: "?"})
	ed.Key(Key{Name: "Enter"})
	if got := named(5 * time.Second); got != "Old name! and more?" {
		t.Fatalf("the name after a refused edit: %q", got)
	}
}

// A list item that wraps continues under its own text, whatever precedes
// the text: an indent of spaces or tabs, a bullet, a number, a task box, a
// quote mark, or the marker as typed where the cursor is.
func TestListItemsWrapUnderTheirText(t *testing.T) {
	browserTest(t)
	words := strings.Repeat("lorem ipsum dolor sit amet ", 4)
	doc := "- " + words + "\n" +
		"- " + words + "\n" +
		"  - " + words + "\n" +
		"\t- " + words + "\n" +
		"\t\t- " + words + "\n" +
		"  second line " + words + "\n\n" +
		"1. " + words + "\n" +
		"10. " + words + "\n\n" +
		"- [ ] " + words + "\n\n" +
		"> - " + words + "\n"
	ed, err := New(Options{Markdown: doc, Cols: 40, Rows: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	// For each hanging line, the left edge of the first letter of each row.
	rows, err := get[[][]float64](context.Background(), ed, `(() => [...document.querySelectorAll(".cm-line.sl-hang")].map((line) => {
		const lefts = new Map();
		const texts = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
		for (let n; (n = texts.nextNode()); ) {
			for (let i = 0; i < n.data.length; i++) {
				if (!/[a-z]/.test(n.data[i])) continue;
				const r = document.createRange();
				r.setStart(n, i);
				r.setEnd(n, i + 1);
				const box = r.getBoundingClientRect();
				const top = Math.round(box.top);
				lefts.set(top, Math.min(lefts.get(top) ?? Infinity, box.left));
			}
		}
		return [...lefts.values()];
	}))`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 10 {
		t.Fatalf("%d hanging lines, want 10: %v", len(rows), rows)
	}
	for i, lefts := range rows {
		if len(lefts) < 2 {
			t.Fatalf("line %d did not wrap: %v", i, lefts)
		}
		for _, left := range lefts[1:] {
			if d := left - lefts[0]; d < -0.75 || d > 0.75 {
				t.Errorf("line %d: a row starts at %.2f px, the text at %.2f", i, left, lefts[0])
			}
		}
	}
	if !t.Failed() && rows[4][0]-rows[0][0] < 30 {
		t.Errorf("two tabs indent an item by %.2f px", rows[4][0]-rows[0][0])
	}
}

func TestDrawTellsABlinkFromNewContent(t *testing.T) {
	e := &Editor{col: 1, row: 1, cols: 4, rows: 3, cellW: 2, cellH: 6}
	frame := func(c byte, blinked, touched bool) {
		e.blinked.Store(blinked)
		e.touched.Store(touched)
		blinked, touched = e.blinked.Swap(false), e.touched.Swap(false)
		e.frame = solid(8, 18, c)
		if !blinked || touched {
			e.fresh = true
		}
	}

	frame(10, true, false)
	if e.Draw() == nil || e.Blinked() {
		t.Fatal("the first draw sends the whole block, which is more than a blink")
	}
	frame(20, true, false)
	if e.Draw() == nil || !e.Blinked() {
		t.Fatal("a frame after the page's word of a blink should count as a blink")
	}
	frame(30, true, true)
	if e.Draw() == nil || e.Blinked() {
		t.Fatal("a blink together with a call to the page is new content")
	}
	frame(40, false, false)
	frame(50, true, false)
	if e.Draw() == nil || e.Blinked() {
		t.Fatal("a blink drawn together with an earlier frame is new content")
	}
	frame(50, false, false)
	if e.Draw() != nil {
		t.Fatal("a frame with the same pixels should draw nothing")
	}
	frame(55, true, false)
	if e.Draw() == nil || !e.Blinked() {
		t.Fatal("a blink after a frame that showed nothing new is still a blink")
	}
	frame(60, true, false)
	e.Invalidate()
	if e.Draw() == nil || e.Blinked() {
		t.Fatal("a whole block is more than a blink")
	}
}

// TestCursorBlinks runs the real editor and counts the frames it sends while
// nothing is typed.
func TestCursorBlinks(t *testing.T) {
	browserTest(t)
	// blinks draws for a while and returns how many draws were blinks and
	// how many were not.
	blinks := func(ed *Editor, wait time.Duration) (blinks, others int) {
		timeout := time.After(wait)
		for {
			select {
			case <-ed.Updates():
				if ed.Draw() == nil {
					continue
				}
				if ed.Blinked() {
					blinks++
				} else {
					others++
				}
			case <-timeout:
				return blinks, others
			}
		}
	}

	ed, err := New(Options{Markdown: "text\n", Cols: 40, Rows: 6})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	blinks(ed, time.Second) // the first frames
	if n, others := blinks(ed, 3*time.Second); n < 3 || n > 6 || others != 0 {
		t.Fatalf("an idle editor with focus drew %d blinks and %d other frames in 3 s, want 3 to 6 blinks only", n, others)
	}

	ed.Key(Key{Name: "x"})
	if _, others := blinks(ed, 400*time.Millisecond); others == 0 {
		t.Fatal("a typed character should draw as new content")
	}

	ed.Focus(false)
	blinks(ed, 500*time.Millisecond) // the frame that hides the cursor
	if n, others := blinks(ed, 2*time.Second); n+others != 0 {
		t.Fatalf("an editor without focus drew %d blinks and %d other frames", n, others)
	}

	steady, err := New(Options{Markdown: "text\n", Cols: 40, Rows: 6, SteadyCursor: true})
	if err != nil {
		t.Fatal(err)
	}
	defer steady.Close()
	blinks(steady, time.Second)
	if n, others := blinks(steady, 2*time.Second); n+others != 0 {
		t.Fatalf("a steady cursor drew %d blinks and %d other frames", n, others)
	}
}
