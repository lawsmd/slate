package browser_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lawsmd/slate/browser"
	"github.com/lawsmd/slate/browser/browsertest"
)

// These tests hold the browser to what the mail viewer relies on to show a
// message nobody trusts: a frame whose scripts do not run and which the page
// around it can still read, a content security policy that applies to a page
// loaded with Page.setDocumentContent and to the frame inside it, and a
// request interception that stops what the policy lets through.

const dot = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// site is a web server that records what reaches it.
type site struct {
	*httptest.Server
	mu    sync.Mutex
	paths []string
	conns int
}

func newSite(t *testing.T) *site {
	s := &site{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, ".png"):
			raw, _ := base64.StdEncoding.DecodeString(dot)
			w.Header().Set("Content-Type", "image/png")
			w.Write(raw)
		case strings.HasSuffix(r.URL.Path, ".css"):
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, "p { color: red }")
		default:
			fmt.Fprint(w, "<p>fetched</p>")
		}
	}))
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			s.mu.Lock()
			s.conns++
			s.mu.Unlock()
		}
	}
	s.Start()
	t.Cleanup(s.Close)
	return s
}

func (s *site) seen() (paths []string, conns int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...), s.conns
}

// tab is one page of a browser.
type tab struct {
	t    *testing.T
	conn *browser.Conn
	sess string
}

// open makes a page, runs prepare on it and loads doc as the editor's page
// is loaded.
func open(t *testing.T, br *browser.Browser, doc string, prepare func(*tab)) *tab {
	t.Helper()
	target, sess, err := br.OpenPage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { br.ClosePage(target, sess) })
	p := &tab{t: t, conn: br.Conn, sess: sess}
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	p.call("Page.enable", nil, nil)
	p.call("Runtime.enable", nil, nil)
	p.call("Page.getFrameTree", nil, &tree)
	if prepare != nil {
		prepare(p)
	}
	p.call("Page.setDocumentContent", map[string]any{"frameId": tree.FrameTree.Frame.ID, "html": doc}, nil)
	return p
}

func (p *tab) call(method string, params, result any) {
	p.t.Helper()
	if err := p.conn.Call(p.sess, method, params, result); err != nil {
		p.t.Fatal(err)
	}
}

