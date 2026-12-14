// Package mail reads a mail message as it arrives, in the form of RFC 5322
// with MIME parts, and gives what a slate.Viewer shows of it: the body as
// HTML or as text, and the pictures the HTML names. It also has a Fetcher
// for the pictures a message has on the web.
//
// A host that has its own parser fills in a slate.Message itself and needs
// nothing from this package. Package slate does not import it.
package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	netmail "net/mail"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/jhillyerd/enmime/v2"

	"github.com/lawsmd/slate"
)

const (
	// MaxBytes is the largest message Parse reads.
	MaxBytes = 64 << 20
	// MaxParts is the most MIME parts Parse reads of one message.
	MaxParts = 500
)

// ErrTooLarge is the error of Parse for a message past MaxBytes.
var ErrTooLarge = errors.New("mail: the message is too large to read")

// Address is one mailbox in a header such as From.
type Address struct {
	Name    string
	Address string
}

// Part is something a message carries besides its text: a file, or a
// picture that its HTML shows.
type Part struct {
	// Name is the file's name, empty when the message gives none.
	Name string
	// Type is the media type, such as "application/pdf".
	Type string
	// ContentID is what the message's HTML names the part by, in an address
	// such as "cid:logo@example". Parse gives an inline picture that has
	// none a made-up one.
	ContentID string
	// Inline says the message means the part to be shown with its text and
	// not offered as a file.
	Inline bool
	// Embedded says the message's HTML shows the part. A host leaves such a
	// part out of its list of attachments.
	Embedded bool
	Data     []byte
}

// Message is one parsed mail message.
type Message struct {
	Subject                    string
	From, To, Cc, Bcc, ReplyTo []Address
	// Date is the zero time when the message has none that can be read.
	Date time.Time
	// ID is the Message-ID without its angle brackets.
	ID string
	// Header holds every header field, as decoded text.
	Header textproto.MIMEHeader

	// HTML is the text/html body, converted to UTF-8. It is as the sender
	// wrote it and is not safe to show anywhere but in a slate.Viewer.
	HTML string
	// Text is the text/plain body, converted to UTF-8.
	Text string
	// Flowed and DelSp are the format=flowed and delsp=yes parameters of the
	// plain body.
	Flowed, DelSp bool
	// Parts are the message's files and pictures, in the message's order.
	Parts []Part
	// Problems says what was wrong with the message and was read around.
	Problems []string
}

var parser = enmime.NewParser(
	enmime.SkipMalformedParts(true),
	enmime.DisableTextConversion(true),
	enmime.MaxMIMEParts(MaxParts),
	enmime.MultipartWOBoundaryAsSinglePart(true),
	enmime.SetReadPartErrorPolicy(enmime.AllowCorruptTextPartErrorPolicy),
)

// Parse reads one message. It reads around what is wrong with a message
// where it can, and says so in Problems: mail from the world is often
// malformed. The error is for a message it can make nothing of.
func Parse(r io.Reader) (*Message, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxBytes {
		return nil, ErrTooLarge
	}
	env, err := parser.ReadEnvelope(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("mail: %w", err)
	}
	m := &Message{Header: textproto.MIMEHeader{}}
	for _, key := range env.GetHeaderKeys() {
		m.Header[key] = env.GetHeaderValues(key)
	}
	m.Subject = env.GetHeader("Subject")
	m.ID = strings.Trim(strings.TrimSpace(env.GetHeader("Message-ID")), "<>")
	m.Date, _ = env.Date()
	for name, into := range map[string]*[]Address{
		"From": &m.From, "To": &m.To, "Cc": &m.Cc, "Bcc": &m.Bcc, "Reply-To": &m.ReplyTo,
	} {
		list, _ := env.AddressList(name)
		for _, a := range list {
			*into = append(*into, Address{Name: a.Name, Address: a.Address})
		}
		if len(list) == 0 {
			// A header that is no list of addresses is still worth showing.
			if text := strings.TrimSpace(env.GetHeader(name)); text != "" {
				*into = append(*into, plainAddress(text))
			}
		}
	}

	b := m.read(env.Root, 0)
	m.HTML, m.Text, m.Flowed, m.DelSp = b.html, b.text, b.flowed, b.delsp
	for i := range m.Parts {
		p := &m.Parts[i]
		p.Embedded = p.ContentID != "" && names(m.HTML, p.ContentID)
	}
	for _, e := range env.Errors {
		m.Problems = append(m.Problems, e.Error())
	}
	return m, nil
}

