package slate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lawsmd/slate/browser"
	"github.com/lawsmd/slate/graphics"
)

// page is one loaded page in a browser.
type page struct {
	br      *browser.Browser
	conn    *browser.Conn
	target  string
	sess    string
	frame   string        // the ID of the page's own frame
	ready   chan struct{} // closed when the page's script has started
	crashed chan struct{} // closed when the page's process crashed

	readyOnce, crashOnce sync.Once

	// own holds the script contexts of the page's own frame and world. It is
	// read and written on the connection's reading goroutine alone.
	own map[int]bool
}

// kind is what tells an Editor's page from a Viewer's.
type kind interface {
	// html returns the page.
	html() string
	// prepare runs on a new page before its document is set.
	prepare(pg *page) error
	// start runs when the page's script has started. It gives the page its
	// settings and what it shows.
	start(pg *page) error
	// message takes one message of the page's script, other than "ready"
	// and "blink". It runs on the connection's reading goroutine.
	message(pg *page, kind string, payload []byte)
}

// block is what an Editor and a Viewer share: one page of the shared
// browser, shown in a rectangle of the terminal.
type block struct {
	kind        kind
	browserPath string
	pg          atomic.Pointer[page]

	updates chan struct{}
	events  chan Event
	queue   chan func() // calls for the page, carried out in order by work
	done    chan struct{}
	close   sync.Once

	// What happened since the last frame, to tell a frame that only blinks
	// the cursor from one that shows something new.
	blinked atomic.Bool // the page hid or showed the cursor
	touched atomic.Bool // a call went to the page or the document changed

	mu           sync.Mutex // guards the fields below, and those of the Editor or Viewer
	col, row     int
	cols, rows   int
	cellW, cellH int
	frame        frame  // the newest frame from the browser
	shown        []byte // the pixels of the frame last drawn
	fresh        bool   // a frame since the last Draw showed more than a blink
	blinkDrawn   bool   // the last Draw sent only a blink
	enc          graphics.Format
	click        clickState

	// What a new page needs to look like the old one.
	theme map[string]string
	focus bool

	watchers map[int]func(Event)
	watchID  int
}

// place is where a block is and how large its cells are, as Options and
// ViewerOptions give them.
type place struct {
	col, row, cols, rows int
	cellW, cellH         int
	format               func() graphics.Format
}

// setup fills in a new block. The first block of a process starts the
// browser, unless Warm did so before.
func (e *block) setup(k kind, at place, theme Theme, browserPath string) error {
	e.kind, e.browserPath = k, browserPath
	e.updates = make(chan struct{}, 1)
	e.events = make(chan Event, 64)
	e.queue = make(chan func(), 1024)
	e.done = make(chan struct{})
	e.col, e.row = max(at.col, 1), max(at.row, 1)
	e.cols, e.rows = at.cols, at.rows
	e.cellW, e.cellH = at.cellW, at.cellH
	e.theme, e.focus = theme.Properties(), true
	if e.cols <= 0 {
		e.cols = 80
	}
	if e.rows <= 0 {
		e.rows = 24
	}
	if at.format != nil {
		e.enc = at.format()
	}
	if e.cellW <= 0 || e.cellH <= 0 {
		e.cellW, e.cellH = 10, 20
		if w, h, ok := EnvCellSize(); ok {
			e.cellW, e.cellH = w, h
		}
	}

	br, err := acquire(browserPath)
	if err != nil {
		return err
	}
	pg, err := e.open(br)
	if err != nil {
		release()
		return err
	}
	e.pg.Store(pg)
	go e.work()
	go e.watch(pg)
	return nil
}

// core returns the block of an Editor or a Viewer.
func (e *block) core() *block { return e }

// cored is an Editor or a Viewer.
type cored interface{ core() *block }

// open makes a page in br and loads the block's page into it with what the
// block shows, its theme and its focus.
func (e *block) open(br *browser.Browser) (*page, error) {
	target, sess, err := br.OpenPage()
	if err != nil {
		return nil, err
	}
	pg := &page{
		br: br, conn: br.Conn, target: target, sess: sess,
		ready: make(chan struct{}), crashed: make(chan struct{}),
		own: map[int]bool{},
	}
	if err := e.load(pg); err != nil {
		br.ClosePage(target, sess)
		return nil, err
	}
	return pg, nil
}

// beforeDocument, when a test sets it, runs on each new page before the
// block's document is loaded into it.
var beforeDocument func(pg *page) error

