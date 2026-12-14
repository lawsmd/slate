package mail

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, name string) *Message {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "testdata", "mail", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := Parse(f)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

func TestParseAlternativeWithRelatedPictures(t *testing.T) {
	m := parse(t, "newsletter.eml")
	if m.Subject != "Spring on the water – issue 42" || m.ID != "letter-42@harbour.example" {
		t.Errorf("subject %q, ID %q", m.Subject, m.ID)
	}
	if len(m.From) != 1 || m.From[0] != (Address{"The Harbour Letter", "letter@harbour.example"}) {
		t.Errorf("from: %+v", m.From)
	}
	if want := time.Date(2026, 3, 3, 8, 15, 0, 0, time.UTC); !m.Date.Equal(want) {
		t.Errorf("date: %v", m.Date)
	}
	if !strings.Contains(m.HTML, "The regatta returns") || !strings.Contains(m.HTML, "Issue 42 &middot; March") {
		t.Errorf("the HTML body is not the message's: %.200q", m.HTML)
	}
	if !strings.HasPrefix(m.Text, "The Harbour Letter, issue 42") || m.Flowed {
		t.Errorf("the plain body: %.80q, flowed %v", m.Text, m.Flowed)
	}
	if len(m.Parts) != 2 {
		t.Fatalf("parts: %+v", m.Parts)
	}
	for _, p := range m.Parts {
		if !p.Inline || !p.Embedded || p.Type != "image/png" {
			t.Errorf("part %q: inline %v, embedded %v, type %s", p.Name, p.Inline, p.Embedded, p.Type)
		}
	}
	_, data, err := m.Part(context.Background(), "logo@harbour.example")
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 120 || cfg.Height != 40 {
		t.Errorf("the logo: %+v, %v", cfg, err)
	}
	if _, _, err := m.Part(context.Background(), "none@harbour.example"); err == nil {
		t.Error("a part that is not there was found")
	}
	if v := m.View(); v.HTML != m.HTML || v.Part == nil {
		t.Error("the view of a message whose pictures are all named is not its HTML")
	}
}

func TestParseFlowedText(t *testing.T) {
	m := parse(t, "reply.eml")
	if m.HTML != "" || !m.Flowed || m.DelSp {
		t.Errorf("HTML %q, flowed %v, delsp %v", m.HTML, m.Flowed, m.DelSp)
	}
	if !strings.Contains(m.Text, "the café by the lock in the diary, \n") || !strings.Contains(m.Text, "\n-- \nGrace Hopper") {
		t.Errorf("the text: %q", m.Text)
	}
	if v := m.View(); v.HTML != "" || v.Text != m.Text || !v.Flowed {
		t.Errorf("the view: %+v", v)
	}
}

func TestParseMixed(t *testing.T) {
	m := parse(t, "report.eml")
	if !strings.HasSuffix(m.Subject, " minutes") || strings.Contains(m.Subject, "=?") {
		t.Errorf("subject %q", m.Subject)
	}
	if len(m.Cc) != 1 || m.Cc[0].Address != "ada@example.com" {
		t.Errorf("cc: %+v", m.Cc)
	}
	// The text after the files follows the HTML.
	if !strings.Contains(m.HTML, "The minutes are attached.") || !strings.Contains(m.HTML, "<pre") ||
		!strings.Contains(m.HTML, "Sent from the harbour office.") {
		t.Errorf("the HTML: %q", m.HTML)
	}
	if len(m.Parts) != 2 {
		t.Fatalf("parts: %+v", m.Parts)
	}
	file, photo := m.Parts[0], m.Parts[1]
	if file.Name != "minutes.pdf" || file.Type != "application/pdf" || file.Inline || file.Embedded ||
		!bytes.HasPrefix(file.Data, []byte("%PDF")) {
		t.Errorf("the file: %+v", file)
	}
	if photo.Name != "pontoon.png" || !photo.Inline || photo.Embedded || photo.ContentID == "" {
		t.Errorf("the photograph: name %q, inline %v, embedded %v, ID %q", photo.Name, photo.Inline, photo.Embedded, photo.ContentID)
	}
	// A picture the HTML does not name is shown after the text.
	v := m.View()
	if !strings.Contains(v.HTML, `<img src="cid:part-2@slate.invalid"`) {
		t.Errorf("the view does not show the photograph: %q", v.HTML[len(m.HTML):])
	}
	if _, data, err := v.Part(context.Background(), "part-2@slate.invalid"); err != nil || len(data) == 0 {
		t.Errorf("the photograph by its made-up name: %d bytes, %v", len(data), err)
	}
}

func TestParseReadsAroundWhatIsWrong(t *testing.T) {
	m := parse(t, "broken.eml")
	if !strings.Contains(m.Text, "港の事務所から。") {
		t.Errorf("the text of a message cut short: %q", m.Text)
	}
	// The header line with no value is read as more of the subject.
	if !strings.HasPrefix(m.Subject, "half a message") || len(m.From) != 1 || m.From[0].Name != "someone" {
		t.Errorf("subject %q, from %+v", m.Subject, m.From)
	}
	if len(m.Problems) == 0 {
		t.Error("a broken message has no problems")
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

func TestParseRefusesAHugeMessage(t *testing.T) {
	if _, err := Parse(endless{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a message without end: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	names, _ := filepath.Glob(filepath.Join("..", "testdata", "mail", "*.eml"))
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if m, err := Parse(bytes.NewReader(raw)); err == nil {
			m.View()
		}
	})
}

func TestFetcher(t *testing.T) {
	var got http.Header
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1"})
			http.Redirect(w, r, "/picture.png", http.StatusFound)
		case "/picture.png":
			got = r.Header.Clone()
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("0123456789"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer web.Close()
	ctx := context.Background()

	// The test's server is on this machine, which a Fetcher does not reach.
	var guarded Fetcher
	if _, _, err := guarded.Fetch(ctx, web.URL+"/picture.png"); !errors.Is(err, errPrivate) {
		t.Fatalf("an address of this machine: %v", err)
	}
	for _, address := range []string{"file:///etc/passwd", "ftp://example.com/a.png", "cid:logo"} {
		if _, _, err := guarded.Fetch(ctx, address); err == nil {
			t.Errorf("%s was fetched", address)
		}
	}

	open := Fetcher{Private: true}
	mime, data, err := open.Fetch(ctx, web.URL+"/moved")
	if err != nil || mime != "image/png" || string(data) != "0123456789" {
		t.Fatalf("a picture behind a redirect: %s, %q, %v", mime, data, err)
	}
	if got.Get("Referer") != "" || got.Get("Cookie") != "" {
		t.Errorf("the request told the server more than it asked: referer %q, cookie %q", got.Get("Referer"), got.Get("Cookie"))
	}
	if _, _, err := open.Fetch(ctx, web.URL+"/none.png"); err == nil {
		t.Error("a picture that is not there was fetched")
	}
	small := Fetcher{Private: true, MaxBytes: 4}
	if _, _, err := small.Fetch(ctx, web.URL+"/picture.png"); err == nil {
		t.Error("a picture past the limit was fetched")
	}
}