// plainAddress reads a header that Parse could not read as a list.
func plainAddress(text string) Address {
	if a, err := netmail.ParseAddress(text); err == nil {
		return Address{Name: a.Name, Address: a.Address}
	}
	return Address{Name: text}
}

// body is the text of a message, or of one part of it.
type body struct {
	html, text    string
	hasText       bool
	flowed, delsp bool
}

// read returns the text that p and the parts inside it hold, and adds every
// other part to m.Parts.
func (m *Message) read(p *enmime.Part, depth int) body {
	if p == nil || depth > 40 {
		return body{}
	}
	kind := strings.ToLower(p.ContentType)
	attached := strings.EqualFold(p.Disposition, "attachment")
	switch {
	case strings.HasPrefix(kind, "multipart/") && p.FirstChild != nil:
		var out body
		for c := p.FirstChild; c != nil; c = c.NextSibling {
			b := m.read(c, depth+1)
			if kind == "multipart/alternative" {
				// Each part is the whole message in one form, the plainest
				// first. One of each kind is kept.
				if b.html != "" {
					out.html = b.html
				}
				if b.hasText {
					out.text, out.hasText, out.flowed, out.delsp = b.text, true, b.flowed, b.delsp
				}
				continue
			}
			// The parts follow one another: a text, a file, more text.
			switch {
			case b.html != "" && out.html == "" && out.hasText:
				out.html = pre(out.text) + b.html
			case b.html != "":
				out.html += b.html
			case b.hasText && out.html != "":
				out.html += pre(b.text)
			}
			if b.hasText {
				if out.hasText {
					out.text += "\n" + b.text
					out.flowed = out.flowed && b.flowed
				} else {
					out.text, out.hasText, out.flowed, out.delsp = b.text, true, b.flowed, b.delsp
				}
			}
		}
		return out
	case kind == "text/html" && !attached:
		return body{html: string(p.Content)}
	case (kind == "text/plain" || kind == "") && !attached && p.FileName == "":
		// A parameter that cannot be read leaves the others readable.
		_, params, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		return body{
			text: string(p.Content), hasText: true,
			flowed: strings.EqualFold(params["format"], "flowed"),
			delsp:  strings.EqualFold(params["delsp"], "yes"),
		}
	}
	part := Part{
		Name:      p.FileName,
		Type:      kind,
		ContentID: strings.Trim(strings.TrimSpace(p.ContentID), "<>"),
		Inline:    !attached && (strings.EqualFold(p.Disposition, "inline") || p.ContentID != ""),
		Data:      p.Content,
	}
	if part.Type == "" {
		part.Type = "application/octet-stream"
	}
	if part.Inline && part.ContentID == "" && strings.HasPrefix(kind, "image/") {
		part.ContentID = fmt.Sprintf("part-%d@slate.invalid", len(m.Parts)+1)
	}
	m.Parts = append(m.Parts, part)
	return body{}
}

// pre returns plain text as HTML that keeps its lines.
func pre(text string) string {
	return `<pre style="white-space: pre-wrap; font: inherit">` + html.EscapeString(text) + `</pre>`
}

// names reports whether HTML names a part by its Content-ID.
func names(doc, cid string) bool {
	return strings.Contains(doc, "cid:"+cid) || strings.Contains(doc, "cid:"+url.PathEscape(cid))
}

// Part returns the picture that the message's HTML names by a Content-ID.
// It is a slate.Message's Part.
func (m *Message) Part(_ context.Context, cid string) (mime string, data []byte, err error) {
	for _, p := range m.Parts {
		if p.ContentID != "" && strings.EqualFold(p.ContentID, cid) {
			return p.Type, p.Data, nil
		}
	}
	return "", nil, fmt.Errorf("mail: the message has no part named %q", cid)
}

// View returns the message as a slate.Viewer shows it. An inline picture
// that the HTML does not name is shown after the text, as mail programs
// show it.
func (m *Message) View() slate.Message {
	doc := m.HTML
	if doc != "" {
		for _, p := range m.Parts {
			if p.Inline && !p.Embedded && p.ContentID != "" && strings.HasPrefix(p.Type, "image/") {
				doc += `<p><img src="cid:` + html.EscapeString(url.PathEscape(p.ContentID)) + `" alt="` +
					html.EscapeString(p.Name) + `" style="max-width: 100%"></p>`
			}
		}
	}
	return slate.Message{HTML: doc, Text: m.Text, Flowed: m.Flowed, DelSp: m.DelSp, Part: m.Part}
}
