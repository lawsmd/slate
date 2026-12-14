package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/bubble"
	"github.com/lawsmd/slate/internal/launch"
	"github.com/lawsmd/slate/mail"
)

// readMail reads a message from a file as it arrived, with its headers and
// MIME parts: an .eml file.
func readMail(path string) (*mail.Message, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	msg, err := mail.Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return msg, nil
}

// shotMail renders a message and writes the viewer's frame as a PNG, as
// shot does for a document. With remote it fetches the message's pictures
// from the web.
func shotMail(path, out string, cols, rows int, remote bool, theme slate.Theme) error {
	msg, err := readMail(path)
	if err != nil {
		return err
	}
	start := time.Now()
	fetcher := &mail.Fetcher{}
	v, err := slate.NewViewer(slate.ViewerOptions{Theme: theme, Cols: cols, Rows: rows, Remote: fetcher.Fetch})
	if err != nil {
		return err
	}
	defer v.Close()
	view := msg.View()
	view.Remote = remote
	v.Show(view)
	for loaded := false; !loaded; {
		select {
		case ev := <-v.Events():
			switch ev := ev.(type) {
			case slate.Loaded:
				fmt.Fprintf(os.Stderr, "message shown in %v: %d remote pictures left out, %d pictures failed\n",
					time.Since(start).Round(time.Millisecond), ev.Blocked, ev.Failed)
				loaded = true
			case slate.Failed:
				return fmt.Errorf("%s: %w", ev.Op, ev.Err)
			}
		case <-time.After(30 * time.Second):
			return errors.New("the message did not load")
		}
	}
	time.Sleep(300 * time.Millisecond) // the frame with the last picture in it
	png, err := v.Screenshot(context.Background())
	if err != nil {
		return err
	}
	return os.WriteFile(out, png, 0o644)
}

// reader is the program of slate mail: one message, full screen.
type reader struct {
	block  *bubble.Model
	v      *slate.Viewer
	msg    *mail.Message
	name   string
	remote bool // the message's pictures on the web are shown

	w, h    int
	head    []string
	blocked int
	at      slate.Scrolled
	hover   string // the link under the mouse
	asked   string // the link that was clicked and waits for enter
	status  string
	alert   bool
}

// mailCmd shows a message in the terminal.
func mailCmd(args []string) error {
	fs := flag.NewFlagSet("mail", flag.ExitOnError)
	remote := fs.Bool("remote", false, "show the message's pictures on the web from the start")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("give one .eml file to show")
	}
	msg, err := readMail(fs.Arg(0))
	if err != nil {
		return err
	}
	fetcher := &mail.Fetcher{}
	block, err := bubble.OpenViewer(bubble.ViewerConfig{ViewerOptions: slate.ViewerOptions{Remote: fetcher.Fetch}})
	if err != nil {
		return err
	}
	defer block.Close()
	r := &reader{block: block, v: block.Viewer(), msg: msg, name: filepath.Base(fs.Arg(0)), remote: *remote}
	view := msg.View()
	view.Remote = *remote
	r.v.Show(view)
	_, err = tea.NewProgram(r).Run()
	return err
}

func (r *reader) waitEvent() tea.Cmd {
	return func() tea.Msg { return eventMsg{<-r.v.Events()} }
}

func (r *reader) Init() tea.Cmd { return tea.Batch(r.block.Init(), r.waitEvent()) }

// people writes a header's addresses on one line.
func people(list []mail.Address) string {
	var out []string
	for _, a := range list {
		switch {
		case a.Name != "" && a.Address != "":
			out = append(out, a.Name+" <"+a.Address+">")
		case a.Address != "":
			out = append(out, a.Address)
		default:
			out = append(out, a.Name)
		}
	}
	return strings.Join(out, ", ")
}

// header returns the lines above the message: who wrote it, to whom, about
// what and when, and the files it carries.
func (r *reader) header() []string {
	var lines []string
	add := func(label, value string) {
		if value != "" {
			lines = append(lines, " "+dim.Render(fmt.Sprintf("%-8s", label))+fit(value, max(r.w-10, 0)))
		}
	}
	add("From", people(r.msg.From))
	add("To", people(append(append([]mail.Address{}, r.msg.To...), r.msg.Cc...)))
	if !r.msg.Date.IsZero() {
		add("Date", r.msg.Date.Local().Format("Mon 2 Jan 2006 15:04"))
	}
	var files []string
	for _, p := range r.msg.Parts {
		if p.Embedded {
			continue
		}
		name := p.Name
		if name == "" {
			name = p.Type
		}
		files = append(files, fmt.Sprintf("%s (%s)", name, size(len(p.Data))))
	}
	add("Files", strings.Join(files, ", "))
	subject := r.msg.Subject
	if subject == "" {
		subject = "(no subject)"
	}
	lines = append(lines, " "+bold.Render(fit(subject, max(r.w-2, 0))))
	return lines
}

