package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPicturesBeside(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "notes")
	if err := os.MkdirAll(filepath.Join(dir, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "img", "map.png"), filepath.Join(root, "outside.png")} {
		if err := os.WriteFile(path, pic.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	get := picturesBeside(filepath.Join(dir, "doc.md"))
	mime, data, err := get(context.Background(), "img/map.png", 300)
	if err != nil || mime != "image/png" || !bytes.Equal(data, pic.Bytes()) {
		t.Errorf("img/map.png: got %q, %d bytes, %v", mime, len(data), err)
	}
	for _, name := range []string{"missing.png", "../outside.png", filepath.ToSlash(filepath.Join(root, "outside.png"))} {
		if _, _, err := get(context.Background(), name, 300); err == nil {
			t.Errorf("%s: read, want an error", name)
		}
	}
}
