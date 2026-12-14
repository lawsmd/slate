package serve

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/browser"
	"github.com/lawsmd/slate/browser/browsertest"
)

// fromHost is one event of a tab's stream.
type fromHost struct {
	Kind     string            `json:"kind"`
	Fn       string            `json:"fn"`
	Args     []json.RawMessage `json:"args"`
	Call     int               `json:"call"`
	Title    string            `json:"title"`
	Saved    bool              `json:"saved"`
	Conflict bool              `json:"conflict"`
}

// tab plays the page in one browser tab.
type tab struct {
	t      *testing.T
	srv    *Server
	id     string
	events chan fromHost // closed when the stream ends
	hangUp context.CancelFunc
}

func start(t *testing.T, opts Options) *Server {
	t.Helper()
	srv, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv
}

// connect opens the tab's event stream.
func connect(t *testing.T, srv *Server, id string) *tab {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL()+"events?tab="+id, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %s, %s", res.Status, res.Header.Get("Content-Type"))
	}
	tb := &tab{t: t, srv: srv, id: id, events: make(chan fromHost, 64), hangUp: cancel}
	go func() {
		defer close(tb.events)
		defer res.Body.Close()
		lines := bufio.NewScanner(res.Body)
		lines.Buffer(nil, 1<<24)
		for lines.Scan() {
			data, ok := strings.CutPrefix(lines.Text(), "data: ")
			if !ok {
				continue
			}
			var e fromHost
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				t.Errorf("event %q: %v", data, err)
			}
			tb.events <- e
		}
	}()
	return tb
}

// post sends one message as the page does, and returns the status.
func (tb *tab) post(msg map[string]any) int {
	tb.t.Helper()
	return request(tb.t, "POST", tb.srv.URL()+"message?tab="+tb.id, msg, nil)
}

