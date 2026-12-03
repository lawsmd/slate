// Package obsidian reads an Obsidian vault as Obsidian does: it finds the
// vault a note belongs to, resolves a wiki link to a file, names the file of
// a new note, and searches note names. It draws nothing and edits no note
// except in Rename.
//
// A vault is a folder that holds a ".obsidian" folder. Paths given to and
// returned by a Vault are absolute.
package obsidian

import (
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// configDir is the folder that marks a vault and holds Obsidian's settings.
const configDir = ".obsidian"

// noteExt is the extension of a note. A link to a note leaves it out.
const noteExt = ".md"

// Settings are the vault settings in .obsidian/app.json that decide how
// links and new notes behave. A missing file or key is Obsidian's default.
type Settings struct {
	// AlwaysUpdateLinks says a rename rewrites the links to the note without
	// asking.
	AlwaysUpdateLinks bool `json:"alwaysUpdateLinks"`
	// NewFileLocation is where a new note goes: "root" (the default),
	// "current" for the folder of the note being read, or "folder" for
	// NewFileFolderPath.
	NewFileLocation   string `json:"newFileLocation"`
	NewFileFolderPath string `json:"newFileFolderPath"`
	// AttachmentFolderPath is where Obsidian puts pasted files.
	AttachmentFolderPath string `json:"attachmentFolderPath"`
}

// Vault is an Obsidian vault on disk.
type Vault struct {
	// Root is the vault's folder.
	Root string
	// Settings are read once, by Open.
	Settings Settings

	mu     sync.Mutex
	files  []file           // every file outside dot-folders
	byPath map[string]int   // key of the path from the root, with and without .md
	byName map[string][]int // key of the file name, with and without .md
	walked time.Time
}

// file is one file of the vault.
type file struct {
	rel      string // the path from the root, with forward slashes
	modified time.Time
}

// rewalk is the least time between two walks made because a lookup missed.
const rewalk = time.Second

// Find returns the vault that holds path, which may be a file or a folder
// that does not exist yet.
func Find(p string) (root string, ok bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	for dir := abs; ; {
		if info, err := os.Stat(filepath.Join(dir, configDir)); err == nil && info.IsDir() {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// Open reads the vault at root: its settings and the names of its files.
func Open(root string) (*Vault, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	v := &Vault{Root: abs}
	if data, err := os.ReadFile(filepath.Join(abs, configDir, "app.json")); err == nil {
		json.Unmarshal(data, &v.Settings) // a file Obsidian cannot read is its defaults too
	}
	if err := v.Refresh(); err != nil {
		return nil, err
	}
	return v, nil
}

// key is how names compare: without regard to case, as Obsidian compares.
func key(s string) string { return strings.ToLower(s) }

// Refresh reads the names of the vault's files again. A Vault does so on
// its own when a lookup misses, so a caller needs it only after it made or
// renamed a file itself.
func (v *Vault) Refresh() error {
	var files []file
	err := filepath.WalkDir(v.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == v.Root {
				return err
			}
			return nil // a folder that cannot be read holds no notes for us
		}
		if d.IsDir() {
			if p != v.Root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(v.Root, p)
		if err != nil {
			return nil
		}
		f := file{rel: filepath.ToSlash(rel)}
		if info, err := d.Info(); err == nil {
			f.modified = info.ModTime()
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return err
	}
	fresh := &Vault{files: files}
	fresh.index()
	v.mu.Lock()
	v.files, v.byPath, v.byName, v.walked = fresh.files, fresh.byPath, fresh.byName, time.Now()
	v.mu.Unlock()
	return nil
}

// index sorts the vault's files and builds the maps that find them by path
// and by name.
func (v *Vault) index() {
	files := v.files
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	byPath, byName := map[string]int{}, map[string][]int{}
	for i, f := range files {
		byPath[key(f.rel)] = i
		name := path.Base(f.rel)
		byName[key(name)] = append(byName[key(name)], i)
		if strings.EqualFold(path.Ext(name), noteExt) {
			// A note wins over a file that has the note's name with no extension.
			byPath[key(f.rel[:len(f.rel)-len(noteExt)])] = i
			bare := key(name[:len(name)-len(noteExt)])
			byName[bare] = append(byName[bare], i)
		}
	}
	v.byPath, v.byName = byPath, byName
}

// SplitLink splits what a wiki link names into the note or file and the
// place in it: "Note#Heading" is "Note" and "Heading". The anchor of a block
// keeps its "^".
func SplitLink(href string) (target, anchor string) {
	target, anchor, _ = strings.Cut(href, "#")
	return strings.TrimSpace(target), strings.TrimSpace(anchor)
}

// IsNote reports whether path names a note, by its extension.
func IsNote(p string) bool { return strings.EqualFold(filepath.Ext(p), noteExt) }

// rel returns p as a path from the root with forward slashes, or "" for a
// path outside the vault.
func (v *Vault) rel(p string) string {
	r, err := filepath.Rel(v.Root, p)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(r)
}

func (v *Vault) abs(rel string) string { return filepath.Join(v.Root, filepath.FromSlash(rel)) }

// Resolve returns the file a wiki link names, as Obsidian finds it. from is
// the note that holds the link. target is the link's text before any "#"
// and "|". An empty target is the note itself.
//
// A target with folders in it is tried as a path from the vault's root, then
// from the folder of from. Otherwise, and after those, every file whose path
// ends in the target counts, and among several the choice falls on the one
// written in the same case, then the one in the folder of from, then the one
// nearest the root. A target with no such file is tried again as a note,
// with ".md" added.
func (v *Vault) Resolve(from, target string) (string, bool) {
	target = strings.TrimSpace(strings.ReplaceAll(target, "\\", "/"))
	if target == "" {
		return from, from != ""
	}
	if p, ok := v.resolve(from, target); ok {
		return p, true
	}
	// The note may be newer than the last walk.
	v.mu.Lock()
	stale := time.Since(v.walked) > rewalk
	v.mu.Unlock()
	if stale && v.Refresh() == nil {
		return v.resolve(from, target)
	}
	return "", false
}

func (v *Vault) resolve(from, target string) (string, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	fromDir := "."
	if r := v.rel(from); r != "" {
		fromDir = path.Dir(r)
	}
	clean := path.Clean(strings.TrimPrefix(target, "/"))
	if strings.Contains(target, "/") {
		for _, p := range []string{clean, path.Join(fromDir, target)} {
			if i, ok := v.byPath[key(p)]; ok {
				return v.abs(v.files[i].rel), true
			}
		}
	}
	// Every file whose path ends in the target.
	var found []int
	for _, i := range v.byName[key(path.Base(clean))] {
		rel := v.files[i].rel
		bare := strings.TrimSuffix(rel, path.Ext(rel))
		for _, p := range []string{rel, bare} {
			if k, t := key(p), key(clean); k == t || strings.HasSuffix(k, "/"+t) {
				found = append(found, i)
				break
			}
		}
	}
	if len(found) == 0 {
		return "", false
	}
	// A note wins over a file that has the note's name as its whole name.
	rank := func(i int) [4]int {
		rel := v.files[i].rel
		var r [4]int
		if !strings.HasSuffix(rel, clean) && !strings.HasSuffix(strings.TrimSuffix(rel, path.Ext(rel)), clean) {
			r[0] = 1 // written in another case
		}
		if !strings.EqualFold(path.Ext(rel), noteExt) && !strings.EqualFold(path.Base(rel), path.Base(clean)) {
			r[1] = 1
		}
		if path.Dir(rel) != fromDir {
			r[2] = 1
		}
		r[3] = strings.Count(rel, "/")
		return r
	}
	best := found[0]
	for _, i := range found[1:] {
		a, b := rank(i), rank(best)
		for n := range a {
			if a[n] != b[n] {
				if a[n] < b[n] {
					best = i
				}
				break
			}
		}
	}
	return v.abs(v.files[best].rel), true
}

// NewNotePath returns the file for a note that a link names and the vault
// does not have. from is the note that holds the link. A name with folders
// in it is a path from the root. Otherwise the vault's setting decides.
func (v *Vault) NewNotePath(from, name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if !IsNote(name) {
		name += noteExt
	}
	if strings.Contains(name, "/") {
		return v.abs(path.Clean(strings.TrimPrefix(name, "/")))
	}
	switch v.Settings.NewFileLocation {
	case "current":
		if r := v.rel(from); r != "" {
			return filepath.Join(filepath.Dir(from), name)
		}
	case "folder":
		if dir := strings.Trim(v.Settings.NewFileFolderPath, "/"); dir != "" {
			return v.abs(path.Join(dir, name))
		}
	}
	return v.abs(name)
}

// LinkTo returns the shortest text that links to the file at path: its name
// alone when no other file shares it, and its path from the root otherwise.
// A note's ".md" is left out.
func (v *Vault) LinkTo(p string) string {
	rel := v.rel(p)
	if rel == "" {
		rel = filepath.ToSlash(filepath.Base(p))
	}
	if IsNote(rel) {
		rel = rel[:len(rel)-len(noteExt)]
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.byName[key(path.Base(rel))]) > 1 {
		return rel
	}
	return path.Base(rel)
}

// Note is a file of the vault as a search returns it.
type Note struct {
	// Name is the file's name, without ".md" for a note.
	Name string
	// Folder is the file's folder as a path from the root, "" at the root.
	Folder string
	// Path is the absolute path.
	Path string
}

// Search returns the notes whose name matches query, best first, at most
// limit of them. With all set, files that are not notes count too. A name
// matches when it holds the query's letters in order; a name that starts
// with the query, or holds it whole, comes before one that only does that.
// An empty query returns the notes changed last.
func (v *Vault) Search(query string, limit int, all bool) []Note {
	query = key(strings.TrimSpace(query))
	type hit struct {
		i, score int
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	var hits []hit
	for i, f := range v.files {
		note := strings.EqualFold(path.Ext(f.rel), noteExt)
		if !note && !all {
			continue
		}
		name := path.Base(f.rel)
		if note {
			name = name[:len(name)-len(noteExt)]
		}
		if s, ok := match(key(name), query); ok {
			hits = append(hits, hit{i, s})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool {
		fa, fb := v.files[hits[a].i], v.files[hits[b].i]
		if query == "" {
			return fa.modified.After(fb.modified)
		}
		if hits[a].score != hits[b].score {
			return hits[a].score < hits[b].score
		}
		if la, lb := len(path.Base(fa.rel)), len(path.Base(fb.rel)); la != lb {
			return la < lb
		}
		return fa.rel < fb.rel
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Note, len(hits))
	for n, h := range hits {
		rel := v.files[h.i].rel
		name, folder := path.Base(rel), path.Dir(rel)
		if strings.EqualFold(path.Ext(name), noteExt) {
			name = name[:len(name)-len(noteExt)]
		}
		if folder == "." {
			folder = ""
		}
		out[n] = Note{Name: name, Folder: folder, Path: v.abs(rel)}
	}
	return out
}

// match scores how well a name answers a query, both already lower-cased.
// A lower score is a better answer.
func match(name, query string) (score int, ok bool) {
	switch {
	case query == "":
		return 0, true
	case name == query:
		return 0, true
	case strings.HasPrefix(name, query):
		return 1, true
	}
	if i := strings.Index(name, query); i >= 0 {
		if i > 0 && strings.ContainsRune(" -_.,(/", rune(name[i-1])) {
			return 2, true // at the start of a word
		}
		return 3, true
	}
	// The query's letters in order, with others between them.
	at, gaps := 0, 0
	for _, r := range query {
		i := strings.IndexRune(name[at:], r)
		if i < 0 {
			return 0, false
		}
		gaps += i
		at += i + len(string(r))
	}
	return 4 + gaps, true
}
