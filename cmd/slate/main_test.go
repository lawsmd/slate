package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRoute(t *testing.T) {
	for _, c := range []struct {
		args    string
		command string
		rest    string
	}{
		{"", "", ""},
		{"-h", "help", ""},
		{"--help", "help", ""},
		{"notes.md", "open", "notes.md"},
		{`C:\vault\a note.txt`, "open", `C:\vault\a note.txt`},
		// A file slate does not open still goes to open, which says so.
		{"report.pdf", "open", "report.pdf"},
		{"a.md|b.md", "open", "a.md|b.md"},
		{"ls|-json", "ls", "-json"},
		{"read", "read", ""},
		{"edit|-new|text|7", "edit", "-new|text|7"},
		{"shot|-o|out.png|file.md", "shot", "-o|out.png|file.md"},
		// A file named after a command has an extension, so the two differ.
		{"edit.md", "open", "edit.md"},
	} {
		var args []string
		if c.args != "" {
			args = strings.Split(c.args, "|")
		}
		command, rest := route(args)
		if command != c.command || strings.Join(rest, "|") != c.rest {
			t.Errorf("route(%q) = %q, %q; want %q, %q", args, command, rest, c.command, c.rest)
		}
	}
}

func TestFileTarget(t *testing.T) {
	for path, want := range map[string]string{
		"note.md":             "markdown",
		"NOTE.MD":             "markdown",
		"a.b/long.markdown":   "markdown",
		`C:\vault\list.txt`:   "text",
		"list.TXT":            "text",
		"report.pdf":          "",
		"main.go":             "",
		"README":              "",
		"md":                  "",
		".md":                 "markdown", // a file with only an extension
		"archive.md.zip":      "",
		"folder.txt/data.csv": "",
	} {
		got, ok := fileTarget(path)
		if got != want || ok != (want != "") {
			t.Errorf("fileTarget(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
}

func TestRenamed(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "note.md")
	for _, name := range []string{"note.md", "taken.md", "taken.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := fileTitle(note); got != "note" {
		t.Errorf("fileTitle = %q", got)
	}
	if got := fileTitle("a.b/Meeting 3.4 notes.txt"); got != "Meeting 3.4 notes" {
		t.Errorf("fileTitle keeps the dots inside a name: %q", got)
	}
	for name, want := range map[string]string{
		"Fresh name": filepath.Join(dir, "Fresh name.md"),
		"v1.2 plan":  filepath.Join(dir, "v1.2 plan.md"),
		// A file that has not been saved yet takes any free name too.
		"taken": "", "a/b": "", `a\b`: "", "what?": "", "": "", "dot.": "", " space": "", "..": "",
	} {
		got, err := renamed(note, name)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("renamed(note.md, %q) = %q, %v; want %q", name, got, err, want)
		}
	}
	// Another extension's file of that name is not in the way.
	if got, err := renamed(filepath.Join(dir, "new.markdown"), "taken"); err != nil || filepath.Base(got) != "taken.markdown" {
		t.Errorf("renamed(new.markdown, taken) = %q, %v", got, err)
	}
	// A change of case alone is a rename of the file to itself.
	if got, err := renamed(note, "Note"); err != nil || filepath.Base(got) != "Note.md" {
		t.Errorf("renamed(note.md, Note) = %q, %v", got, err)
	}
}

// TestOpenRefuses checks the files open turns away before it starts an
// editor.
func TestOpenRefuses(t *testing.T) {
	dir := t.TempDir()
	latin1 := filepath.Join(dir, "latin1.txt")
	if err := os.WriteFile(latin1, []byte("caf\xe9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "one file"},
		{[]string{"a.md", "b.md"}, "one file"},
		{[]string{filepath.Join(dir, "report.pdf")}, "report.pdf: unsupported file type"},
		{[]string{latin1}, "latin1.txt: not UTF-8"},
	} {
		err := open(c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("open(%q) = %v; want an error with %q", c.args, err, c.want)
		}
	}
	if got, _ := os.ReadFile(latin1); !slices.Equal(got, []byte("caf\xe9\n")) {
		t.Errorf("open changed a file it refused: %q", got)
	}
}