func (e *block) load(pg *page) error {
	pg.conn.Handle(pg.sess, "Runtime.executionContextCreated", func(raw json.RawMessage) { pg.context(raw) })
	pg.conn.Handle(pg.sess, "Runtime.executionContextsCleared", func(json.RawMessage) { clear(pg.own) })
	pg.conn.Handle(pg.sess, "Runtime.bindingCalled", func(raw json.RawMessage) { e.fromPage(pg, raw) })
	pg.conn.Handle(pg.sess, "Inspector.targetCrashed", func(json.RawMessage) {
		pg.crashOnce.Do(func() { close(pg.crashed) })
	})
	go e.frames(pg, pg.conn.Subscribe(pg.sess, "Page.screencastFrame", 64))

	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	type step struct {
		method string
		params any
		result any
	}
	run := func(steps ...step) error {
		for _, s := range steps {
			if err := pg.conn.Call(pg.sess, s.method, s.params, s.result); err != nil {
				return err
			}
		}
		return nil
	}
	// The frame is known before the script contexts are reported, which
	// Runtime.enable does: context tells the frame's own contexts by it.
	if err := run(step{"Inspector.enable", nil, nil}, step{"Page.enable", nil, nil}, step{"Page.getFrameTree", nil, &tree}); err != nil {
		return err
	}
	pg.frame = tree.FrameTree.Frame.ID
	err := run(
		step{"Runtime.enable", nil, nil},
		step{"Runtime.addBinding", map[string]any{"name": "slateHost"}, nil},
		step{"Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil},
	)
	if err != nil {
		return err
	}
	if err := e.resize(pg); err != nil {
		return err
	}
	if beforeDocument != nil {
		if err := beforeDocument(pg); err != nil {
			return err
		}
	}
	if err := e.kind.prepare(pg); err != nil {
		return err
	}
	err = pg.conn.Call(pg.sess, "Page.setDocumentContent",
		map[string]any{"frameId": pg.frame, "html": e.kind.html()}, nil)
	if err != nil {
		return err
	}
	select {
	case <-pg.ready:
	case <-pg.conn.Done():
		return browser.ErrClosed
	case <-time.After(15 * time.Second):
		return errors.New("slate: the page did not start")
	}

	if err := e.kind.start(pg); err != nil {
		return err
	}
	e.mu.Lock()
	focus := e.focus
	e.mu.Unlock()
	if err := e.eval(pg, nil, "slate.focus", focus); err != nil {
		return err
	}
	return pg.conn.Call(pg.sess, "Page.startScreencast", map[string]any{"format": "png", "everyNthFrame": 1}, nil)
}

// context notes a script context of the page's own frame and world. A frame
// inside the page has contexts too, and the binding is theirs to call as
// well: fromPage hears only the page's own.
func (pg *page) context(raw json.RawMessage) {
	var ev struct {
		Context struct {
			ID      int `json:"id"`
			AuxData struct {
				FrameID   string `json:"frameId"`
				IsDefault bool   `json:"isDefault"`
			} `json:"auxData"`
		} `json:"context"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	if ev.Context.AuxData.IsDefault && ev.Context.AuxData.FrameID == pg.frame {
		pg.own[ev.Context.ID] = true
	}
}

// resize makes the page as large as the block.
func (e *block) resize(pg *page) error {
	e.mu.Lock()
	w, h := e.cols*e.cellW, e.rows*e.cellH
	e.mu.Unlock()
	return pg.conn.Call(pg.sess, "Emulation.setDeviceMetricsOverride",
		map[string]any{"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false}, nil)
}

// fromPage handles one message from the page's script. It runs on the
// connection's reading goroutine, so a change is recorded before a later
// answer from the page reaches its caller.
func (e *block) fromPage(pg *page, raw json.RawMessage) {
	var call struct {
		Name    string `json:"name"`
		Payload string `json:"payload"`
		Context int    `json:"executionContextId"`
	}
	var msg struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &call) != nil || !pg.own[call.Context] {
		return
	}
	if json.Unmarshal([]byte(call.Payload), &msg) != nil {
		return
	}
	switch msg.Type {
	case "ready":
		pg.readyOnce.Do(func() { close(pg.ready) })
	case "blink":
		e.blinked.Store(true)
	default:
		e.kind.message(pg, msg.Type, []byte(call.Payload))
	}
}

// emit tells the watchers of an event and queues it for the host. A host
// that reads none loses the oldest news first.
func (e *block) emit(ev Event) {
	e.mu.Lock()
	fns := make([]func(Event), 0, len(e.watchers))
	for _, fn := range e.watchers {
		fns = append(fns, fn)
	}
	e.mu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
	for {
		select {
		case e.events <- ev:
			return
		default:
		}
		select {
		case <-e.events:
		default:
		}
	}
}

// Events delivers what the block reports: for an Editor Changed, Named,
// Followed, Restarted and Failed, and for a Viewer Loaded, Followed,
// Hovered, Scrolled, Blocked, Restarted and Failed. A host need not read
// it. The channel holds the newest 64 events.
func (e *block) Events() <-chan Event { return e.events }

// Watch calls fn with every event from now on, besides queueing it for
// Events, and returns a function that ends that. It serves a second
// observer, such as a program that follows the document from outside the
// host. fn runs on the block's own goroutines: it must return quickly and
// must not call the block.
func (e *block) Watch(fn func(Event)) (stop func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.watchers == nil {
		e.watchers = map[int]func(Event){}
	}
	e.watchID++
	id := e.watchID
	e.watchers[id] = fn
	return func() {
		e.mu.Lock()
		delete(e.watchers, id)
		e.mu.Unlock()
	}
}

// work carries out the queued calls one at a time.
func (e *block) work() {
	for {
		select {
		case f := <-e.queue:
			f()
		case <-e.done:
			return
		}
	}
}

// post queues a call that returns nothing to the host. A failure is reported
// as a Failed event, except when the browser has gone: then a restart is on
// its way and reports for itself.
func (e *block) post(op string, f func(pg *page) error) {
	run := func() {
		if err := f(e.pg.Load()); err != nil && !errors.Is(err, browser.ErrClosed) {
			e.emit(Failed{Op: op, Err: err})
		}
	}
	e.touched.Store(true)
	select {
	case e.queue <- run:
	case <-e.done:
	}
}

// ask queues a call and waits for its result.
func ask[T any](ctx context.Context, of cored, f func(pg *page) (T, error)) (T, error) {
	e := of.core()
	type result struct {
		v   T
		err error
	}
	var zero T
	ch := make(chan result, 1)
	run := func() {
		v, err := f(e.pg.Load())
		ch <- result{v, err}
	}
	e.touched.Store(true)
	select {
	case e.queue <- run:
	case <-e.done:
		return zero, ErrClosed
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	select {
	case r := <-ch:
		return r.v, r.err
	case <-e.done:
		return zero, ErrClosed
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// watch waits for the page to stop and queues its restart.
func (e *block) watch(pg *page) {
	select {
	case <-pg.conn.Done():
	case <-pg.crashed:
	case <-e.done:
		return
	}
	e.post("restart", func(*page) error {
		e.restart(pg)
		return nil
	})
}

// restart opens a new page in place of old, in a new browser when the old
// one has gone.
func (e *block) restart(old *page) {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			case <-e.done:
				return
			}
		}
		var br *browser.Browser
		if br, err = replace(old.br, e.browserPath); err != nil {
			continue
		}
		if br == old.br {
			br.ClosePage(old.target, old.sess) // the browser lives; only the page crashed
		}
		var pg *page
		if pg, err = e.open(br); err != nil {
			continue
		}
		e.pg.Store(pg)
		e.Invalidate()
		go e.watch(pg)
		e.emit(Restarted{})
		return
	}
	e.emit(Failed{Op: "restart", Err: err})
}

// eval calls a function in the page with JSON arguments and decodes its
// return value into out, which may be nil.
func (e *block) eval(pg *page, out any, fn string, args ...any) error {
	parts := make([]string, len(args))
	for i, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return err
		}
		parts[i] = string(b)
	}
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := pg.conn.Call(pg.sess, "Runtime.evaluate", map[string]any{
		"expression":    fn + "(" + strings.Join(parts, ",") + ")",
		"returnByValue": true,
		"awaitPromise":  true,
	}, &res)
	if err != nil {
		return err
	}
	if res.Exception != nil {
		// The description is "Error: the message" and then the stack.
		msg, _, _ := strings.Cut(res.Exception.Exception.Description, "\n")
		if msg = strings.TrimPrefix(msg, "Error: "); msg == "" {
			msg = res.Exception.Text
		}
		return fmt.Errorf("%s: %s", strings.TrimPrefix(fn, "slate."), msg)
	}
	if out == nil || len(res.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(res.Result.Value, out)
}

// get queues a call of a page function and waits for what it returns.
func get[T any](ctx context.Context, of cored, fn string, args ...any) (T, error) {
	e := of.core()
	return ask(ctx, e, func(pg *page) (T, error) {
		var v T
		err := e.eval(pg, &v, fn, args...)
		return v, err
	})
}

// Focus shows or hides the cursor. An editor without focus reveals no
// Markdown syntax.
func (e *block) Focus(on bool) {
	e.mu.Lock()
	e.focus = on
	e.mu.Unlock()
	e.post("Focus", func(pg *page) error { return e.eval(pg, nil, "slate.focus", on) })
}

// SetTheme changes colours and fonts. Empty fields keep what they were.
func (e *block) SetTheme(t Theme) {
	vars := t.Properties()
	e.mu.Lock()
	maps.Copy(e.theme, vars)
	e.mu.Unlock()
	e.post("SetTheme", func(pg *page) error {
		return e.eval(pg, nil, "slate.configure", map[string]any{"theme": vars})
	})
}

// Screenshot returns the block's current frame as a PNG.
func (e *block) Screenshot(ctx context.Context) ([]byte, error) {
	return ask(ctx, e, func(pg *page) ([]byte, error) {
		var res struct {
			Data []byte `json:"data"`
		}
		err := pg.conn.Call(pg.sess, "Page.captureScreenshot", map[string]any{"format": "png"}, &res)
		return res.Data, err
	})
}

// Close closes the block's page. The browser stops with the last block,
// unless Warm keeps it.
func (e *block) Close() error {
	var err error
	e.close.Do(func() {
		close(e.done)
		if pg := e.pg.Load(); pg != nil {
			pg.br.ClosePage(pg.target, pg.sess)
		}
		err = release()
	})
	return err
}