func size(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

func (r *reader) say(text string, alert bool) { r.status, r.alert = text, alert }

func (r *reader) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		r.w, r.h = msg.Width, msg.Height
		r.head = r.header()
		// The block fills the window between the header's rule and the
		// status line's.
		top := len(r.head) + 1
		return r, tea.Batch(r.block.SetRect(0, top, r.w, r.h-top-2), r.block.Update(msg))
	case eventMsg:
		switch ev := msg.Event.(type) {
		case slate.Loaded:
			r.blocked = ev.Blocked
			switch {
			case ev.Truncated:
				r.say("the message is too long and is shown cut", true)
			case ev.Failed > 0:
				r.say(fmt.Sprintf("%d pictures could not be shown", ev.Failed), true)
			}
		case slate.Scrolled:
			r.at = ev
		case slate.Hovered:
			r.hover = ev.Href
		case slate.Followed:
			// The message says where a link leads, and the reader decides
			// whether to go there.
			if opens(ev.Href) {
				r.asked = ev.Href
				r.say("enter opens "+ev.Href, false)
			} else {
				r.say("slate does not open "+ev.Href, true)
			}
		case slate.Restarted:
			r.say("the viewer's browser stopped and was started again", true)
		case slate.Failed:
			r.say(ev.Op+" failed: "+ev.Err.Error(), true)
		}
		return r, r.waitEvent()
	case tea.KeyPressMsg:
		key := msg.String()
		if r.asked != "" {
			href := r.asked
			r.asked = ""
			r.say("", false)
			if key == "enter" {
				if err := launch.Start(href); err != nil {
					r.say("not opened: "+err.Error(), true)
				}
				return r, nil
			}
		}
		switch key {
		case "ctrl+q", "q":
			return r, tea.Quit
		case "r":
			if !r.remote {
				r.remote = true
				r.v.LoadRemote()
				r.say("", false)
			}
			return r, nil
		}
	}
	return r, r.block.Update(msg)
}

// opens reports whether a link's address is one that slate mail hands to the
// system: a page on the web or a mail address.
func opens(href string) bool {
	lower := strings.ToLower(href)
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "mailto:")
}

// statusLine is the window's last row: the file's name and the place in the
// message on the left, and on the right the last message, the link under
// the mouse, or the keys.
func (r *reader) statusLine() string {
	left := " " + bold.Render(r.name)
	if r.at.Height > r.at.View && r.at.View > 0 {
		left += dim.Render(fmt.Sprintf("  %d%%", min(100*(r.at.Top+r.at.View)/r.at.Height, 100)))
	}
	right, style := "ctrl+q quit", dim
	if r.blocked > 0 && !r.remote {
		right = fmt.Sprintf("%d remote pictures not shown: r shows them   ", r.blocked) + right
	}
	switch {
	case r.status != "":
		right, style = r.status, lipgloss.NewStyle()
		if r.alert {
			style = warn
		}
	case r.hover != "":
		right = r.hover
	}
	right = fit(right, max(r.w-lipgloss.Width(left)-3, 0))
	gap := r.w - 1 - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return " " + style.Render(fit(right, max(r.w-2, 0)))
	}
	return left + strings.Repeat(" ", gap) + style.Render(right)
}

func (r *reader) View() tea.View {
	// Every motion of the mouse is reported, so the status line can name
	// the link under it.
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeAllMotion, ReportFocus: true}
	if r.w < 20 || r.h < len(r.head)+5 {
		v.Content = "window too small"
		return v
	}
	rule := dim.Render(strings.Repeat("─", r.w))
	var b strings.Builder
	for _, line := range r.head {
		b.WriteString(line + "\n")
	}
	b.WriteString(rule + "\n")
	b.WriteString(r.block.View() + "\n")
	b.WriteString(rule + "\n")
	b.WriteString(r.statusLine())
	v.Content = b.String()
	return v
}
