// Package serve gives the editor's page to a browser tab on this machine and
// holds the document the tab edits. It is the counterpart of slate.Editor for
// a browser the user opened: the tab takes keys and draws by itself, the page
// posts its messages to the server, and the server sends its calls down an
// event stream. See web/src/served.ts.
//
// The server listens on the loopback address alone, at a port the system
// picks, and every path starts with a token made at random. It refuses a
// request whose Host is not its own address, and one another site's page
// made. The page's policy lets it load nothing and reach no server but this.
package serve

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lawsmd/slate"
)

// ErrNoTab is returned by a call that needs the page while no tab is
// connected.
var ErrNoTab = errors.New("no browser tab has the document open")

// ErrClosed is returned by calls on a server after Close.
var ErrClosed = errors.New("serve: the server is closed")

// maxMessage is the longest message the server reads from the page. The page
// sends the whole document with each change.
const maxMessage = 64 << 20

// callWait is how long the server waits for the page to answer a call.
var callWait = 5 * time.Second

// Options describes the document a server starts with.
type Options struct {
	Markdown string
	// Target is how the document is read: "markdown" or "text".
	Target string
	// Name is the title above the text, which the user can edit. Empty
	// shows none.
	Name  string
	Theme slate.Theme
}

// State is what the tab shows about the file: its name in the tab's title,
// whether the text is saved, and whether the file changed on disk under
// unsaved text.
type State struct {
	Title    string `json:"title"`
	Saved    bool   `json:"saved"`
	Conflict bool   `json:"conflict"`
}

// Signal is something the tab did that is not a change to the text.
type Signal int

const (
	Attached Signal = iota // a tab connected and has the document
	Detached               // the tab closed or lost its connection
	Save                   // the user pressed ctrl+s
	KeepText               // the user chose the tab's text over the file's
	LoadFile               // the user chose the file's text over the tab's
)

// stream is one tab's event stream.
type stream struct {
	mu    sync.Mutex
	queue [][]byte
	wake  chan struct{} // holds one token while the queue is not empty
	done  chan struct{} // closed when the stream is to end
	once  sync.Once
}

func newStream() *stream {
	return &stream{wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (st *stream) send(event []byte) {
	st.mu.Lock()
	st.queue = append(st.queue, event)
	st.mu.Unlock()
	select {
	case st.wake <- struct{}{}:
	default:
	}
}

func (st *stream) take() [][]byte {
	st.mu.Lock()
	defer st.mu.Unlock()
	events := st.queue
	st.queue = nil
	return events
}

func (st *stream) end() { st.once.Do(func() { close(st.done) }) }

// answer is what the page made of a call.
type answer struct {
	value json.RawMessage
	err   string
}

// Server serves one document to one tab at a time.
type Server struct {
	ln     net.Listener
	http   *http.Server
	token  string
	hosts  map[string]bool // the Host values the server answers to
	page   []byte
	policy string

	signals chan Signal

	mu        sync.Mutex
	doc       string
	head      int
	rev       uint64 // the document's revision
	revBase   uint64 // the revision at which the page in the tab loaded
	opening   bool   // the page has yet to report the text it was opened with
	stale     bool   // the text changed here while no tab could take it
	theme     map[string]string
	target    string
	name      string
	state     State
	active    string             // the id of the tab that has the document
	streams   map[string]*stream // by tab id
	retired   map[string]bool    // tabs another tab took the document from
	calls     map[int]chan answer
	nextCall  int
	watchers  map[int]func(slate.Event)
	nextWatch int
	closed    bool
}

// Start listens and returns the server. The caller closes it.
func Start(opts Options) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		ln.Close()
		return nil, err
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	page := slate.Page()
	policy, err := policyFor(page)
	if err != nil {
		ln.Close()
		return nil, err
	}
	s := &Server{
		ln:       ln,
		token:    hex.EncodeToString(raw),
		hosts:    map[string]bool{"127.0.0.1:" + port: true, "localhost:" + port: true},
		page:     []byte(page),
		policy:   policy,
		signals:  make(chan Signal, 64),
		doc:      opts.Markdown,
		theme:    opts.Theme.Properties(),
		target:   opts.Target,
		name:     opts.Name,
		state:    State{Saved: true},
		streams:  map[string]*stream{},
		retired:  map[string]bool{},
		calls:    map[int]chan answer{},
		watchers: map[int]func(slate.Event){},
	}
	mux := http.NewServeMux()
	base := "/" + s.token + "/"
	mux.HandleFunc("GET "+base+"{$}", s.servePage)
	mux.HandleFunc("GET "+base+"events", s.serveEvents)
	mux.HandleFunc("POST "+base+"message", s.serveMessage)
	s.http = &http.Server{Handler: s.guard(mux), ReadHeaderTimeout: 10 * time.Second}
	go s.http.Serve(ln)
	return s, nil
}

// policyFor returns the Content-Security-Policy for the page: it may run the
// one script it holds, named by its hash, and reach the server it came from.
func policyFor(page string) (string, error) {
	const open, shut = "<script>", "</script>"
	from := strings.Index(page, open)
	to := strings.LastIndex(page, shut)
	if from < 0 || to < from {
		return "", errors.New("serve: the page has no script")
	}
	sum := sha256.Sum256([]byte(page[from+len(open) : to]))
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'self'; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'", nil
}

// URL returns the address a browser opens.
func (s *Server) URL() string {
	return "http://" + s.ln.Addr().String() + "/" + s.token + "/"
}

// Signals delivers what the tab did besides changing the text.
func (s *Server) Signals() <-chan Signal { return s.signals }

func (s *Server) signal(sig Signal) {
	select {
	case s.signals <- sig:
	default: // nobody reads them
	}
}

// guard refuses a request that names another host, which a page that rebound
// its own name to this address would send, and one made by another site.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hosts[r.Host] {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// A link to the page may stand anywhere. Nothing else is for another site.
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
			if r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Method != http.MethodGet {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) servePage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", s.policy)
	w.Write(s.page)
}