func request(t *testing.T, method, url string, msg map[string]any, header map[string]string) int {
	t.Helper()
	var body *strings.Reader
	data, _ := json.Marshal(msg)
	body = strings.NewReader(string(data))
	req, _ := http.NewRequest(method, url, body)
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range header {
		if name == "Host" {
			req.Host = value
		} else if value == "" {
			req.Header.Del(name)
		} else {
			req.Header.Set(name, value)
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// next returns the tab's next event.
func (tb *tab) next() fromHost {
	tb.t.Helper()
	select {
	case e, ok := <-tb.events:
		if !ok {
			tb.t.Fatal("the stream ended")
		}
		return e
	case <-time.After(3 * time.Second):
		tb.t.Fatal("no event")
	}
	return fromHost{}
}

// ended waits for the stream to end.
func (tb *tab) ended() {
	tb.t.Helper()
	for {
		select {
		case _, ok := <-tb.events:
			if !ok {
				return
			}
		case <-time.After(3 * time.Second):
			tb.t.Fatal("the stream did not end")
		}
	}
}

// load posts ready and takes the calls a page gets when it opens.
func (tb *tab) load(doc string) {
	tb.t.Helper()
	if got := tb.post(map[string]any{"type": "ready"}); got != 204 {
		tb.t.Fatalf("ready: %d", got)
	}
	want := []string{"configure", "setMarkdown", "focus"}
	if doc == "" {
		want = []string{"configure", "focus"}
	}
	for _, fn := range want {
		e := tb.next()
		if e.Kind != "call" || e.Fn != fn {
			tb.t.Fatalf("got %s %s, want a call of %s", e.Kind, e.Fn, fn)
		}
		if fn == "setMarkdown" && string(e.Args[0]) != jsonOf(doc) {
			tb.t.Fatalf("setMarkdown(%s), want %q", e.Args[0], doc)
		}
	}
	if e := tb.next(); e.Kind != "state" {
		tb.t.Fatalf("got %s, want the state", e.Kind)
	}
	if doc != "" {
		// The page reports the text it was given.
		tb.post(map[string]any{"type": "change", "rev": 1, "origin": "host", "head": 0, "doc": doc})
	}
}

func jsonOf(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func signal(t *testing.T, srv *Server, want Signal) {
	t.Helper()
	select {
	case got := <-srv.Signals():
		if got != want {
			t.Fatalf("signal %d, want %d", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("no signal, want %d", want)
	}
}

// watch collects the server's events.
func watch(srv *Server) <-chan slate.Event {
	events := make(chan slate.Event, 16)
	srv.Watch(func(ev slate.Event) { events <- ev })
	return events
}

func TestRefuses(t *testing.T) {
	srv := start(t, Options{})
	page := srv.URL()
	message := page + "message?tab=a"
	elsewhere := strings.Replace(page, srv.token, strings.Repeat("0", len(srv.token)), 1)
	ready := map[string]any{"type": "ready"}
	for _, c := range []struct {
		name, method, url string
		header            map[string]string
		want              int
	}{
		{"the page", "GET", page, nil, 200},
		{"a link on another site", "GET", page, map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate"}, 200},
		{"another token", "GET", elsewhere, nil, 404},
		{"no token", "GET", strings.TrimSuffix(page, srv.token+"/"), nil, 404},
		{"another host's name", "GET", page, map[string]string{"Host": "evil.example"}, 404},
		{"a message", "POST", message, nil, 204},
		{"a message from another origin", "POST", message, map[string]string{"Origin": "http://evil.example"}, 403},
		{"a message from another port's page", "POST", message, map[string]string{"Sec-Fetch-Site": "same-site"}, 403},
		{"a message a form could send", "POST", message, map[string]string{"Content-Type": "text/plain"}, 400},
		{"a stream for another site", "GET", page + "events?tab=a", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors"}, 403},
	} {
		if got := request(t, c.method, c.url, ready, c.header); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestPolicyNamesTheScript(t *testing.T) {
	policy, err := policyFor("<style>p{}</style><script>let a = '</scr' + 'ipt>'</script></body>")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("let a = '</scr' + 'ipt>'"))
	if want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(policy, want) {
		t.Errorf("policy %q lacks %q", policy, want)
	}
	if _, err := policyFor("<p>no script</p>"); err == nil {
		t.Error("a page with no script got a policy")
	}
}

func TestOpenAndChange(t *testing.T) {
	srv := start(t, Options{Markdown: "# one\n", Target: "markdown", Name: "note", Theme: slate.Theme{Background: "#101010"}})
	events := watch(srv)
	tb := connect(t, srv, "a")
	if got := tb.post(map[string]any{"type": "ready"}); got != 204 {
		t.Fatalf("ready: %d", got)
	}
	signal(t, srv, Attached)

	e := tb.next()
	var settings struct {
		Theme  map[string]string `json:"theme"`
		Target string            `json:"target"`
		Name   string            `json:"name"`
	}
	json.Unmarshal(e.Args[0], &settings)
	if e.Fn != "configure" || settings.Theme["bg"] != "#101010" || settings.Target != "markdown" || settings.Name != "note" {
		t.Fatalf("first call %s %s", e.Fn, e.Args)
	}
	if e = tb.next(); e.Fn != "setMarkdown" || jsonOf(e.Args) != `["# one\n",0,true]` {
		t.Fatalf("second call %s %s", e.Fn, e.Args)
	}
	tb.next() // focus
	if e = tb.next(); e.Kind != "state" || !e.Saved {
		t.Fatalf("state %+v", e)
	}

	// A key pressed before the document arrived changes nothing here.
	tb.post(map[string]any{"type": "change", "rev": 1, "origin": "user", "head": 1, "doc": "x"})
	tb.post(map[string]any{"type": "change", "rev": 2, "origin": "host", "head": 0, "doc": "# one\n"})
	if text, _ := srv.Text(); text != "# one\n" {
		t.Fatalf("text %q after the page opened", text)
	}
	select {
	case ev := <-events:
		t.Fatalf("opening the page reported %+v", ev)
	default:
	}

	tb.post(map[string]any{"type": "change", "rev": 3, "origin": "user", "head": 7, "doc": "# one\n!"})
	if ev := <-events; ev != (slate.Changed{Rev: 3, Origin: "user"}) {
		t.Fatalf("event %+v", ev)
	}
	if text, rev := srv.Text(); text != "# one\n!" || rev != 3 {
		t.Fatalf("text %q at %d", text, rev)
	}
	tb.post(map[string]any{"type": "name", "name": "other"})
	if ev := <-events; ev != (slate.Named{Name: "other"}) {
		t.Fatalf("event %+v", ev)
	}
	tb.post(map[string]any{"type": "save"})
	signal(t, srv, Save)

	srv.SetState(State{Title: "note.md", Saved: false})
	if e = tb.next(); e.Kind != "state" || e.Saved || e.Title != "note.md" {
		t.Fatalf("state %+v", e)
	}
	srv.SetTheme(slate.Theme{Foreground: "#eee"})
	if e = tb.next(); e.Fn != "configure" || !strings.Contains(string(e.Args[0]), `"fg":"#eee"`) {
		t.Fatalf("theme call %s %s", e.Fn, e.Args)
	}

	// A page that loads again counts its changes from the start.
	again := connect(t, srv, "b")
	again.load("# one\n!")
	again.post(map[string]any{"type": "change", "rev": 2, "origin": "user", "head": 0, "doc": "two"})
	if ev := <-events; ev != (slate.Changed{Rev: 5, Origin: "user"}) {
		t.Fatalf("event %+v after a reload", ev)
	}
}

func TestCalls(t *testing.T) {
	srv := start(t, Options{Markdown: "text"})
	ctx := context.Background()

	// With no tab the server answers a read from what it holds, and an edit not at all.
	snap, err := srv.Snapshot(ctx)
	if err != nil || snap.Markdown != "text" {
		t.Fatalf("snapshot without a tab: %+v, %v", snap, err)
	}
	if _, err := srv.Edit(ctx, slate.Edit{New: "more"}, "test"); !errors.Is(err, ErrNoTab) || !strings.Contains(err.Error(), srv.URL()) {
		t.Fatalf("edit without a tab: %v", err)
	}

	tb := connect(t, srv, "a")
	tb.load("text")
	go func() {
		e := tb.next()
		if e.Fn != "read" || e.Call == 0 {
			t.Errorf("call %+v", e)
		}
		tb.post(map[string]any{"type": "result", "call": e.Call,
			"value": map[string]any{"markdown": "text", "rev": 1, "selected": "ex"}})
	}()
	snap, err = srv.Snapshot(ctx)
	if err != nil || snap.Rev != 1 || snap.Selected != "ex" {
		t.Fatalf("snapshot: %+v, %v", snap, err)
	}

	go func() {
		e := tb.next()
		if e.Fn != "edit" || jsonOf(e.Args) != `[{"ifRev":1,"new":"more","old":"","own":false},"test"]` {
			t.Errorf("call %s %s", e.Fn, jsonOf(e.Args))
		}
		tb.post(map[string]any{"type": "result", "call": e.Call, "value": 2})
	}()
	if rev, err := srv.Edit(ctx, slate.Edit{New: "more", IfRev: 1}, "test"); err != nil || rev != 2 {
		t.Fatalf("edit: %d, %v", rev, err)
	}

	go func() {
		e := tb.next()
		tb.post(map[string]any{"type": "result", "call": e.Call, "error": "the text occurs twice"})
	}()
	if _, err := srv.Edit(ctx, slate.Edit{Old: "t", New: "T"}, "test"); err == nil || err.Error() != "the text occurs twice" {
		t.Fatalf("a refused edit: %v", err)
	}
}

func TestSecondTabTakesTheDocument(t *testing.T) {
	srv := start(t, Options{Markdown: "text"})
	first := connect(t, srv, "a")
	first.load("text")
	signal(t, srv, Attached)

	second := connect(t, srv, "b")
	second.load("text")
	signal(t, srv, Attached)
	if e := first.next(); e.Kind != "gone" {
		t.Fatalf("the first tab got %+v", e)
	}
	first.ended()
	if got := first.post(map[string]any{"type": "change", "rev": 2, "origin": "user", "doc": "lost"}); got != 409 {
		t.Fatalf("a change from the first tab: %d", got)
	}
	if text, _ := srv.Text(); text != "text" {
		t.Fatalf("text %q", text)
	}
	// The first tab's stream, opened again, is told the same.
	back := connect(t, srv, "a")
	if e := back.next(); e.Kind != "gone" {
		t.Fatalf("the first tab, back, got %+v", e)
	}
	back.ended()
	if !srv.Connected() {
		t.Fatal("the second tab is not connected")
	}
}

func TestTabLeavesAndComesBack(t *testing.T) {
	srv := start(t, Options{Markdown: "text"})
	events := watch(srv)
	tb := connect(t, srv, "a")
	tb.load("text")
	signal(t, srv, Attached)
	tb.post(map[string]any{"type": "change", "rev": 2, "origin": "user", "doc": "text!"})
	<-events

	tb.hangUp()
	signal(t, srv, Detached)
	if srv.Connected() {
		t.Fatal("connected after the tab left")
	}
	// The file changed on disk meanwhile, and the host loaded it.
	srv.SetMarkdown("from disk")
	if ev := <-events; ev != (slate.Changed{Rev: 3, Origin: "host"}) {
		t.Fatalf("event %+v", ev)
	}

	back := connect(t, srv, "a")
	signal(t, srv, Attached)
	back.post(map[string]any{"type": "resume", "rev": 2})
	if e := back.next(); e.Fn != "setMarkdown" || string(e.Args[0]) != `"from disk"` {
		t.Fatalf("after the break: %s %s", e.Fn, e.Args)
	}
	back.next() // configure
	back.next() // state
	// The page's next change is its third, and the document's fourth.
	back.post(map[string]any{"type": "change", "rev": 3, "origin": "host", "doc": "from disk"})
	if ev := <-events; ev != (slate.Changed{Rev: 4, Origin: "host"}) {
		t.Fatalf("event %+v", ev)
	}

	// A break with nothing changed sends no text.
	back.hangUp()
	signal(t, srv, Detached)
	third := connect(t, srv, "a")
	signal(t, srv, Attached)
	third.post(map[string]any{"type": "resume", "rev": 3})
	if e := third.next(); e.Fn != "configure" {
		t.Fatalf("after a quiet break: %s %s", e.Fn, e.Args)
	}
}

func TestClose(t *testing.T) {
	srv := start(t, Options{})
	tb := connect(t, srv, "a")
	tb.load("")
	srv.Close()
	if e := tb.next(); e.Kind != "closed" {
		t.Fatalf("got %+v", e)
	}
	tb.ended()
	if _, err := srv.Edit(context.Background(), slate.Edit{New: "x"}, "test"); !errors.Is(err, ErrClosed) {
		t.Fatalf("edit after close: %v", err)
	}
}

// TestPage loads the real page from the server in a browser, under the
// server's policy, and edits through it.
func TestPage(t *testing.T) {
	browsertest.Need(t)
	br, err := browser.Launch(browser.Options{Online: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { br.Close() })
	srv := start(t, Options{Markdown: "# Title\n\nfirst\n", Target: "markdown", Name: "note"})
	events := watch(srv)

	pg := openTab(t, br, srv.URL())
	call, eval, until := pg.call, pg.eval, pg.until
	signal(t, srv, Attached)
	until(`window.slate && slate.getMarkdown()`, `"# Title\n\nfirst\n"`)
	until(`document.documentElement.classList.contains("sl-served")`, "true")
	until(`document.querySelector(".sl-title")?.value`, `"note"`)

	// The user types at the end of the text.
	eval(`slate.focus(true)`)
	call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "End", "code": "End",
		"windowsVirtualKeyCode": 35, "modifiers": 2}, nil)
	call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "End", "code": "End",
		"windowsVirtualKeyCode": 35, "modifiers": 2}, nil)
	call("Input.insertText", map[string]any{"text": "typed"}, nil)
	var rev uint64
	for rev == 0 {
		select {
		case ev := <-events:
			if c, ok := ev.(slate.Changed); ok && c.Origin == "user" {
				rev = c.Rev
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no change from the page")
		}
	}
	if text, _ := srv.Text(); text != "# Title\n\nfirst\ntyped" {
		t.Fatalf("text %q", text)
	}

	// Another program writes through the tab, as slate edit does.
	ctx := context.Background()
	if _, err := srv.Edit(ctx, slate.Edit{Old: "first", New: "second", IfRev: rev}, "test"); err != nil {
		t.Fatal(err)
	}
	snap, err := srv.Snapshot(ctx)
	if err != nil || snap.Markdown != "# Title\n\nsecond\ntyped" || len(snap.Written) != 1 || snap.Written[0].Text != "second" {
		t.Fatalf("snapshot %+v, %v", snap, err)
	}
	if _, err := srv.Edit(ctx, slate.Edit{Old: "absent", New: "x"}, "test"); err == nil {
		t.Fatal("an edit of text that is not there went through")
	}

	// ctrl+s asks for a save, and the state shows in the tab's title.
	call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "s", "code": "KeyS",
		"windowsVirtualKeyCode": 83, "modifiers": 2}, nil)
	for {
		if sig := <-srv.Signals(); sig == Save {
			break
		}
	}
	srv.SetState(State{Title: "note.md", Saved: false})
	until(`document.title === "● note.md"`, "true")
	srv.SetState(State{Title: "note.md", Saved: true, Conflict: true})
	until(`document.title`, `"note.md"`)
	until(`document.querySelectorAll(".sl-notice button").length`, "2")
	eval(`document.querySelectorAll(".sl-notice button")[1].click()`)
	for {
		if sig := <-srv.Signals(); sig == LoadFile {
			break
		}
	}

	// The theme reaches the open page.
	srv.SetTheme(slate.Theme{Background: "#123456"})
	until(`getComputedStyle(document.documentElement).getPropertyValue("--sl-bg")`, `"#123456"`)

	// The page reaches no server but its own.
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(other.Close)
	eval(`fetch("` + other.URL + `/", { mode: "no-cors" }).then(() => (window.reached = "sent"), () => (window.reached = "refused")), 0`)
	until(`window.reached`, `"refused"`)
	if hits.Load() != 0 {
		t.Error("the page reached another server")
	}

	// A second tab takes the document, and the first says so and takes no
	// more input.
	srv.SetState(State{Title: "note.md", Saved: true})
	second := openTab(t, br, srv.URL())
	signal(t, srv, Attached)
	second.until(`window.slate && slate.getMarkdown()`, `"# Title\n\nsecond\ntyped"`)
	until(`document.querySelector(".sl-notice").textContent.startsWith("This document is open in another tab")`, "true")
	until(`document.querySelector(".cm-content").contentEditable`, `"false"`)
	second.until(`document.querySelector(".sl-notice").hidden`, "true")
	second.until(`document.querySelector(".cm-content").contentEditable`, `"true"`)

	// When slate stops, the tab that has the document says so too.
	srv.Close()
	second.until(`document.querySelector(".sl-notice").textContent.startsWith("slate has stopped")`, "true")
	second.until(`document.querySelector(".cm-content").contentEditable`, `"false"`)
}

// realTab is a page of a browser that shows the server's address.
type realTab struct {
	t    *testing.T
	conn *browser.Conn
	sess string
}

// openTab opens the address in a new page of the browser.
func openTab(t *testing.T, br *browser.Browser, url string) *realTab {
	t.Helper()
	target, sess, err := br.OpenPage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { br.ClosePage(target, sess) })
	p := &realTab{t, br.Conn, sess}
	p.call("Page.navigate", map[string]any{"url": url}, nil)
	return p
}

func (p *realTab) call(method string, params, result any) {
	p.t.Helper()
	if err := p.conn.Call(p.sess, method, params, result); err != nil {
		p.t.Fatal(err)
	}
}

// eval returns the value of a script expression as JSON.
func (p *realTab) eval(expr string) string {
	p.t.Helper()
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	p.call("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true}, &res)
	if res.Exception != nil {
		p.t.Fatalf("%s: %s", expr, res.Exception.Text)
	}
	return string(res.Result.Value)
}

// until waits for a script expression to have the wanted value.
func (p *realTab) until(expr, want string) {
	p.t.Helper()
	var got string
	for range 100 {
		if got = p.eval(expr); got == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.t.Fatalf("%s is %s, want %s", expr, got, want)
}
