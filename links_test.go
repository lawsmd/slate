package slate

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLinks types a link's start and takes the host's choice, and checks
// that the editor marks the links the host says name nothing.
func TestLinks(t *testing.T) {
	browserTest(t)
	var mu sync.Mutex
	notes := map[string]bool{"Here": true}
	var asked []string
	ed, err := New(Options{
		Markdown: "See [[Here]] and [[Gone#Part|gone]].\n\n| a |\n| --- |\n| [[Lost\\|lost]] and [[Here]] |\n\n",
		Target:   "obsidian",
		Cols:     60, Rows: 14, CellWidth: 10, CellHeight: 20,
		Links: func(_ context.Context, query string, embed bool) ([]Link, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, query)
			if embed {
				return []Link{{Text: "map.png", Name: "map.png", Detail: "pictures"}}, nil
			}
			return []Link{{Text: "sub/Eye of Felix", Name: "Eye of Felix", Detail: "sub"}}, nil
		},
		Linked: func(target string) bool {
			mu.Lock()
			defer mu.Unlock()
			return notes[target]
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()

	// unresolved returns the text of the links drawn as naming nothing.
	unresolved := func(want string) {
		t.Helper()
		var got string
		for range 40 {
			texts, err := get[[]string](ctx, ed, `(() => [...document.querySelectorAll(".sl-unresolved")].map((el) => el.textContent))`)
			if err != nil {
				t.Fatal(err)
			}
			if got = strings.Join(texts, "|"); got == want {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("the links drawn as naming nothing are %q, want %q", got, want)
	}
	unresolved("gone|lost")

	// A note made since: the host asks the editor to look again.
	mu.Lock()
	notes["Gone"] = true
	mu.Unlock()
	ed.RefreshLinks()
	unresolved("lost")

	// The start of a link is completed from the host's search.
	for _, k := range []Key{{Name: "End", Mod: Ctrl}, {Name: "["}, {Name: "["}, {Name: "e"}, {Name: "y"}} {
		ed.Key(k)
	}
	time.Sleep(500 * time.Millisecond) // the completion list asks the host
	ed.Key(Key{Name: "Enter"})
	for _, k := range []Key{{Name: " "}, {Name: "!"}, {Name: "["}, {Name: "["}, {Name: "m"}} {
		ed.Key(k)
	}
	time.Sleep(500 * time.Millisecond)
	ed.Key(Key{Name: "Enter"})
	ed.Key(Key{Name: "."})
	md, err := ed.Markdown(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[[sub/Eye of Felix]] ![[map.png]]."; !strings.HasSuffix(md, want) {
		t.Fatalf("after two completions the document ends %q, want %q", md[max(len(md)-50, 0):], want)
	}
	mu.Lock()
	queries := strings.Join(asked, "|")
	mu.Unlock()
	if !strings.Contains(queries, "ey") || !strings.HasSuffix(queries, "m") {
		t.Errorf("the host was asked for %q", queries)
	}
	// The new links are asked about too.
	unresolved("lost|sub/Eye of Felix|map.png")
}
