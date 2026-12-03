package slate

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestFollow clicks links in an Obsidian note: the editor reports each one
// and leaves the cursor where it was. Reveal then goes to the place a link
// names.
func TestFollow(t *testing.T) {
	browserTest(t)
	doc := "Go to [[Eye of Felix]] or [[Lugsden#5. Eastpark|Eastpark]].\n\n" +
		"A [site](https://example.com) and ![[map.png]].\n\n" +
		"| who | what |\n| --- | --- |\n| [[Skudiferous the Sensational\\|Skud]] | bard |\n\n" +
		strings.Repeat("filler\n\n", 30) +
		"## 5. Eastpark\n\nA block of text ^b1\n\n" +
		strings.Repeat("more\n\n", 30)
	ed, err := New(Options{
		Markdown: doc, Target: "obsidian", Follow: true,
		Cols: 60, Rows: 20, CellWidth: 10, CellHeight: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()
	ctx := context.Background()

	// The text each link shows, and the middle of its box.
	type drawn struct {
		Text string  `json:"text"`
		X    float64 `json:"x"`
		Y    float64 `json:"y"`
	}
	links, err := get[[]drawn](ctx, ed, `(() => [...document.querySelectorAll(".sl-link")].map((el) => {
		const r = el.getClientRects()[0];
		return { text: el.textContent, x: r.left + r.width / 2, y: r.top + r.height / 2 };
	}))`)
	if err != nil {
		t.Fatal(err)
	}
	var shown []string
	for _, l := range links {
		shown = append(shown, l.Text)
	}
	if got, want := strings.Join(shown, "|"), "Eye of Felix|Eastpark|site|map.png|Skud"; got != want {
		t.Fatalf("the links show %q, want %q", got, want)
	}

	followed := func(wait time.Duration) (Followed, bool) {
		deadline := time.After(wait)
		for {
			select {
			case ev := <-ed.Events():
				if f, ok := ev.(Followed); ok {
					return f, true
				}
			case <-deadline:
				return Followed{}, false
			}
		}
	}
	want := []Followed{
		{Href: "Eye of Felix", Wiki: true},
		{Href: "Lugsden#5. Eastpark", Wiki: true},
		{Href: "https://example.com"},
		{Href: "map.png", Wiki: true, Embed: true},
		{Href: "Skudiferous the Sensational", Wiki: true},
	}
	for i, l := range links {
		col, row := int(l.X)/10, int(l.Y)/20
		ed.Mouse(Mouse{Col: col, Row: row, Button: LeftButton, Action: Press})
		ed.Mouse(Mouse{Col: col, Row: row, Button: LeftButton, Action: Release})
		got, ok := followed(5 * time.Second)
		if !ok || got != want[i] {
			t.Fatalf("a click on %q reported %+v (%v), want %+v", l.Text, got, ok, want[i])
		}
	}
	// head finds the cursor: it types a mark, reads where it went and takes it back.
	head := func() int {
		ed.Key(Key{Name: "¤"})
		md, err := ed.Markdown(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ed.Key(Key{Name: "z", Mod: Ctrl})
		return strings.Index(md, "¤")
	}
	if got := head(); got != 0 {
		t.Fatalf("the clicks moved the cursor to %d", got)
	}

	// alt+enter follows the link the cursor is in.
	for range len("Go to [[Ey") {
		ed.Key(Key{Name: "ArrowRight"})
	}
	ed.Key(Key{Name: "Enter", Mod: Alt})
	if got, ok := followed(5 * time.Second); !ok || got != want[0] {
		t.Fatalf("alt+enter reported %+v (%v)", got, ok)
	}
	if md, _ := ed.Markdown(ctx); md != doc {
		t.Fatal("following a link changed the text")
	}

	// Reveal finds a heading whatever its case, and a block by its name.
	for anchor, at := range map[string]string{"5. eastpark": "## 5. Eastpark", "^b1": "A block of text ^b1"} {
		found, err := ed.Reveal(ctx, anchor)
		if err != nil || !found {
			t.Fatalf("Reveal(%q): %v, %v", anchor, found, err)
		}
		if got, want := head(), strings.Index(doc, at); got != want {
			t.Fatalf("Reveal(%q) put the cursor at %d, want %d", anchor, got, want)
		}
	}
	if found, err := ed.Reveal(ctx, "No such heading"); err != nil || found {
		t.Fatalf("Reveal of a missing heading: %v, %v", found, err)
	}
	top, err := get[float64](ctx, ed, `(() => document.querySelector(".cm-scroller").scrollTop)`)
	if err != nil || top < 100 {
		t.Fatalf("Reveal did not scroll: %v, %v", top, err)
	}

	// Without Follow a click only places the cursor.
	plain, err := New(Options{Markdown: "[[Note]] text\n", Target: "obsidian", Cols: 40, Rows: 6, CellWidth: 10, CellHeight: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	plain.Mouse(Mouse{Col: 2, Row: 0, Button: LeftButton, Action: Press})
	plain.Mouse(Mouse{Col: 2, Row: 0, Button: LeftButton, Action: Release})
	if _, err := plain.Markdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-plain.Events():
		t.Fatalf("an editor that does not follow reported %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}
}
