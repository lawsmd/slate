package slate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pngOf returns a PNG of one colour, w by h pixels.
func pngOf(w, h int, c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// inFrame is a script expression for the document of the message.
const inFrame = `document.getElementById("frame").contentDocument`

// clickIn clicks the middle of the element of the message that a selector
// names.
func clickIn(t *testing.T, v *Viewer, selector string) {
	t.Helper()
	at, err := get[[]float64](context.Background(), v, `(() => { const f = document.getElementById("frame");
		const zoom = Number(f.contentDocument.documentElement.style.zoom) || 1;
		const r = f.contentDocument.querySelector(`+"`"+selector+"`"+`).getBoundingClientRect();
		return [r.left + r.width / 2, r.top + r.height / 2] })`)
	if err != nil || len(at) != 2 {
		t.Fatalf("no place for %s: %v, %v", selector, at, err)
	}
	col, row := int(at[0])/v.cellW, int(at[1])/v.cellH
	v.Mouse(Mouse{Col: col, Row: row, Button: LeftButton, Action: Press})
	v.Mouse(Mouse{Col: col, Row: row, Button: LeftButton, Action: Release})
}

// saveShot writes the viewer's frame where SLATE_SHOTS names a folder, for a
// person to look at.
func saveShot(t *testing.T, v *Viewer, name string) {
	t.Helper()
	dir := os.Getenv("SLATE_SHOTS")
	if dir == "" {
		return
	}
	shot, err := v.Screenshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(dir+"/"+name+".png", shot, 0o644)
}

const hostileMail = `<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Transitional//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml1-transitional.dtd">
<html><head>
<meta http-equiv="refresh" content="0;url=BASE/refresh">
<link rel="stylesheet" href="BASE/sheet.css">
<link rel="dns-prefetch" href="BASE">
<base href="BASE/">
<style><!--
@import url(BASE/import.css);
@font-face { font-family: far; src: url(BASE/font.woff) }
@keyframes spin { to { transform: rotate(360deg) } }
.red { color: rgb(255, 0, 0); animation: spin 1s infinite; }
.bg { background: #eee url(BASE/background.png) no-repeat; }
.pin { position: fixed; top: 0; }
--></style>
<script>window.hacked = 1; parent.hacked = 1;</script>
</head>
<body bgcolor="#fafafa" onload="parent.hacked = 1">
<h1 class="red">Quarterly report</h1>
<p class="bg pin">Hello <b>there</b>.</p>
<table border="1" cellpadding="4"><tr><td>North</td><td align="right">12</td></tr><tr><td>South</td><td align="right">7</td></tr></table>
<p><img id="inline" src="cid:logo@example" width="40" height="30" alt="logo" onerror="parent.hacked = 1">
<img id="far" src="BASE/picture.png" width="60" height="20" alt="far away">
<img id="set" srcset="BASE/set.png 2x" width="10" height="10">
<img src="BASE/pixel.png" width="1" height="1"></p>
<p><a id="link" href="BASE/landing?who=me">the link</a> and <a id="js" href="javascript:parent.hacked=1">a script link</a></p>
<form action="BASE/form"><input type="text" name="q"><input id="send" type="submit" value="Send"></form>
<iframe src="BASE/inner"></iframe>
<object data="BASE/object"></object>
<svg><script>parent.hacked = 1</script></svg>
<div style="background-image: url(BASE/inline-style.png); width: 20px; height: 20px"></div>
<p id="tail">The end.</p>
</body></html>`

// TestViewerShowsHTML shows a message that tries each way it has to run a
// script or reach a server, in a browser that has a network to reach.
func TestViewerShowsHTML(t *testing.T) {
	browserTest(t)
	online = true
	defer func() { online = false }()

	var mu sync.Mutex
	var paths []string
	conns := 0
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
	}))
	web.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			mu.Lock()
			conns++
			mu.Unlock()
		}
	}
	web.Start()
	defer web.Close()

	var fetched []string
	v, err := NewViewer(ViewerOptions{
		Cols: 70, Rows: 30, CellWidth: 10, CellHeight: 20,
		Remote: func(_ context.Context, url string) (string, []byte, error) {
			mu.Lock()
			fetched = append(fetched, strings.TrimPrefix(url, web.URL))
			mu.Unlock()
			return "image/png", pngOf(60, 20, color.RGBA{0, 0, 200, 255}), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ctx := context.Background()

	var asked []string
	v.Show(Message{
		HTML: strings.ReplaceAll(hostileMail, "BASE", web.URL),
		Part: func(_ context.Context, cid string) (string, []byte, error) {
			mu.Lock()
			asked = append(asked, cid)
			mu.Unlock()
			return "image/png", pngOf(40, 30, color.RGBA{200, 0, 0, 255}), nil
		},
	})
	loaded := awaitEvent[Loaded](t, v)
	saveShot(t, v, "html-blocked")
	// The pictures held back: #far, #set, the background of .bg and of the div.
	if loaded.Blocked != 4 || loaded.Failed != 0 || loaded.Background != "#fafafa" || loaded.Truncated {
		t.Errorf("loaded: %+v", loaded)
	}

	check := func(expr, want string) {
		t.Helper()
		got, err := get[json.RawMessage](ctx, v, "(() => "+expr+")")
		if err != nil || string(got) != want {
			t.Errorf("%s is %s, want %s (%v)", expr, got, want, err)
		}
	}
	check(`window.hacked === undefined`, "true")
	check(inFrame+`.defaultView.hacked === undefined`, "true")
	check(inFrame+`.querySelectorAll("script, iframe, object, form, input, meta, link, base, svg").length`, "0")
	check(inFrame+`.compatMode`, `"CSS1Compat"`)
	check(`getComputedStyle(`+inFrame+`.querySelector(".red")).color`, `"rgb(255, 0, 0)"`)
	check(`getComputedStyle(`+inFrame+`.querySelector(".red")).animationName`, `"none"`)
	check(`getComputedStyle(`+inFrame+`.querySelector(".pin")).position`, `"static"`)
	check(`getComputedStyle(`+inFrame+`.querySelector(".bg")).backgroundColor`, `"rgb(238, 238, 238)"`)
	check(inFrame+`.getElementById("inline").naturalWidth`, "40")
	check(inFrame+`.getElementById("far").naturalWidth`, "1")
	check(inFrame+`.getElementById("link").getAttribute("href")`, `"#"`)
	check(inFrame+`.getElementById("js").getAttribute("data-sl-href")`, `null`)
	check(inFrame+`.querySelectorAll("img").length`, "3") // the pixel is gone
	if text, err := v.Text(ctx); err != nil || !strings.Contains(text, "Quarterly report") || !strings.Contains(text, "The end.") {
		t.Errorf("the text: %q, %v", text, err)
	}
	// The links are listed without a click, and the one that would run a
	// script is not among them.
	links, err := v.Links(ctx)
	if err != nil || !slices.Contains(links, Anchor{Href: web.URL + "/landing?who=me", Text: "the link"}) {
		t.Errorf("the links: %+v, %v", links, err)
	}
	for _, l := range links {
		if strings.HasPrefix(strings.ToLower(l.Href), "javascript:") || strings.HasPrefix(l.Href, "#") {
			t.Errorf("a link that is not followed was listed: %+v", l)
		}
	}

	// A click on a link tells the host and goes nowhere.
	clickIn(t, v, "#link")
	if f := awaitEvent[Followed](t, v); f.Href != web.URL+"/landing?who=me" || f.Text != "the link" {
		t.Errorf("followed: %+v", f)
	}
	clickIn(t, v, "#js")
	time.Sleep(300 * time.Millisecond)
	check(`window.hacked === undefined`, "true")

	mu.Lock()
	if len(paths) != 0 || conns != 0 || len(fetched) != 0 || strings.Join(asked, " ") != "logo@example" {
		t.Errorf("before remote pictures are allowed: server %d connections, requests %q; host fetched %q; parts asked %q",
			conns, paths, fetched, asked)
	}
	mu.Unlock()

	// With remote pictures allowed the host fetches them, and the browser
	// still reaches nothing.
	v.LoadRemote()
	if loaded = awaitEvent[Loaded](t, v); loaded.Blocked != 0 || loaded.Failed != 0 {
		t.Errorf("loaded after LoadRemote: %+v", loaded)
	}
	saveShot(t, v, "html-remote")
	check(inFrame+`.getElementById("far").naturalWidth`, "60")
	check(inFrame+`.getElementById("set").naturalWidth`, "60")
	check(`getComputedStyle(`+inFrame+`.querySelector(".bg")).backgroundImage.startsWith('url("data:image/png')`, "true")
	mu.Lock()
	got := fmt.Sprint(len(paths), conns, len(fetched))
	mu.Unlock()
	if got != "0 0 4" {
		t.Errorf("after LoadRemote: server requests, connections and host fetches are %s, want 0 0 4 (%q)", got, fetched)
	}

	// The next message starts with its remote pictures held back again.
	v.Show(Message{HTML: `<p>next</p><img id="far" src="` + web.URL + `/next.png" width="5" height="5">`})
	if loaded = awaitEvent[Loaded](t, v); loaded.Blocked != 1 || loaded.Background != "#ffffff" {
		t.Errorf("the next message: %+v", loaded)
	}
	mu.Lock()
	if len(fetched) != 4 || len(paths) != 0 || conns != 0 {
		t.Errorf("the next message reached out: fetched %q, requests %q, %d connections", fetched, paths, conns)
	}
	mu.Unlock()
}

// TestViewerFailsRequests puts a document straight into the message's frame,
// past the cleaning, with the page's policy off: the requests it makes are
// failed and reported, and none reaches the server.
func TestViewerFailsRequests(t *testing.T) {
	browserTest(t)
	online = true
	defer func() { online = false }()
	beforeDocument = func(pg *page) error {
		return pg.conn.Call(pg.sess, "Page.setBypassCSP", map[string]any{"enabled": true}, nil)
	}
	defer func() { beforeDocument = nil }()

	var mu sync.Mutex
	var paths []string
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
	}))
	defer web.Close()

	v, err := NewViewer(ViewerOptions{Cols: 60, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var blocked []string
	stop := v.Watch(func(ev Event) {
		if b, ok := ev.(Blocked); ok {
			mu.Lock()
			blocked = append(blocked, strings.TrimPrefix(b.URL, web.URL))
			mu.Unlock()
		}
	})
	defer stop()

	raw := strings.ReplaceAll(hostileMail, "BASE", web.URL)
	if _, err := get[bool](context.Background(), v,
		`((html) => { document.getElementById("frame").srcdoc = html; return true })`, raw); err != nil {
		t.Fatal(err)
	}
	var held string
	for range 100 {
		mu.Lock()
		held = strings.Join(blocked, " ")
		mu.Unlock()
		if strings.Contains(held, "/picture.png") && strings.Contains(held, "/sheet.css") && strings.Contains(held, "/inner") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, want := range []string{"/picture.png", "/sheet.css", "/inner"} {
		if !strings.Contains(held, want) {
			t.Errorf("the request for %s was not failed; failed: %s", want, held)
		}
	}
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 0 {
		t.Errorf("the server was asked for %q", paths)
	}
}

func TestViewerShowsPlainText(t *testing.T) {
	browserTest(t)
	v, err := NewViewer(ViewerOptions{Cols: 60, Rows: 20, Theme: Theme{Background: "#101010", Foreground: "#eeeeee"}})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ctx := context.Background()
	v.Show(Message{
		Text: "Hi Ada,\n\nthis line is soft \nwrapped. See https://example.com/a?b=1.\n\n" +
			"> you wrote \n> this <b>once</b>\n>> and they wrote that\n\nWrite to ada@example.com\n-- \nGrace\n",
		Flowed: true,
	})
	loaded := awaitEvent[Loaded](t, v)
	saveShot(t, v, "plain")
	if loaded.Background != "#101010" {
		t.Errorf("a plain message stands on %q, want the theme's background", loaded.Background)
	}
	type shown struct {
		Text   string   `json:"text"`
		Quotes int      `json:"quotes"`
		Nested int      `json:"nested"`
		Links  []string `json:"links"`
		Sig    string   `json:"sig"`
		Bold   int      `json:"bold"`
	}
	got, err := get[shown](ctx, v, `(() => { const d = `+inFrame+`; return {
		text: d.querySelector(".sl-text").textContent,
		quotes: d.querySelectorAll("blockquote").length,
		nested: d.querySelectorAll("blockquote blockquote").length,
		links: [...d.querySelectorAll("a")].map((a) => a.getAttribute("data-sl-href")),
		sig: d.querySelector(".sl-sig")?.textContent ?? "",
		bold: d.querySelectorAll("b").length } })`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Text, "this line is soft wrapped. See https://example.com/a?b=1.") {
		t.Errorf("flowed lines are not joined: %q", got.Text)
	}
	if got.Quotes != 2 || got.Nested != 1 || got.Bold != 0 || got.Sig != "-- \nGrace" {
		t.Errorf("the message's parts: %+v", got)
	}
	if strings.Join(got.Links, " ") != "https://example.com/a?b=1 mailto:ada@example.com" {
		t.Errorf("the links: %q", got.Links)
	}
	clickIn(t, v, "a")
	if f := awaitEvent[Followed](t, v); f.Href != "https://example.com/a?b=1" {
		t.Errorf("followed: %+v", f)
	}

	// Keys scroll a long message, and the host hears where the view is.
	v.Show(Message{Text: strings.Repeat("line\n", 300)})
	awaitEvent[Loaded](t, v)
	v.Key(Key{Name: "PageDown"})
	v.Key(Key{Name: "ArrowDown"})
	var at Scrolled
	for range 50 {
		if at = awaitEvent[Scrolled](t, v); at.Top > 0 {
			break
		}
	}
	if at.Top < 200 || at.Height <= at.View || at.View != 400 {
		t.Errorf("after a page and a line down: %+v", at)
	}
	v.Key(Key{Name: "a", Mod: Ctrl})
	if text, err := v.Copy(ctx); err != nil || strings.Count(text, "line") != 300 {
		t.Errorf("Copy after select-all: %d characters, %v", len(text), err)
	}
}

// TestViewerAfterACrash checks that a message is shown again on the page
// that replaces a crashed one, unless the crashed page never drew it.
func TestViewerAfterACrash(t *testing.T) {
	browserTest(t)
	v, err := NewViewer(ViewerOptions{Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ctx := context.Background()
	crash := func() {
		pg := v.pg.Load()
		pg.crashOnce.Do(func() { close(pg.crashed) })
	}

	v.Show(Message{HTML: "<p>stands</p>"})
	awaitEvent[Loaded](t, v)
	crash()
	awaitEvent[Loaded](t, v) // the new page reports the message before the restart is reported
	if text, err := v.Text(ctx); err != nil || strings.TrimSpace(text) != "stands" {
		t.Fatalf("after a crash the message reads %q, %v", text, err)
	}

	// A page that went down before it drew the message does not get it again.
	v.mu.Lock()
	v.stood = 0
	v.mu.Unlock()
	crash()
	if f := awaitEvent[Failed](t, v); f.Op != "show" {
		t.Fatalf("failed: %+v", f)
	}
	awaitEvent[Restarted](t, v)
	if text, err := v.Text(ctx); err != nil || strings.TrimSpace(text) != "" {
		t.Fatalf("the message that brought the page down is shown again: %q, %v", text, err)
	}
	// The viewer is of use for the next message.
	v.Show(Message{Text: "next"})
	awaitEvent[Loaded](t, v)
	if text, _ := v.Text(ctx); strings.TrimSpace(text) != "next" {
		t.Fatalf("the next message reads %q", text)
	}
}

// TestViewerFitsAndZooms checks that a message wider than the block is
// shrunk to fit, down to a limit, that SetZoom scales a message, and that a
// picture left out keeps the shape its attributes give it.
func TestViewerFitsAndZooms(t *testing.T) {
	browserTest(t)
	v, err := NewViewer(ViewerOptions{Cols: 60, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ctx := context.Background()
	zoom := func(html string) float64 {
		t.Helper()
		v.Show(Message{HTML: html})
		awaitEvent[Loaded](t, v)
		z, err := get[float64](ctx, v, `(() => Number(`+inFrame+`.documentElement.style.zoom))`)
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	table := func(width int) string {
		return fmt.Sprintf(`<body style="margin:0"><table width="%d" cellspacing="0" cellpadding="0"><tr><td>wide</td></tr></table>`, width)
	}
	base := zoom(table(200))
	if base <= 0 {
		t.Fatalf("a narrow message has zoom %v", base)
	}
	width, err := get[float64](ctx, v, `(() => document.getElementById("frame").clientWidth)`)
	if err != nil {
		t.Fatal(err)
	}
	wide := int(width / base * 1.25) // a quarter wider than the block shows unshrunk
	if got := zoom(table(wide)) / base; got < 0.78 || got > 0.82 {
		t.Errorf("a message a quarter too wide is scaled by %.3f, want 0.8", got)
	}
	if got := zoom(table(wide*4)) / base; got < 0.59 || got > 0.61 {
		t.Errorf("a message far too wide is scaled by %.3f, want the limit of 0.6", got)
	}

	v.SetZoom(1.5)
	if got := zoom(table(200)) / base; got < 1.49 || got > 1.51 {
		t.Errorf("after SetZoom(1.5) a message is scaled by %.3f", got)
	}
	v.SetZoom(1)

	// A remote picture that is not shown takes the place its own would.
	v.Show(Message{HTML: `<body style="margin:0"><img id="p" src="https://example.com/a.png" width="250" height="100" style="width:200px;height:auto">`})
	if l := awaitEvent[Loaded](t, v); l.Blocked != 1 {
		t.Errorf("blocked: %+v", l)
	}
	shape, err := get[float64](ctx, v, `(() => { const r = `+inFrame+`.getElementById("p").getBoundingClientRect(); return r.width / r.height })`)
	if err != nil || shape < 2.45 || shape > 2.55 {
		t.Errorf("the place of a picture 250 by 100 is %.2f times as wide as high, %v", shape, err)
	}
}
