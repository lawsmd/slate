package obsidian

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// newVault makes a vault in a temp folder with the given files, each a path
// from the root with forward slashes.
func newVault(t *testing.T, settings string, files ...string) *Vault {
	t.Helper()
	root := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".obsidian/app.json", settings)
	for _, f := range files {
		write(f, "")
	}
	v, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The names that make a vault hard: spaces, apostrophes, an ampersand, other
// scripts, a pair that differs only by case, a note and a picture.
var hard = []string{
	"HOLDING.md",
	"CLAUDE.md",
	"1 - World/Lugsden.md",
	"1 - World/Hone no Kyūden.md",
	"4 - Characters/Ss'ath'erel.md",
	"4 - Characters/Eye of Felix.md",
	"4 - Characters/Infinite Majesties (NW).md",
	"5 - Factions/Architects.md",
	"5 - Factions/Lords & Ladies.md",
	"8 - Notes/Holding.md",
	"8 - Notes/Style — Document Conventions.md",
	"8 - Notes/Sessions/Lugsden.md",
	"9 - Attachments/Citadel Cruor DM Map.jpg",
	"9 - Attachments/map.png",
	".trash/Eye of Felix.md",
	".obsidian/plugins/x/README.md",
}

func TestFind(t *testing.T) {
	v := newVault(t, "{}", hard...)
	for _, p := range []string{"HOLDING.md", "1 - World/Lugsden.md", "1 - World/New folder/Not yet.md", "."} {
		root, ok := Find(filepath.Join(v.Root, filepath.FromSlash(p)))
		if !ok || root != v.Root {
			t.Errorf("Find(%q) = %q, %v", p, root, ok)
		}
	}
	if root, ok := Find(t.TempDir()); ok {
		t.Errorf("a folder outside any vault is in %q", root)
	}
}

func TestResolve(t *testing.T) {
	v := newVault(t, "{}", hard...)
	at := func(rel string) string { return filepath.Join(v.Root, filepath.FromSlash(rel)) }
	tests := []struct{ from, target, want string }{
		{"CLAUDE.md", "Eye of Felix", "4 - Characters/Eye of Felix.md"},
		{"CLAUDE.md", "eye of felix", "4 - Characters/Eye of Felix.md"},
		{"CLAUDE.md", " Eye of Felix ", "4 - Characters/Eye of Felix.md"},
		{"CLAUDE.md", "Eye of Felix.md", "4 - Characters/Eye of Felix.md"},
		{"CLAUDE.md", "Ss'ath'erel", "4 - Characters/Ss'ath'erel.md"},
		{"CLAUDE.md", "Infinite Majesties (NW)", "4 - Characters/Infinite Majesties (NW).md"},
		{"CLAUDE.md", "Hone no Kyūden", "1 - World/Hone no Kyūden.md"},
		{"CLAUDE.md", "Style — Document Conventions", "8 - Notes/Style — Document Conventions.md"},
		{"CLAUDE.md", "Lords & Ladies", "5 - Factions/Lords & Ladies.md"},
		// A picture is named whole.
		{"CLAUDE.md", "Citadel Cruor DM Map.jpg", "9 - Attachments/Citadel Cruor DM Map.jpg"},
		{"CLAUDE.md", "map.png", "9 - Attachments/map.png"},
		{"CLAUDE.md", "map", ""},
		// Two names that differ by case: the case typed decides.
		{"CLAUDE.md", "Holding", "8 - Notes/Holding.md"},
		{"CLAUDE.md", "HOLDING", "HOLDING.md"},
		{"8 - Notes/Holding.md", "holding", "8 - Notes/Holding.md"},
		{"CLAUDE.md", "holding", "HOLDING.md"},
		// Two notes of one name: the one beside the link, then the one nearest the root.
		{"CLAUDE.md", "Lugsden", "1 - World/Lugsden.md"},
		{"8 - Notes/Sessions/Lugsden.md", "Lugsden", "8 - Notes/Sessions/Lugsden.md"},
		{"8 - Notes/Holding.md", "Lugsden", "1 - World/Lugsden.md"},
		// A path, from the root or from the note's folder, or the end of one.
		{"CLAUDE.md", "8 - Notes/Sessions/Lugsden", "8 - Notes/Sessions/Lugsden.md"},
		{"8 - Notes/Holding.md", "Sessions/Lugsden", "8 - Notes/Sessions/Lugsden.md"},
		{"CLAUDE.md", "Sessions/Lugsden", "8 - Notes/Sessions/Lugsden.md"},
		{"CLAUDE.md", "5 - Factions/Architects", "5 - Factions/Architects.md"},
		{"CLAUDE.md", "05 - Factions & Religions/Architects", ""},
		// The note itself, a note in a dot-folder, a note that is not there.
		{"CLAUDE.md", "", "CLAUDE.md"},
		{"CLAUDE.md", "README", ""},
		{"CLAUDE.md", "No such note", ""},
	}
	for _, tt := range tests {
		got, ok := v.Resolve(at(tt.from), tt.target)
		want := ""
		if tt.want != "" {
			want = at(tt.want)
		}
		if got != want || ok != (want != "") {
			t.Errorf("Resolve(from %q, %q) = %q, %v; want %q", tt.from, tt.target, got, ok, want)
		}
	}
}