// serveEvents is a tab's event stream. It lasts until the tab closes it,
// another tab takes the document, or the server closes.
func (s *Server) serveEvents(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("tab")
	flusher, ok := w.(http.Flusher)
	if id == "" || !ok {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	write := func(event []byte) {
		fmt.Fprintf(w, "data: %s\n\n", event)
		flusher.Flush()
	}

	st := newStream()
	s.mu.Lock()
	if s.closed || s.retired[id] {
		kind := "gone"
		if s.closed {
			kind = "closed"
		}
		s.mu.Unlock()
		write(event(map[string]any{"kind": kind}))
		return
	}
	if old := s.streams[id]; old != nil {
		old.end() // the tab connected again
	}
	s.streams[id] = st
	back := id == s.active
	s.mu.Unlock()
	// The page waits for the stream to open before it posts.
	flusher.Flush()
	if back {
		s.signal(Attached)
	}

	defer func() {
		s.mu.Lock()
		mine := s.streams[id] == st
		if mine {
			delete(s.streams, id)
		}
		left := mine && id == s.active
		s.mu.Unlock()
		if left {
			s.signal(Detached)
		}
	}()
	for {
		select {
		case <-st.wake:
			for _, e := range st.take() {
				write(e)
			}
		case <-st.done:
			for _, e := range st.take() {
				write(e)
			}
			return
		case <-r.Context().Done():
			return
		}
	}
}

func event(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}

// message is what the page posts: the messages of web/src/host.ts, and those
// that only a served page sends.
type message struct {
	Type   string          `json:"type"`
	ID     int             `json:"id"`
	Name   string          `json:"name"`
	Rev    uint64          `json:"rev"`
	Origin string          `json:"origin"`
	Head   int             `json:"head"`
	Doc    *string         `json:"doc"`
	Call   int             `json:"call"`
	Value  json.RawMessage `json:"value"`
	Error  string          `json:"error"`
}

func (s *Server) serveMessage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("tab")
	// Another site's page cannot send this type without asking first.
	if id == "" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
	var msg message
	if err != nil || json.Unmarshal(body, &msg) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.handle(id, msg) {
		http.Error(w, "another tab has the document", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handle carries out one message from the tab id. It reports false for a tab
// that does not have the document.
func (s *Server) handle(id string, msg message) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	if msg.Type == "ready" {
		s.open(id)
		s.mu.Unlock()
		s.signal(Attached)
		return true
	}
	if id != s.active {
		s.mu.Unlock()
		return false
	}
	var emit slate.Event
	var sig Signal = -1
	switch msg.Type {
	case "change":
		s.rev = s.revBase + msg.Rev
		if s.opening {
			// The page has yet to show the document. Its first change from
			// the host is that document. A key pressed before it changed an
			// empty page, and the document replaces what it typed.
			s.opening = msg.Origin != "host"
			break
		}
		s.head = msg.Head
		if msg.Doc != nil {
			s.doc = *msg.Doc
		}
		emit = slate.Changed{Rev: s.rev, Origin: msg.Origin}
	case "resume":
		// The stream broke and is back. The page has what it had; the text
		// here may have been replaced since.
		if s.stale || s.revBase+msg.Rev != s.rev {
			s.revBase = s.rev - min(msg.Rev, s.rev)
			s.stale = false
			s.sendLocked("setMarkdown", s.doc, s.head)
		}
		s.sendLocked("configure", map[string]any{"theme": maps.Clone(s.theme), "name": s.name})
		s.stateLocked()
	case "result":
		if ch := s.calls[msg.Call]; ch != nil {
			delete(s.calls, msg.Call)
			ch <- answer{msg.Value, msg.Error}
		}
	case "name":
		if msg.Name != "" {
			emit = slate.Named{Name: msg.Name}
		}
	case "save":
		sig = Save
	case "keep":
		sig = KeepText
	case "load":
		sig = LoadFile
	case "mentions", "links", "linked":
		// A file on its own has no people to mention and no notes to link.
		s.sendLocked("resolve", msg.ID, []any{})
	case "asset":
		s.sendLocked("resolve", msg.ID, nil)
	}
	var watchers []func(slate.Event)
	if emit != nil {
		for _, fn := range s.watchers {
			watchers = append(watchers, fn)
		}
	}
	s.mu.Unlock()
	for _, fn := range watchers {
		fn(emit)
	}
	if sig >= 0 {
		s.signal(sig)
	}
	return true
}

// open gives the document to the tab id, whose page has just loaded, and
// takes it from the tab that had it. The caller holds the lock.
func (s *Server) open(id string) {
	if s.active != id {
		if old := s.streams[s.active]; old != nil {
			old.send(event(map[string]any{"kind": "gone"}))
			old.end()
			delete(s.streams, s.active)
		}
		if s.active != "" {
			s.retired[s.active] = true
		}
		s.active = id
		s.failCallsLocked("another tab took the document")
	}
	// The page counts revisions from when it loaded.
	s.revBase, s.stale = s.rev, false
	settings := map[string]any{"theme": maps.Clone(s.theme)}
	if s.target != "" {
		settings["target"] = s.target
	}
	if s.name != "" {
		settings["name"] = s.name
	}
	s.sendLocked("configure", settings)
	s.opening = s.doc != ""
	if s.opening {
		s.sendLocked("setMarkdown", s.doc, s.head, true)
	}
	s.sendLocked("focus", true)
	s.stateLocked()
}

// sendLocked calls a function of the page's and wants no answer. Without a
// tab it does nothing. The caller holds the lock.
func (s *Server) sendLocked(fn string, args ...any) {
	if st := s.streams[s.active]; st != nil {
		st.send(event(map[string]any{"kind": "call", "fn": fn, "args": args}))
	}
}

func (s *Server) stateLocked() {
	if st := s.streams[s.active]; st != nil {
		st.send(event(struct {
			Kind string `json:"kind"`
			State
		}{"state", s.state}))
	}
}

func (s *Server) failCallsLocked(reason string) {
	for id, ch := range s.calls {
		delete(s.calls, id)
		ch <- answer{err: reason}
	}
}

// call calls a function of the page's and decodes what it returns into
// result, which may be nil.
func (s *Server) call(ctx context.Context, result any, fn string, args ...any) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	st := s.streams[s.active]
	if st == nil {
		s.mu.Unlock()
		return ErrNoTab
	}
	if args == nil {
		args = []any{} // the page spreads the list, and cannot spread null
	}
	s.nextCall++
	id := s.nextCall
	ch := make(chan answer, 1)
	s.calls[id] = ch
	st.send(event(map[string]any{"kind": "call", "fn": fn, "args": args, "call": id}))
	s.mu.Unlock()

	wait := time.NewTimer(callWait)
	defer wait.Stop()
	forget := func() {
		s.mu.Lock()
		delete(s.calls, id)
		s.mu.Unlock()
	}
	select {
	case a := <-ch:
		if a.err != "" {
			return errors.New(a.err)
		}
		if result == nil || len(a.value) == 0 {
			return nil
		}
		return json.Unmarshal(a.value, result)
	case <-ctx.Done():
		forget()
		return ctx.Err()
	case <-wait.C:
		forget()
		return errors.New("the browser tab did not answer")
	case <-st.done:
		forget()
		return ErrNoTab
	}
}

// Connected reports whether a tab has the document and can be reached.
func (s *Server) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[s.active] != nil
}

