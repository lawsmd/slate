package obsidian

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// wikiBody matches a wiki link and captures the text between its brackets.
var wikiBody = regexp.MustCompile(`\[\[([^\[\]\n]+)\]\]`)

// fence matches the line that opens or closes a fenced code block.
var fence = regexp.MustCompile("^ {0,3}(```+|~~~+)")

// eachLink calls fn with the byte range of the target of each wiki link in
// text: what stands before any "#" and "|". It passes over fenced code and
// code spans, where Obsidian reads no links. A link into its own note, such
// as "[[#Heading]]", has no target and is left out.
func eachLink(text []byte, fn func(from, to int)) {
	open := "" // the fence of the code block the line is in
	for at := 0; at < len(text); {
		end := bytes.IndexByte(text[at:], '\n')
		if end < 0 {
			end = len(text) - at
		}
		line := text[at : at+end]
		if m := fence.FindSubmatch(line); m != nil {
			mark := string(m[1])
			switch {
			case open == "":
				open = mark
			case mark[0] == open[0] && len(mark) >= len(open):
				open = ""
			}
		} else if open == "" {
			code := codeSpans(line)
			for _, m := range wikiBody.FindAllSubmatchIndex(line, -1) {
				if code.holds(m[0]) {
					continue
				}
				body := line[m[2]:m[3]]
				left := len(body)
				if bar := bytes.IndexByte(body, '|'); bar >= 0 {
					left = bar
					if bar > 0 && body[bar-1] == '\\' {
						left-- // in a table the divider is written "\|"
					}
				}
				if hash := bytes.IndexByte(body[:left], '#'); hash >= 0 {
					left = hash
				}
				if len(bytes.TrimSpace(body[:left])) > 0 {
					fn(at+m[2], at+m[2]+left)
				}
			}
		}
		at += end + 1
	}
}

// spans are byte ranges of a line.
type spans [][2]int

func (s spans) holds(i int) bool {
	for _, r := range s {
		if i >= r[0] && i < r[1] {
			return true
		}
	}
	return false
}

// codeSpans returns the code spans of a line: the text between two runs of
// the same number of backticks.
func codeSpans(line []byte) spans {
	var out spans
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		n := 1
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		closed := -1
		for j := i + n; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			m := 1
			for j+m < len(line) && line[j+m] == '`' {
				m++
			}
			if m == n {
				closed = j
				break
			}
			j += m
		}
		if closed < 0 {
			i += n
			continue
		}
		out = append(out, [2]int{i, closed + n})
		i = closed + n
	}
	return out
}

// retarget rewrites the links in text whose target, trimmed, is a key of
// targets, and returns the new text and how many links it changed. The
// spaces round a target, and everything else, stay as they are.
func retarget(text []byte, targets map[string]string) ([]byte, int) {
	var out []byte
	last, n := 0, 0
	eachLink(text, func(from, to int) {
		written := text[from:to]
		core := bytes.TrimSpace(written)
		next, ok := targets[string(core)]
		if !ok {
			return
		}
		start := from + bytes.Index(written, core)
		out = append(out, text[last:start]...)
		out = append(out, next...)
		last = start + len(core)
		n++
	})
	if n == 0 {
		return text, 0
	}
	return append(out, text[last:]...), n
}

// Relink is what a rename changes in one note: the links in it that named
// the renamed file.
type Relink struct {
	// Path is the note that holds the links.
	Path string
	// Targets maps each link target as the note writes it to what it
	// becomes. A link's alias and the place it names in the note stay.
	Targets map[string]string
	// Links is how many of the note's links change.
	Links int

	// The file as Rename read it. Both are zero for a note whose text the
	// caller gave.
	size     int64
	modified time.Time
}

// ErrChanged says a note changed on disk after Rename read it.
var ErrChanged = errors.New("the note changed on disk")

// Rename finds the links that named the file at old, which the caller has
// renamed to renamed, and says what each becomes: the shortest link to the
// file under its new name. It writes nothing. Rewrite changes a note on
// disk, and an editor that has a note open changes its own text.
//
// open holds the text of notes that are being edited, by path. Rename reads
// those in place of the files, which may be older.
func (v *Vault) Rename(old, renamed string, open map[string]string) ([]Relink, error) {
	if err := v.Refresh(); err != nil {
		return nil, err
	}
	oldRel, newRel := v.rel(old), v.rel(renamed)
	if oldRel == "" || newRel == "" {
		return nil, fmt.Errorf("%s is not in the vault", filepath.Base(old))
	}
	// The vault as it was before the rename, to find what the links named.
	v.mu.Lock()
	now := append([]file(nil), v.files...)
	v.mu.Unlock()
	before := &Vault{Root: v.Root}
	for _, f := range now {
		if key(f.rel) != key(newRel) && key(f.rel) != key(oldRel) {
			before.files = append(before.files, f)
		}
	}
	before.files = append(before.files, file{rel: oldRel})
	before.index()

	edited := map[string]string{}
	for p, text := range open {
		if rel := v.rel(p); rel != "" {
			edited[key(rel)] = text
		}
	}
	to := v.LinkTo(renamed)
	var out []Relink
	for _, f := range now {
		if !strings.EqualFold(path.Ext(f.rel), noteExt) {
			continue
		}
		r := Relink{Path: v.abs(f.rel), Targets: map[string]string{}}
		var text []byte
		if s, ok := edited[key(f.rel)]; ok {
			text = []byte(s)
		} else {
			info, err := os.Stat(r.Path)
			if err != nil {
				continue
			}
			if text, err = os.ReadFile(r.Path); err != nil {
				continue
			}
			r.size, r.modified = info.Size(), info.ModTime()
		}
		// The renamed note's own links were written where it used to be.
		from := r.Path
		if key(f.rel) == key(newRel) {
			from = before.abs(oldRel)
		}
		eachLink(text, func(a, b int) {
			target := string(bytes.TrimSpace(text[a:b]))
			named, ok := before.resolve(from, strings.ReplaceAll(target, "\\", "/"))
			if !ok || key(before.rel(named)) != key(oldRel) {
				return
			}
			next := to
			if IsNote(target) && IsNote(renamed) {
				next += noteExt // the link was written with the extension
			}
			if next != target {
				r.Targets[target] = next
				r.Links++
			}
		})
		if r.Links > 0 {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// Rewrite changes the links in the note on disk as r says. Every other byte
// of the file stays, its line endings among them. Rewrite returns
// ErrChanged, and writes nothing, for a note that changed since Rename
// read it.
func (v *Vault) Rewrite(r Relink) error {
	info, err := os.Stat(r.Path)
	if err != nil {
		return err
	}
	if info.Size() != r.size || !info.ModTime().Equal(r.modified) {
		return ErrChanged
	}
	text, err := os.ReadFile(r.Path)
	if err != nil {
		return err
	}
	next, n := retarget(text, r.Targets)
	if n == 0 {
		return nil
	}
	// The new text goes to a file beside the note, which then takes the
	// note's place, so that a failure part way leaves the note whole.
	tmp, err := os.CreateTemp(filepath.Dir(r.Path), ".slate-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(next)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), info.Mode().Perm())
	}
	if err == nil {
		err = os.Rename(tmp.Name(), r.Path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