func TestResolveFindsANoteMadeSince(t *testing.T) {
	v := newVault(t, "{}", "A.md")
	p := filepath.Join(v.Root, "Later.md")
	if _, ok := v.Resolve(filepath.Join(v.Root, "A.md"), "Later"); ok {
		t.Fatal("a note that is not there resolved")
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	v.walked = time.Now().Add(-2 * rewalk)
	v.mu.Unlock()
	if got, ok := v.Resolve(filepath.Join(v.Root, "A.md"), "Later"); !ok || got != p {
		t.Fatalf("Resolve after the note was made: %q, %v", got, ok)
	}
}

func TestSplitLink(t *testing.T) {
	tests := []struct{ href, target, anchor string }{
		{"Note", "Note", ""},
		{"Lugsden#5. Eastpark", "Lugsden", "5. Eastpark"},
		{"#Ayda", "", "Ayda"},
		{"Shezari#^1df667", "Shezari", "^1df667"},
		{" Note # Heading ", "Note", "Heading"},
	}
	for _, tt := range tests {
		if target, anchor := SplitLink(tt.href); target != tt.target || anchor != tt.anchor {
			t.Errorf("SplitLink(%q) = %q, %q", tt.href, target, anchor)
		}
	}
}

func TestNewNotePath(t *testing.T) {
	from := "8 - Notes/Holding.md"
	tests := []struct{ settings, name, want string }{
		{`{}`, "New note", "New note.md"},
		{`{"newFileLocation":"current"}`, "New note", "8 - Notes/New note.md"},
		{`{"newFileLocation":"folder","newFileFolderPath":"Z - Config/Inbox"}`, "New note", "Z - Config/Inbox/New note.md"},
		{`{"newFileLocation":"current"}`, "2 - Plot/New note", "2 - Plot/New note.md"},
		{`not json`, "New note.md", "New note.md"},
	}
	for _, tt := range tests {
		v := newVault(t, tt.settings, hard...)
		got := v.NewNotePath(filepath.Join(v.Root, filepath.FromSlash(from)), tt.name)
		if want := filepath.Join(v.Root, filepath.FromSlash(tt.want)); got != want {
			t.Errorf("%s: NewNotePath(%q) = %q, want %q", tt.settings, tt.name, got, want)
		}
	}
	if v := newVault(t, `{"alwaysUpdateLinks":true,"attachmentFolderPath":"9 - Attachments"}`); !v.Settings.AlwaysUpdateLinks ||
		v.Settings.AttachmentFolderPath != "9 - Attachments" {
		t.Errorf("settings: %+v", v.Settings)
	}
}

func TestLinkTo(t *testing.T) {
	v := newVault(t, "{}", hard...)
	for rel, want := range map[string]string{
		"4 - Characters/Eye of Felix.md": "Eye of Felix",
		"1 - World/Lugsden.md":           "1 - World/Lugsden",
		"8 - Notes/Sessions/Lugsden.md":  "8 - Notes/Sessions/Lugsden",
		"8 - Notes/Holding.md":           "8 - Notes/Holding",
		"9 - Attachments/map.png":        "map.png",
		"2 - Plot/Not made yet.md":       "Not made yet",
	} {
		if got := v.LinkTo(filepath.Join(v.Root, filepath.FromSlash(rel))); got != want {
			t.Errorf("LinkTo(%q) = %q, want %q", rel, got, want)
		}
	}
	// Each link leads back to its file.
	for _, rel := range hard[:14] {
		p := filepath.Join(v.Root, filepath.FromSlash(rel))
		if got, ok := v.Resolve(filepath.Join(v.Root, "CLAUDE.md"), v.LinkTo(p)); !ok || got != p {
			t.Errorf("the link %q to %q resolves to %q", v.LinkTo(p), rel, got)
		}
	}
}

func TestSearch(t *testing.T) {
	v := newVault(t, "{}", hard...)
	names := func(query string, all bool) []string {
		var out []string
		for _, n := range v.Search(query, 4, all) {
			out = append(out, n.Name)
		}
		return out
	}
	equal := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	tests := []struct {
		query string
		all   bool
		want  []string
	}{
		{"lugsden", false, []string{"Lugsden", "Lugsden"}},
		{"hol", false, []string{"Holding", "HOLDING"}},
		{"felix", false, []string{"Eye of Felix"}},
		{"ladies", false, []string{"Lords & Ladies"}},
		{"eyfx", false, []string{"Eye of Felix"}},
		{"map", false, nil},
		{"map", true, []string{"map.png", "Citadel Cruor DM Map.jpg"}},
		{"zzz", true, nil},
	}
	for _, tt := range tests {
		if got := names(tt.query, tt.all); !equal(got, tt.want) {
			t.Errorf("Search(%q, all %v) = %q, want %q", tt.query, tt.all, got, tt.want)
		}
	}
	if got := v.Search("", 3, false); len(got) != 3 {
		t.Errorf("an empty query returned %d notes, want 3", len(got))
	}
	if got := v.Search("architects", 1, false); len(got) != 1 || got[0].Folder != "5 - Factions" ||
		got[0].Path != filepath.Join(v.Root, "5 - Factions", "Architects.md") {
		t.Errorf("Search(architects) = %+v", got)
	}
}
