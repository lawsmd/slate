// Package textfile reads and writes the files slate edits: Markdown and
// plain text in UTF-8. The editor works in LF line ends and without a
// byte-order mark, and a file gets back the ones it had.
package textfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// bom is the byte-order mark some programs put at the start of a UTF-8 file.
var bom = []byte("\xef\xbb\xbf")

// File is what a file had that the editor's text does not hold.
type File struct {
	Path string
	CRLF bool // the file used CRLF line ends
	BOM  bool // the file started with a byte-order mark
}

// Target returns the target a file is edited with, chosen by the file's
// extension: "markdown" or "text". ok is false for a file slate does not open.
func Target(path string) (target string, ok bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "markdown", true
	case ".txt":
		return "text", true
	}
	return "", false
}

// Title returns a file's name without its extension, which is the title
// shown above its text.
func Title(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// Decode returns a file's bytes as the editor's text, with what Encode needs
// to write them back. It refuses bytes that are not UTF-8: the editor would
// replace each one it cannot read, and a save would write the replacements
// over the file.
func Decode(data []byte) (text string, crlf, marked bool, err error) {
	marked = bytes.HasPrefix(data, bom)
	data = bytes.TrimPrefix(data, bom)
	if !utf8.Valid(data) {
		return "", false, false, errors.New("not UTF-8 text")
	}
	crlf = bytes.Contains(data, []byte("\r\n"))
	return strings.ReplaceAll(string(data), "\r\n", "\n"), crlf, marked, nil
}

// Encode returns the bytes of a file for the editor's text.
func Encode(text string, crlf, marked bool) []byte {
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if marked {
		return append(bytes.Clone(bom), text...)
	}
	return []byte(text)
}

// Load reads the file at path. A file that does not exist is an empty text
// and no error: the first Save makes it.
func Load(path string) (File, string, error) {
	f := File{Path: path}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return f, "", err
	}
	text, crlf, marked, err := Decode(data)
	if err != nil {
		return f, "", fmt.Errorf("%s: %w; slate would damage it on save", filepath.Base(path), err)
	}
	f.CRLF, f.BOM = crlf, marked
	return f, text, nil
}

// Save writes text to the file, and makes the file's folder if it is not
// there.
func (f File) Save(text string) error {
	data := Encode(text, f.CRLF, f.BOM)
	err := os.WriteFile(f.Path, data, 0o644)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(f.Path), 0o755); err == nil {
			err = os.WriteFile(f.Path, data, 0o644)
		}
	}
	return err
}

// Renamed returns the path a file has when its title becomes name: the same
// folder and extension. It refuses a name that a file cannot have and a name
// another file has.
func Renamed(path, name string) (string, error) {
	if strings.ContainsAny(name, `\/:*?"<>|`) {
		return "", errors.New(`a file name cannot hold \ / : * ? " < > |`)
	}
	if name == "" || strings.Trim(name, ". ") != name {
		// Windows drops a dot or a space at either end of a name.
		return "", errors.New("a file name cannot start or end with a dot or a space")
	}
	to := filepath.Join(filepath.Dir(path), name+filepath.Ext(path))
	there, err := os.Lstat(to)
	if err != nil {
		return to, nil
	}
	// A change of case alone finds the file itself on Windows.
	if here, err := os.Lstat(path); err == nil && os.SameFile(here, there) {
		return to, nil
	}
	return "", fmt.Errorf("%s already exists", filepath.Base(to))
}

// Rename gives the file at path the title name and returns its new path. A
// file that was never saved has nothing to rename, which is no error.
func Rename(path, name string) (string, error) {
	to, err := Renamed(path, name)
	if err != nil {
		return "", err
	}
	if err := os.Rename(path, to); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return to, nil
}