// Text returns the document as the page last reported it, with its
// revision. The page sends the text with every change.
func (s *Server) Text() (markdown string, rev uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doc, s.rev
}

// Snapshot returns the document with its revision and, while a tab is
// connected, the user's selection and each writer's text.
func (s *Server) Snapshot(ctx context.Context) (slate.Snapshot, error) {
	var snap slate.Snapshot
	s.mu.Lock()
	base := s.revBase
	s.mu.Unlock()
	err := s.call(ctx, &snap, "read")
	if errors.Is(err, ErrNoTab) {
		snap.Markdown, snap.Rev = s.Text()
		return snap, nil
	}
	snap.Rev += base
	return snap, err
}

// Edit replaces one piece of the document as slate.Editor.Edit does. It needs
// a connected tab: the page finds the text, keeps the user's cursor and marks
// what was written.
func (s *Server) Edit(ctx context.Context, edit slate.Edit, origin string) (uint64, error) {
	s.mu.Lock()
	base := s.revBase
	s.mu.Unlock()
	arg := map[string]any{"old": edit.Old, "new": edit.New, "own": edit.Own}
	if edit.IfRev != 0 {
		if edit.IfRev < base {
			return 0, fmt.Errorf("the document has changed since revision %d; read it again", edit.IfRev)
		}
		arg["ifRev"] = edit.IfRev - base
	}
	var rev uint64
	if err := s.call(ctx, &rev, "edit", arg, origin); err != nil {
		if errors.Is(err, ErrNoTab) {
			return 0, fmt.Errorf("%w; open %s", err, s.URL())
		}
		return 0, err
	}
	return base + rev, nil
}

