package textfile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTarget(t *testing.T) {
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
		got, ok := Target(path)
		if got != want || ok != (want != "") {
			t.Errorf("Target(%q) = %q, %v; want %q", path, got, ok, want)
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
	if got := Title(note); got != "note" {
		t.Errorf("Title = %q", got)
	}
	if got := Title("a.b/Meeting 3.4 notes.txt"); got != "Meeting 3.4 notes" {
		t.Errorf("Title keeps the dots inside a name: %q", got)
	}
	for name, want := range map[string]string{
		"Fresh name": filepath.Join(dir, "Fresh name.md"),
		"v1.2 plan":  filepath.Join(dir, "v1.2 plan.md"),
		// A file that has not been saved yet takes any free name too.
		"taken": "", "a/b": "", `a\b`: "", "what?": "", "": "", "dot.": "", " space": "", "..": "",
	} {
		got, err := Renamed(note, name)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Renamed(note.md, %q) = %q, %v; want %q", name, got, err, want)
		}
	}
	// Another extension's file of that name is not in the way.
	if got, err := Renamed(filepath.Join(dir, "new.markdown"), "taken"); err != nil || filepath.Base(got) != "taken.markdown" {
		t.Errorf("Renamed(new.markdown, taken) = %q, %v", got, err)
	}
	// A change of case alone is a rename of the file to itself.
	if got, err := Renamed(note, "Note"); err != nil || filepath.Base(got) != "Note.md" {
		t.Errorf("Renamed(note.md, Note) = %q, %v", got, err)
	}
	// Rename moves the file, and passes over one that was never saved.
	if got, err := Rename(note, "Moved"); err != nil || got != filepath.Join(dir, "Moved.md") {
		t.Fatalf("Rename = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Moved.md")); err != nil {
		t.Error(err)
	}
	if got, err := Rename(filepath.Join(dir, "never saved.md"), "Still new"); err != nil || filepath.Base(got) != "Still new.md" {
		t.Errorf("Rename of a file that is not there = %q, %v", got, err)
	}
}

func TestLoadAndSave(t *testing.T) {
	dir := t.TempDir()
	// A file comes back byte for byte: its mark and its line ends.
	for name, data := range map[string]string{
		"plain.md":  "one\ntwo\n",
		"crlf.md":   "one\r\ntwo\r\n",
		"marked.md": "\xef\xbb\xbfone\r\ntwo\r\n",
		"empty.txt": "",
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		f, text, err := Load(p)
		if err != nil || strings.Contains(text, "\r") || strings.HasPrefix(text, "\xef") {
			t.Fatalf("Load(%s) = %q, %v", name, text, err)
		}
		if err := f.Save(text); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(p); string(got) != data {
			t.Errorf("%s came back as %q", name, got)
		}
	}

	// A file that is not there is empty, and Save makes it with its folder.
	fresh := filepath.Join(dir, "new folder", "note.md")
	f, text, err := Load(fresh)
	if err != nil || text != "" {
		t.Fatalf("Load of a file that is not there = %q, %v", text, err)
	}
	if err := f.Save("hello\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(fresh); string(got) != "hello\n" {
		t.Errorf("the new file holds %q", got)
	}

	// Bytes that are not UTF-8 are refused and left alone.
	latin1 := filepath.Join(dir, "latin1.txt")
	if err := os.WriteFile(latin1, []byte("caf\xe9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(latin1); err == nil || !strings.Contains(err.Error(), "latin1.txt: not UTF-8") {
		t.Errorf("Load of Latin-1 = %v", err)
	}
	if got, _ := os.ReadFile(latin1); !slices.Equal(got, []byte("caf\xe9\n")) {
		t.Errorf("Load changed a file it refused: %q", got)
	}
}
