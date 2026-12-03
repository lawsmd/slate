package slate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestPictures shows the pictures a document names: the host is asked for
// each file once, and a remote image is not asked for.
func TestPictures(t *testing.T) {
	browserTest(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var asked []string
	ed, err := New(Options{
		Markdown: "![[pic.png]]\n\ntext ![[pic.png|20]] and ![alt](sub/other%20pic.png) and ![[Note]]\n\n" +
			"![far](https://example.com/far.png) ![[gone.png]]\n\nend\n",
		Target: "obsidian",
		Cols:   60, Rows: 20, CellWidth: 10, CellHeight: 20,
		Assets: func(_ context.Context, name string, maxWidth int) (string, []byte, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, fmt.Sprintf("%s@%d", name, maxWidth))
			if name == "gone.png" {
				return "", nil, errors.New("no such file")
			}
			return "image/png", buf.Bytes(), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()
	ed.Key(Key{Name: "End", Mod: Ctrl}) // the cursor is in no embed

	type shown struct {
		Natural int    `json:"natural"`
		Width   string `json:"width"`
	}
	var got []shown
	for range 60 {
		got, err = get[[]shown](ctx, ed, `(() => [...document.querySelectorAll("img.sl-picture")].map((el) => ({ natural: el.naturalWidth, width: el.style.width })))`)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 3 && got[2].Natural == 40 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(got) != 3 || got[0].Natural != 40 || got[1].Width != "20px" || got[0].Width != "" {
		t.Fatalf("the pictures shown: %+v", got)
	}
	mu.Lock()
	names := "|" + strings.Join(asked, "|")
	mu.Unlock()
	// The file asked for at a set width is asked for once, at the wider of its uses.
	for _, want := range []string{"|pic.png@", "|sub/other pic.png@", "|gone.png@"} {
		if strings.Count(names, want) != 1 {
			t.Errorf("the host was asked for %q, want %q once", names, want)
		}
	}
	if strings.Contains(names, "far.png") || strings.Contains(names, "Note") {
		t.Errorf("the host was asked for %q", names)
	}
	// With the cursor off it, an embed's text gives way to its picture.
	text, err := get[string](ctx, ed, `(() => document.querySelector(".cm-content").innerText)`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "[[pic.png") || !strings.Contains(text, "gone.png") {
		t.Errorf("the text reads %q", text)
	}
	if md, err := ed.Markdown(ctx); err != nil || !strings.HasPrefix(md, "![[pic.png]]\n\ntext ![[pic.png|20]]") || ed.Modified() {
		t.Errorf("the pictures changed the document: %q, modified %v, %v", md[:min(len(md), 40)], ed.Modified(), err)
	}
}
