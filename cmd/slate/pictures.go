package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lawsmd/slate/internal/picture"
)

// picturesBeside reads the pictures a document names by a path relative to
// its own folder.
func picturesBeside(doc string) func(context.Context, string, int) (string, []byte, error) {
	dir := filepath.Dir(doc)
	return func(_ context.Context, name string, maxWidth int) (string, []byte, error) {
		rel := filepath.FromSlash(name)
		if !filepath.IsLocal(rel) {
			return "", nil, fmt.Errorf("%q is not a path inside the document's folder", name)
		}
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			return "", nil, err
		}
		return picture.Fit(raw, maxWidth)
	}
}
