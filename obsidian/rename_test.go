package obsidian

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// write makes the files of a vault under root, each a path and its text.
func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRetarget(t *testing.T) {
	text := "See [[Old]] and [[Old#Part|alias]], ![[Old]], [[ Old ]], [[Older]] and [[#Old]].\n" +
		"`[[Old]]` and ``a ` [[Old]]`` in code, then [[Old]].\n" +
		"```md\n[[Old]]\n```\n" +
		"~~~\n[[Old]]\n```\n[[Old]]\n~~~\n" +
		"| [[Old\\|x]] | [[Old|y]] |\n"
	want := "See [[New One]] and [[New One#Part|alias]], ![[New One]], [[ New One ]], [[Older]] and [[#Old]].\n" +
		"`[[Old]]` and ``a ` [[Old]]`` in code, then [[New One]].\n" +
		"```md\n[[Old]]\n```\n" +
		"~~~\n[[Old]]\n```\n[[Old]]\n~~~\n" +
		"| [[New One\\|x]] | [[New One|y]] |\n"
	got, n := retarget([]byte(text), map[string]string{"Old": "New One"})
	if string(got) != want || n != 7 {
		t.Errorf("%d links changed:\n%s\nwant 7:\n%s", n, got, want)
	}
	if same, n := retarget([]byte(text), map[string]string{"Other": "x"}); n != 0 || string(same) != text {
		t.Errorf("a target the text does not name changed %d links", n)
	}
}

func TestRename(t *testing.T) {
	root := t.TempDir()
	one := "\xEF\xBB\xBFSee [[Old Name]] and [[Old Name#Part|alias]].\r\n\r\n`[[Old Name]]` stays.\r\n\r\n| [[Old Name\\|x]] |\r\n"
	write(t, root, map[string]string{
		".obsidian/app.json": "{}",
		"Old Name.md":        "Self [[Old Name]] and [[#Top]].\n",
		"a/One.md":           one,
		"b/Two.md":           "[[Other]] [[old name]] [[Old Name.md]]\n",
		"b/Other.md":         "no links\n",
		"Three.md":           "[[b/Other]] and [[Missing]]\n",
	})
	v, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	old, renamed := filepath.Join(root, "Old Name.md"), filepath.Join(root, "New Name.md")
	if err := os.Rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	links, err := v.Rename(old, renamed, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	total := 0
	for _, r := range links {
		rel, _ := filepath.Rel(root, r.Path)
		got = append(got, filepath.ToSlash(rel))
		total += r.Links
		if err := v.Rewrite(r); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
	}
	if strings.Join(got, " ") != "New Name.md a/One.md b/Two.md" || total != 6 {
		t.Fatalf("%d links in %v", total, got)
	}
	for rel, want := range map[string]string{
		"New Name.md": "Self [[New Name]] and [[#Top]].\n",
		"a/One.md":    "\xEF\xBB\xBFSee [[New Name]] and [[New Name#Part|alias]].\r\n\r\n`[[Old Name]]` stays.\r\n\r\n| [[New Name\\|x]] |\r\n",
		"b/Two.md":    "[[Other]] [[New Name]] [[New Name.md]]\n",
		"Three.md":    "[[b/Other]] and [[Missing]]\n",
	} {
		if text := read(t, root, rel); text != want {
			t.Errorf("%s holds %q, want %q", rel, text, want)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(root, "*", ".slate-*")); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}

	// A rename to a name another note has: the links take the path.
	from, to := filepath.Join(root, "b", "Other.md"), filepath.Join(root, "b", "One.md")
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	// The text of a note that is being edited counts in place of its file.
	two := filepath.Join(root, "b", "Two.md")
	links, err = v.Rename(from, to, map[string]string{two: "typed [[Other]] and [[Other|o]]\n"})
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[0].Path != filepath.Join(root, "Three.md") || links[1].Path != two {
		t.Fatalf("the notes that change: %+v", links)
	}
	if links[0].Targets["b/Other"] != "b/One" || links[1].Targets["Other"] != "b/One" || links[1].Links != 2 {
		t.Errorf("the links become %+v and %+v", links[0].Targets, links[1].Targets)
	}

	// A note that changed since it was read is left alone.
	time.Sleep(20 * time.Millisecond)
	write(t, root, map[string]string{"Three.md": "[[b/Other]] and more text\n"})
	if err := v.Rewrite(links[0]); !errors.Is(err, ErrChanged) {
		t.Errorf("a changed note: %v", err)
	}
	if text := read(t, root, "Three.md"); text != "[[b/Other]] and more text\n" {
		t.Errorf("a changed note was rewritten: %q", text)
	}
}

// A name that differs only in its case is a rename too.
func TestRenameCase(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{".obsidian/app.json": "{}", "note.md": "x\n", "Other.md": "[[note]] [[Note]]\n"})
	v, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	old, renamed := filepath.Join(root, "note.md"), filepath.Join(root, "Note.md")
	if err := os.Rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	links, err := v.Rename(old, renamed, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Links != 1 || links[0].Targets["note"] != "Note" {
		t.Fatalf("the links that change: %+v", links)
	}
}
