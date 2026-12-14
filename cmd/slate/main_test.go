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
		{"help", "help", ""},
		{"guide", "guide", ""},
		{"notes.md", "open", "notes.md"},
		{`C:\vault\a note.txt`, "open", `C:\vault\a note.txt`},
		// A file slate does not open still goes to open, which says so.
		{"report.pdf", "open", "report.pdf"},
		{"a.md|b.md", "open", "a.md|b.md"},
		// open takes --browser from either side of the file.
		{"notes.md|--browser", "open", "notes.md|--browser"},
		{"--browser|notes.md", "open", "--browser|notes.md"},
		{"ls|-json", "ls", "-json"},
		{"read", "read", ""},
		{"edit|-new|text|7", "edit", "-new|text|7"},
		{"shot|-o|out.png|file.md", "shot", "-o|out.png|file.md"},
		{"mail|-remote|letter.eml", "mail", "-remote|letter.eml"},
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

// TestOpenRefuses checks the files open turns away before it starts an
// editor.
func TestTakeFlag(t *testing.T) {
	for _, c := range []struct {
		args  string
		rest  string
		found bool
	}{
		{"notes.md", "notes.md", false},
		{"notes.md|--browser", "notes.md", true},
		{"-browser|notes.md", "notes.md", true},
		{"--browser", "", true},
		{"browser.md", "browser.md", false},
	} {
		rest, found := takeFlag(strings.Split(c.args, "|"), "browser")
		if strings.Join(rest, "|") != c.rest || found != c.found {
			t.Errorf("takeFlag(%q) = %q, %v; want %q, %v", c.args, rest, found, c.rest, c.found)
		}
	}
}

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
		{[]string{"--browser"}, "one file"},
		{[]string{"--browser", "a.md", "b.md"}, "one file"},
		{[]string{dir, "--browser"}, "--browser opens one file"},
		{[]string{"-browser", filepath.Join(dir, "report.pdf")}, "report.pdf: unsupported file type"},
		{[]string{latin1, "--browser"}, "latin1.txt: not UTF-8"},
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
