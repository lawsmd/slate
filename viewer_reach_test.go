package slate

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// footerMail is a message laid out as a newsletter is: a table 600 pixels
// wide, a button a cell and more high, and under it a footer in small type
// whose lines stand closer than the rows of a terminal. Each line of the
// footer has one link, and the links of neighbouring lines stand in
// different columns.
var footerMail = func() string {
	var b strings.Builder
	b.WriteString(`<html><body style="margin:0;background:#eef1f5">
<table width="600" cellpadding="0" cellspacing="0" border="0" align="center" style="background:#ffffff">
<tr><td style="padding:24px;font:15px/22px Arial,sans-serif;color:#3b4252">
<p style="margin:0 0 14px 0">The regatta returns. Forty boats have entered so far.</p>
<a id="big" href="https://harbour.example/regatta/enter" style="display:inline-block;padding:12px 24px;background:#1d2b4f;color:#ffffff;text-decoration:none">Enter a boat</a>
</td></tr>
<tr><td style="padding:17px 24px;font:11px/15px Arial,sans-serif;color:#7b8494">
`)
	lines := []struct{ id, text string }{
		{"unsubscribe", "Unsubscribe"},
		{"preferences", "update your preferences"},
		{"privacy", "privacy policy"},
		{"browser", "view this letter in a browser"},
		{"terms", "terms of the club"},
		{"contact", "write to the harbour office"},
		{"archive", "earlier issues"},
		{"forward", "send it to a friend"},
	}
	for i, l := range lines {
		// The words before a link move it sideways, by more than a link
		// is wide from one line to the next.
		b.WriteString(strings.Repeat("harbour ", (i%4)*3))
		fmt.Fprintf(&b, `<a id="%s" href="https://harbour.example/%s" style="color:#7b8494">%s</a><br>`+"\n", l.id, l.id, l.text)
	}
	b.WriteString(`</td></tr></table></body></html>`)
	return b.String()
}()

// hoversSoon reports whether the viewer says the mouse is over the link to
// href before the wait is over.
func hoversSoon(v *Viewer, href string, wait time.Duration) bool {
	timeout := time.After(wait)
	for {
		select {
		case ev := <-v.Events():
			if h, ok := ev.(Hovered); ok && h.Href == href {
				return true
			}
		case <-timeout:
			return false
		}
	}
}

// followsSoon is hoversSoon for a click.
func followsSoon(v *Viewer, href string, wait time.Duration) bool {
	timeout := time.After(wait)
	for {
		select {
		case ev := <-v.Events():
			if f, ok := ev.(Followed); ok && f.Href == href {
				return true
			}
		case <-timeout:
			return false
		}
	}
}

// TestViewerReachesALinkSmallerThanACell points at the cell each link of a
// footer stands in. A terminal says which cell the mouse is in and no more,
// and the viewer puts the mouse at the middle of that cell: between two
// lines of small type, as often as not.
func TestViewerReachesALinkSmallerThanACell(t *testing.T) {
	browserTest(t)
	t.Run("as opened", func(t *testing.T) {
		v, err := NewViewer(ViewerOptions{Cols: 70, Rows: 30, CellWidth: 10, CellHeight: 20})
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		reachLinks(t, v, 10, 20, "footer")
	})
	// A terminal with larger text, learned of after the viewer has opened,
	// and a block narrower than the message, which is shrunk to fit it.
	t.Run("larger cells, shrunk", func(t *testing.T) {
		v, err := NewViewer(ViewerOptions{Cols: 50, Rows: 26, CellWidth: 10, CellHeight: 20})
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		v.SetCellSize(14, 28)
		v.SetTheme(Theme{FontSize: 21})
		reachLinks(t, v, 14, 28, "footer-large")
	})
}

// reachLinks shows footerMail in a viewer whose cells are cellW by cellH
// pixels, and points at and clicks the cell of each of its links.
func reachLinks(t *testing.T, v *Viewer, cellW, cellH int, shot string) {
	t.Helper()
	ctx := context.Background()
	v.Show(Message{HTML: footerMail})
	awaitEvent[Loaded](t, v)
	saveShot(t, v, shot)

	type link struct {
		ID   string  `json:"id"`
		Href string  `json:"href"`
		X    float64 `json:"x"`
		Y    float64 `json:"y"`
		H    float64 `json:"h"`
	}
	links, err := get[[]link](ctx, v, `(() => [...`+inFrame+`.querySelectorAll("a[id]")].map((a) => {
		const r = a.getBoundingClientRect();
		return { id: a.id, href: a.getAttribute("data-sl-href"), x: r.left + r.width / 2, y: r.top + r.height / 2, h: r.height } }))`)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 9 {
		t.Fatalf("%d links, want the button and the eight of the footer", len(links))
	}

	// The message is one this test has a use for: it has links lower than
	// a cell, and the middle of the cell misses some of them.
	small, missed := 0, 0
	cells := map[[2]int]string{}
	for _, l := range links {
		col, row := int(l.X)/cellW, int(l.Y)/cellH
		if other, taken := cells[[2]int{col, row}]; taken {
			t.Fatalf("%s and %s stand in one cell", other, l.ID)
		}
		cells[[2]int{col, row}] = l.ID
		if l.H < float64(cellH) {
			small++
		}
		if math.Abs(float64(row*cellH+cellH/2)-l.Y) > l.H/2 {
			missed++
		}
	}
	if small < 8 || missed < 2 {
		t.Fatalf("%d links are lower than a cell and the middle of a cell misses %d: the message tests nothing", small, missed)
	}

	for _, l := range links {
		col, row := int(l.X)/cellW, int(l.Y)/cellH
		// From a cell with no link in it, so that each move is news.
		v.Mouse(Mouse{Col: 0, Row: 0, Action: Motion})
		v.Mouse(Mouse{Col: col, Row: row, Action: Motion})
		if !hoversSoon(v, l.Href, 2*time.Second) {
			t.Errorf("the mouse in the cell of %q (%d,%d) is over no link, or another", l.ID, col, row)
			continue
		}
		v.Mouse(Mouse{Col: col, Row: row, Button: LeftButton, Action: Press})
		v.Mouse(Mouse{Col: col, Row: row, Button: LeftButton, Action: Release})
		if !followsSoon(v, l.Href, 2*time.Second) {
			t.Errorf("a click in the cell of %q (%d,%d) followed no link, or another", l.ID, col, row)
		}
	}

	// A cell with no link near it is over none, and a click there follows
	// none.
	big := links[0]
	v.Mouse(Mouse{Col: int(big.X) / cellW, Row: int(big.Y) / cellH, Action: Motion})
	if big.ID != "big" || !hoversSoon(v, big.Href, 2*time.Second) {
		t.Fatalf("the mouse is not over the button %+v", big)
	}
	v.Mouse(Mouse{Col: 1, Row: 1, Action: Motion})
	if !hoversSoon(v, "", 2*time.Second) {
		t.Error("the mouse far from every link is still over one")
	}
	v.Mouse(Mouse{Col: 1, Row: 1, Button: LeftButton, Action: Press})
	v.Mouse(Mouse{Col: 1, Row: 1, Button: LeftButton, Action: Release})
	select {
	case ev := <-v.Events():
		if f, ok := ev.(Followed); ok {
			t.Errorf("a click far from every link followed %q", f.Href)
		}
	case <-time.After(500 * time.Millisecond):
	}
}
