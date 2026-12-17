package slate

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lawsmd/slate/clipboard"
)

// TestPasteImage pastes an image, types at once after it, and exports: the
// keys and the export wait for the image.
func TestPasteImage(t *testing.T) {
	browserTest(t)
	defer func(f func(context.Context) (string, []byte, error)) { readImage = f }(readImage)
	readImage = func(context.Context) (string, []byte, error) {
		time.Sleep(50 * time.Millisecond)
		return "image/png", []byte("pixels"), nil
	}
	var kept string
	ed, err := New(Options{
		Markdown: "above", Target: "jira", Cols: 40, Rows: 10,
		StoreImage: func(_ context.Context, mime string, data []byte) (string, error) {
			kept = mime + " " + string(data)
			return "shot 1.png", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ed.Key(Key{Name: "End", Mod: Ctrl})
	ed.PasteImage()
	ed.Key(Key{Name: "x", Text: "x"})
	out, err := ed.Export(ctx, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if md, err := ed.Markdown(ctx); err != nil || md != "above\n![](shot%201.png)\nx" || kept != "image/png pixels" {
		t.Errorf("the document is %q, the host kept %q, %v", md, kept, err)
	}
	if !json.Valid([]byte(out.Body)) || !strings.Contains(out.Body, `"id":"shot 1.png"`) {
		t.Errorf("the export: %s", out.Body)
	}

	// What goes wrong is reported, and the document stays.
	readImage = func(context.Context) (string, []byte, error) { return "", nil, clipboard.ErrNoImage }
	ed.PasteImage()
	if failed := awaitEvent[Failed](t, ed); failed.Op != "PasteImage" || !errors.Is(failed.Err, clipboard.ErrNoImage) {
		t.Errorf("reported %+v", failed)
	}
}