// Watch calls fn for each change to the text and each name the user gives
// the document, until stop is called. fn must not call back into the server.
func (s *Server) Watch(fn func(slate.Event)) (stop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextWatch++
	id := s.nextWatch
	s.watchers[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.watchers, id)
		s.mu.Unlock()
	}
}

// Target returns the name of the target the document is written for.
func (s *Server) Target() string {
	if s.target == "" {
		return "markdown"
	}
	return s.target
}

// SetMarkdown replaces the document. A tab that is connected reports the
// change with the origin "host". Without one the text is kept for the next
// tab.
func (s *Server) SetMarkdown(markdown string) {
	s.mu.Lock()
	if s.streams[s.active] != nil {
		s.sendLocked("setMarkdown", markdown)
		s.mu.Unlock()
		return
	}
	s.doc, s.head, s.stale = markdown, 0, true
	s.rev++
	rev := s.rev
	var watchers []func(slate.Event)
	for _, fn := range s.watchers {
		watchers = append(watchers, fn)
	}
	s.mu.Unlock()
	for _, fn := range watchers {
		fn(slate.Changed{Rev: rev, Origin: "host"})
	}
}

// SetTheme changes colours and fonts. Empty fields keep what they were.
func (s *Server) SetTheme(t slate.Theme) {
	vars := t.Properties()
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.Copy(s.theme, vars)
	s.sendLocked("configure", map[string]any{"theme": vars})
}

// SetName sets the title above the text.
func (s *Server) SetName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.name = name
	s.sendLocked("configure", map[string]any{"name": name})
}

// SetState tells the tab what to show about the file.
func (s *Server) SetState(state State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == state {
		return
	}
	s.state = state
	s.stateLocked()
}

// Close tells the tab the server has stopped, and stops it.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	for id, st := range s.streams {
		st.send(event(map[string]any{"kind": "closed"}))
		st.end()
		delete(s.streams, id)
	}
	s.failCallsLocked(ErrClosed.Error())
	s.mu.Unlock()
	// The streams end once they have written the last event.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		return s.http.Close()
	}
	return nil
}