// eval returns the value of a script expression as JSON.
func (p *tab) eval(expr string) string {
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

// until waits for a script expression to have the wanted value. An
// expression that throws has no value yet: one that reaches into a frame
// throws until the frame's document is there.
func (p *tab) until(expr, want string) {
	p.t.Helper()
	var got string
	for range 100 {
		if got = p.eval("(() => { try { return " + expr + " } catch (e) { return undefined } })()"); got == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.t.Fatalf("%s is %s, want %s", expr, got, want)
}

func (p *tab) click(x, y float64) {
	p.t.Helper()
	at := map[string]any{"x": x, "y": y, "button": "left", "clickCount": 1}
	at["type"], at["buttons"] = "mousePressed", 1
	p.call("Input.dispatchMouseEvent", at, nil)
	at["type"], at["buttons"] = "mouseReleased", 0
	p.call("Input.dispatchMouseEvent", at, nil)
}

// centre returns the middle of an element of the frame, in the page's own
// coordinates.
func (p *tab) centre(id string) (x, y float64) {
	p.t.Helper()
	var at []float64
	raw := p.eval(`(() => { const f = document.getElementById("f").getBoundingClientRect();
		const r = document.getElementById("f").contentDocument.getElementById("` + id + `").getBoundingClientRect();
		return [f.left + r.left + r.width / 2, f.top + r.top + r.height / 2] })()`)
	if json.Unmarshal([]byte(raw), &at) != nil || len(at) != 2 {
		p.t.Fatalf("no place for %s: %s", id, raw)
	}
	return at[0], at[1]
}

// launch starts a browser. online lets it reach the test's server, which a
// test of one layer needs: the browser slate starts reaches nothing.
func launch(t *testing.T, online bool) *browser.Browser {
	t.Helper()
	browsertest.Need(t)
	br, err := browser.Launch(browser.Options{Online: online})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { br.Close() })
	return br
}

// refresh is the line of a hostile document that sends its frame to another
// address. Where no sandbox stops it, the frame loses its document within
// the moment, so a test that goes on to click in the frame takes the line
// out with still and gives it a frame of its own.
func refresh(base string) string {
	return `<meta http-equiv="refresh" content="0;url=` + base + `/refresh">`
}

// still is a hostile document without the line that sends its frame away.
func still(base string, inner bool) string {
	return strings.Replace(hostile(base, inner), refresh(base)+"\n", "", 1)
}

// hostile is a document that tries each way a message has to run a script or
// to reach a server. inner adds a frame with an address of its own.
func hostile(base string, inner bool) string {
	frame := ""
	if inner {
		frame = `<iframe src="` + base + `/inner"></iframe>`
	}
	return `<html><head>
` + refresh(base) + `
<link rel="stylesheet" href="` + base + `/sheet.css">
<link rel="prefetch" href="` + base + `/prefetch.png">
<style>@import url(` + base + `/import.css);
body { background: url(` + base + `/background.png) }
@font-face { font-family: far; src: url(` + base + `/font.woff) }
p { font-family: far }</style>
</head><body>
<script>parent.frameScript = 1</script>
<img src="` + base + `/picture.png" onerror="parent.handlerRan = 1" onload="parent.handlerRan = 1">
<img src="x" srcset="` + base + `/set.png 2x">
<img id="inline" src="data:image/png;base64,` + dot + `">
<a id="link" href="` + base + `/held" style="display:block;width:200px;height:40px">held</a>
<a id="free" href="` + base + `/followed" style="display:block;width:200px;height:40px">followed</a>
<form action="` + base + `/form"><input id="send" type="submit"></form>
` + frame + `
<p>text</p>
</body></html>`
}

// TestSandboxAndPolicy loads a page as slate loads its own, with a policy
// that allows one script by its hash, and a hostile document in a sandboxed
// frame.
func TestSandboxAndPolicy(t *testing.T) {
	br := launch(t, true)
	web := newSite(t)

	script := `window.hashed = 1;
const f = document.getElementById("f");
function hook() {
  const d = f.contentDocument;
  if (!d || !d.getElementById("link") || window.hooked) return;
  window.hooked = 1;
  d.addEventListener("click", (e) => {
    window.clicked = (window.clicked || "") + e.target.id;
    if (e.target.id === "link") e.preventDefault();
  });
}
f.addEventListener("load", hook);
hook();`
	sum := sha256.Sum256([]byte(script))
	policy := "default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'; script-src 'sha256-" +
		base64.StdEncoding.EncodeToString(sum[:]) + "'"
	doc := `<!doctype html><html><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="` + policy + `">
</head><body>
<img src="` + web.URL + `/outer.png">
<iframe id="f" sandbox="allow-same-origin" style="width:600px;height:400px" srcdoc="` + html.EscapeString(hostile(web.URL, false)) + `"></iframe>
<script>` + script + `</script>
<script>window.unhashed = 1</script>
</body></html>`

	p := open(t, br, doc, nil)
	p.until("window.hashed === 1", "true")
	p.until("window.hooked === 1", "true")
	p.until(`document.getElementById("f").contentDocument.getElementById("inline").naturalWidth`, "1")
	time.Sleep(time.Second) // time for a refresh, a prefetch or a font to be asked for

	for expr, want := range map[string]string{
		"window.unhashed === undefined":                                               "true", // the policy holds for the page itself
		"window.frameScript === undefined":                                            "true", // the sandbox runs no script
		"window.handlerRan === undefined":                                             "true", // nor an event handler of the message
		`document.getElementById("f").contentDocument.querySelector("p").textContent`: `"text"`,
	} {
		if got := p.eval(expr); got != want {
			t.Errorf("%s is %s, want %s", expr, got, want)
		}
	}

	if paths, conns := web.seen(); len(paths) != 0 || conns != 0 {
		t.Errorf("the server was reached: %d connections, requests %q", conns, paths)
	}

	// The page's own listener hears a click inside the frame and can hold
	// the link back.
	p.click(p.centre("link"))
	p.until("window.clicked", `"link"`)
	// A click that nothing holds back sends no request either. The browser
	// does open a connection for it, as it does when the press of the button
	// lands on a link at all, held back or not: it connects ahead of the
	// request, before the policy has refused it. So the viewer leaves no
	// address in a link, and slate's browser has no network to connect to.
	p.click(p.centre("free"))
	time.Sleep(time.Second)
	paths, conns := web.seen()
	if len(paths) != 0 {
		t.Errorf("the server was asked for %q", paths)
	}
	t.Logf("the clicks opened %d connections", conns)
}

// TestRequestsFail loads the hostile document with no policy and no sandbox,
// and stops every request with the Fetch domain alone.
func TestRequestsFail(t *testing.T) {
	br := launch(t, true)
	web := newSite(t)

	var mu sync.Mutex
	var paused []string
	doc := `<!doctype html><html><head><meta charset="utf-8"></head><body>
<img id="blob">
<iframe id="f" style="width:600px;height:400px" srcdoc="` + html.EscapeString(still(web.URL, true)) + `"></iframe>
<iframe srcdoc="` + html.EscapeString(refresh(web.URL)) + `"></iframe>
<script>
fetch("data:image/png;base64,` + dot + `").then((r) => r.blob()).then((b) => {
  document.getElementById("blob").src = URL.createObjectURL(b);
});
fetch("` + web.URL + `/script-fetch").catch(() => { window.fetchFailed = 1 });
</script>
</body></html>`
	p := open(t, br, doc, func(p *tab) {
		p.conn.Handle(p.sess, "Fetch.requestPaused", func(raw json.RawMessage) {
			var ev struct {
				RequestID string `json:"requestId"`
				Request   struct {
					URL string `json:"url"`
				} `json:"request"`
			}
			if json.Unmarshal(raw, &ev) != nil {
				return
			}
			mu.Lock()
			paused = append(paused, strings.TrimPrefix(ev.Request.URL, web.URL))
			mu.Unlock()
			go p.conn.Send(p.sess, "Fetch.failRequest", map[string]any{"requestId": ev.RequestID, "errorReason": "BlockedByClient"})
		})
		p.call("Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}, nil)
	})
	p.until(`document.getElementById("blob").naturalWidth`, "1")
	p.until(`document.getElementById("f").contentDocument.getElementById("inline").naturalWidth`, "1")
	p.until("window.fetchFailed === 1", "true")
	p.click(p.centre("free"))
	time.Sleep(1500 * time.Millisecond)

	mu.Lock()
	stopped := strings.Join(paused, " ")
	mu.Unlock()
	t.Logf("stopped: %s", stopped)
	for _, want := range []string{"/picture.png", "/sheet.css", "/import.css", "/background.png", "/inner", "/script-fetch", "/refresh", "/followed"} {
		if !strings.Contains(stopped, want) {
			t.Errorf("the request for %s was not held; held: %s", want, stopped)
		}
	}
	if strings.Contains(stopped, "data:") || strings.Contains(stopped, "blob:") {
		t.Errorf("a data or blob address was held: %s", stopped)
	}
	// The frame's address and the click each opened a connection ahead of the
	// request: see TestSandboxAndPolicy.
	paths, conns := web.seen()
	if len(paths) != 0 {
		t.Errorf("the server was asked for %q", paths)
	}
	t.Logf("the frame and the click opened %d connections", conns)
}

// TestNoNetwork loads the hostile document with no policy, no sandbox and no
// interception, in a browser started as slate starts it. Nothing reaches the
// server, and no connection is opened ahead of a request.
func TestNoNetwork(t *testing.T) {
	br := launch(t, false)
	web := newSite(t)
	doc := `<!doctype html><html><head><meta charset="utf-8"></head><body>
<img src="` + web.URL + `/outer.png">
<iframe id="f" style="width:600px;height:400px" srcdoc="` + html.EscapeString(still(web.URL, true)) + `"></iframe>
<iframe srcdoc="` + html.EscapeString(refresh(web.URL)) + `"></iframe>
<script>fetch("` + web.URL + `/script-fetch").catch(() => { window.fetchFailed = 1 });</script>
</body></html>`
	p := open(t, br, doc, nil)
	p.until("window.fetchFailed === 1", "true")
	p.until(`document.getElementById("f").contentDocument.getElementById("inline").naturalWidth`, "1")
	p.click(p.centre("link"))
	time.Sleep(1500 * time.Millisecond)
	if paths, conns := web.seen(); len(paths) != 0 || conns != 0 {
		t.Errorf("the server was reached: %d connections, requests %q", conns, paths)
	}
}
