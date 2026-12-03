package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"golang.org/x/term"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/bubble"
)

// demoUsers stands in for a platform's user search.
var demoUsers = []slate.Mention{
	{ID: "demo-ada", Name: "Ada Lovelace"},
	{ID: "demo-alan", Name: "Alan Turing"},
	{ID: "demo-grace", Name: "Grace Hopper"},
	{ID: "demo-katherine", Name: "Katherine Johnson"},
	{ID: "demo-linus", Name: "Linus Torvalds"},
}

func demoMentions(_ context.Context, query string) ([]slate.Mention, error) {
	var out []slate.Mention
	for _, u := range demoUsers {
		if strings.Contains(strings.ToLower(u.Name), strings.ToLower(query)) {
			out = append(out, u)
		}
	}
	return out, nil
}

// The cells around the block take the terminal's own colours, as the block
// does.
var (
	dim  = lipgloss.NewStyle().Faint(true)
	bold = lipgloss.NewStyle().Bold(true)
	warn = lipgloss.NewStyle().Foreground(lipgloss.Color("3")) // the scheme's yellow
)

// bom is the byte-order mark some programs put at the start of a UTF-8 file.
var bom = []byte("\xef\xbb\xbf")

const unsaved = "unsaved changes: ctrl+s saves, ctrl+q again quits without saving"

type host struct {
	ed    *slate.Editor
	block *bubble.Model

	path   string // the file; empty in comment mode
	target string // how the file is read: "markdown" or "text"
	crlf   bool   // the file used CRLF line endings
	bom    bool   // the file started with a byte-order mark
	w, h   int
	help   bool
	status string          // the last message, in place of the key hints
	alert  bool            // the message reports a problem
	asked  bool            // ctrl+q was pressed with unsaved changes
	result json.RawMessage // the submitted comment
	err    error

	cellW, cellH int    // as reported by the terminal
	background   string // as reported by the terminal
}

// fileTarget returns the target a file is edited with, chosen by the file's
// extension: "markdown" or "text". ok is false for a file slate does not open.
func fileTarget(path string) (target string, ok bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "markdown", true
	case ".txt":
		return "text", true
	}
	return "", false
}

// fileTitle returns a file's name without its extension, which is the title
// shown above its text.
func fileTitle(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// renamed returns the path a file has when its title becomes name: the same
// directory and extension. It refuses a name that a file cannot have and a
// name another file has.
func renamed(path, name string) (string, error) {
	if strings.ContainsAny(name, `\/:*?"<>|`) {
		return "", errors.New(`a file name cannot hold \ / : * ? " < > |`)
	}
	if name == "" || strings.Trim(name, ". ") != name {
		// Windows drops a dot or a space at either end of a name.
		return "", errors.New("a file name cannot start or end with a dot or a space")
	}
	to := filepath.Join(filepath.Dir(path), name+filepath.Ext(path))
	there, err := os.Lstat(to)
	if err != nil {
		return to, nil
	}
	// A change of case alone finds the file itself on Windows.
	if here, err := os.Lstat(path); err == nil && os.SameFile(here, there) {
		return to, nil
	}
	return "", fmt.Errorf("%s already exists", filepath.Base(to))
}

// rename gives the file the name the user typed in the title, and tells the
// editor which name holds now.
func (h *host) rename(name string) {
	old := fileTitle(h.path)
	if name == old {
		return
	}
	to, err := renamed(h.path, name)
	if err == nil {
		// A document that was never saved has no file to rename yet.
		if err = os.Rename(h.path, to); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	if err != nil {
		h.ed.SetName(old)
		h.say("not renamed: "+err.Error(), true)
		return
	}
	h.path = to
	h.ed.SetName(name)
	abs, _ := filepath.Abs(to)
	h.block.Describe(filepath.Base(to), map[string]string{"file": abs})
	h.say("renamed to "+filepath.Base(to), false)
}

// open edits one file. A file that does not exist starts empty, and the
// first save makes it.
func open(args []string) error {
	if len(args) != 1 {
		return errors.New("give one file to open")
	}
	h := &host{path: args[0]}
	name := filepath.Base(h.path)
	var ok bool
	if h.target, ok = fileTarget(h.path); !ok {
		return fmt.Errorf("%s: unsupported file type; slate opens .md and .txt files", name)
	}
	data, err := os.ReadFile(h.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The editor works in LF and without the mark. Both come back on save.
	h.bom = bytes.HasPrefix(data, bom)
	data = bytes.TrimPrefix(data, bom)
	if !utf8.Valid(data) {
		// The editor would replace each byte it cannot read, and a save
		// would write the replacements over the file.
		return fmt.Errorf("%s: not UTF-8 text; slate would damage it on save", name)
	}
	h.crlf = bytes.Contains(data, []byte("\r\n"))
	_, err = h.run(strings.ReplaceAll(string(data), "\r\n", "\n"))
	return err
}

func comment(args []string) error {
	fs := flag.NewFlagSet("comment", flag.ExitOnError)
	out := fs.String("o", "", "file to write the ADF to; empty prints it")
	fs.Parse(args)
	h := &host{}
	result, err := h.run("")
	if err != nil || result == nil {
		return err
	}
	var pretty bytes.Buffer
	json.Indent(&pretty, result, "", "  ")
	pretty.WriteByte('\n')
	if *out != "" {
		return os.WriteFile(*out, pretty.Bytes(), 0o644)
	}
	_, err = os.Stdout.Write(pretty.Bytes())
	return err
}

func (h *host) run(text string) (json.RawMessage, error) {
	cfg := bubble.Config{Options: slate.Options{Markdown: text}}
	if h.path == "" {
		// A comment is written for Jira, to people the platform knows.
		cfg.Target, cfg.Mentions, cfg.Title = "jira", demoMentions, "new comment"
	} else {
		abs, _ := filepath.Abs(h.path)
		cfg.Target, cfg.Title, cfg.Meta = h.target, filepath.Base(h.path), map[string]string{"file": abs}
		// The file's name is the title above the text. Editing it renames the file.
		cfg.Name = fileTitle(h.path)
	}
	// Open chooses how to draw in this terminal and takes its colours.
	block, err := bubble.Open(cfg)
	if err != nil {
		return nil, err
	}
	defer block.Close()
	h.ed, h.block = block.Editor(), block

	var opts []tea.ProgramOption
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		// Standard output is redirected to take the ADF, so draw on stderr.
		opts = append(opts, tea.WithOutput(os.Stderr))
	}
	p := tea.NewProgram(h, opts...)
	if script := os.Getenv("SLATE_KEYS"); script != "" {
		go h.selfTest(p, script)
	}
	if _, err := p.Run(); err != nil {
		return nil, err
	}
	return h.result, h.err
}

// eventMsg is something the editor reported.
type eventMsg struct{ slate.Event }

func (h *host) waitEvent() tea.Cmd {
	return func() tea.Msg { return eventMsg{<-h.ed.Events()} }
}

func (h *host) Init() tea.Cmd {
	return tea.Batch(h.block.Init(), h.waitEvent())
}

// say shows a message in the status line until the document next changes.
func (h *host) say(text string, alert bool) {
	h.status, h.alert = text, alert
}

func (h *host) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		h.w, h.h = msg.Width, msg.Height
		// The block fills the window above the rule and the status line.
		return h, tea.Batch(h.block.SetRect(0, 0, h.w, h.h-2), h.block.Update(msg))
	case eventMsg:
		switch ev := msg.Event.(type) {
		case slate.Changed:
			if !h.asked {
				h.say("", false)
			}
		case slate.Named:
			h.rename(ev.Name)
		case slate.Restarted:
			h.say("the editor's browser stopped and was started again", true)
		case slate.Failed:
			h.say(ev.Op+" failed: "+ev.Err.Error(), true)
		}
		return h, h.waitEvent()
	case uv.CellSizeEvent:
		h.cellW, h.cellH = msg.Width, msg.Height
	case tea.BackgroundColorMsg:
		h.background = msg.String() // for the trace; the block takes the colour
	case tea.KeyPressMsg:
		// SLATE_KEYLOG names a file that gets each key press as the terminal
		// reported it, for working out why a key does nothing.
		if path := os.Getenv("SLATE_KEYLOG"); path != "" {
			if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				fmt.Fprintf(f, "%s: %+v\n", msg.String(), tea.Key(msg))
				f.Close()
			}
		}
		key := msg.String()
		if h.asked && key != "ctrl+q" {
			// Any other key takes the question back.
			h.asked = false
			h.say("", false)
		}
		switch key {
		case "ctrl+q":
			if h.path != "" && h.ed.Modified() && !h.asked {
				h.asked = true
				h.say(unsaved, true)
				return h, nil
			}
			return h, tea.Quit
		case "ctrl+s":
			return h.save()
		case "f1":
			h.help = !h.help
			h.ed.Focus(!h.help)
			// The block draws no image while the popup is over it, and
			// the whole image when the popup has gone.
			return h, h.block.Cover(h.help)
		}
		if h.help {
			return h, nil
		}
	}
	return h, h.block.Update(msg)
}

func (h *host) save() (tea.Model, tea.Cmd) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if h.path == "" {
		h.result, h.err = h.ed.ADF(ctx)
		return h, tea.Quit
	}
	text, err := h.ed.Markdown(ctx)
	if err == nil {
		if h.crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		data := []byte(text)
		if h.bom {
			data = append(bytes.Clone(bom), data...)
		}
		err = os.WriteFile(h.path, data, 0o644)
	}
	if err != nil {
		h.say("not saved: "+err.Error(), true)
		return h, nil
	}
	h.ed.MarkSaved()
	h.say("saved "+filepath.Base(h.path), false)
	return h, nil
}

// helpLines lists the keys that do something in this document.
func (h *host) helpLines() []string {
	lines := []string{
		"ctrl+s      save",
		"ctrl+q      quit; asks first when there are unsaved changes",
		"f1          show or hide this help",
		"",
	}
	if h.path == "" {
		lines[0], lines[1] = "ctrl+s      submit", "ctrl+q      quit without submitting"
	} else {
		lines = append(lines,
			"click, up   edit the name at the top; enter renames the file,",
			"            esc keeps the old name",
			"",
		)
	}
	if h.target != "text" {
		lines = append(lines,
			"ctrl+b/i/e  bold, italic, inline code",
			"```         start a code block",
			"alt+l       choose a code block's language",
		)
	}
	if h.path == "" {
		lines = append(lines, "@           mention a person")
	}
	return append(lines,
		"ctrl+c/x/v  copy, cut, paste",
		"ctrl+z/y    undo, redo",
	)
}

// fit cuts text to at most width cells.
func fit(text string, width int) string {
	if lipgloss.Width(text) <= width {
		return text
	}
	if width < 1 {
		return ""
	}
	r := []rune(text)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > width {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// statusLine is the window's last row: the document's name on the left, and
// on the right the last message or else the keys.
func (h *host) statusLine() string {
	name, verb := "new comment", "submit"
	if h.path != "" {
		name, verb = filepath.Base(h.path), "save"
	}
	modified := ""
	if h.ed.Modified() {
		modified = " (modified)"
	}
	right, style := "ctrl+s "+verb+"   ctrl+q quit   f1 help", dim
	if h.status != "" {
		right, style = h.status, lipgloss.NewStyle()
		if h.alert {
			style = warn
		}
	}
	// The message counts for more than the name when both do not fit.
	right = fit(right, h.w-2)
	name = fit(name, max(h.w-3-lipgloss.Width(modified)-lipgloss.Width(right), 0))
	left := " " + bold.Render(name) + warn.Render(modified)
	gap := h.w - 1 - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return " " + style.Render(right)
	}
	return left + strings.Repeat(" ", gap) + style.Render(right)
}

func (h *host) View() tea.View {
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeCellMotion, ReportFocus: true}
	if h.w < 20 || h.h < 4 {
		v.Content = "window too small"
		return v
	}
	rows := h.h - 2

	// The popup is drawn over the block's blank cells.
	popup := map[int]string{}
	if h.help {
		lines := h.helpLines()
		width := 0
		for _, l := range lines {
			width = max(width, lipgloss.Width(l))
		}
		top := max((rows-len(lines)-2)/2, 0)
		left := max((h.w-width-4)/2, 0)
		box := func(s string) string { return strings.Repeat(" ", left) + s }
		popup[top] = box(dim.Render("╭" + strings.Repeat("─", width+2) + "╮"))
		for i, l := range lines {
			popup[top+1+i] = box(dim.Render("│") + " " + l + strings.Repeat(" ", width-lipgloss.Width(l)) + " " + dim.Render("│"))
		}
		popup[top+1+len(lines)] = box(dim.Render("╰" + strings.Repeat("─", width+2) + "╯"))
	}

	var b strings.Builder
	blank := strings.Repeat(" ", h.w)
	for r := 0; r < rows; r++ {
		content := blank
		if p, ok := popup[r]; ok {
			content = p + strings.Repeat(" ", max(h.w-lipgloss.Width(p), 0))
		}
		b.WriteString(content + "\n")
	}
	b.WriteString(dim.Render(strings.Repeat("─", h.w)) + "\n")
	b.WriteString(h.statusLine())
	v.Content = b.String()
	return v
}

// selfTest types the characters of SLATE_KEYS, saves, and quits. With
// SLATE_TRACE set it also writes what the terminal reported and how often
// the image was drawn. It checks the host's plumbing in a real terminal
// without a person at the keyboard.
func (h *host) selfTest(p *tea.Program, script string) {
	time.Sleep(1500 * time.Millisecond)
	// A person clicks into the block before typing.
	p.Send(tea.MouseClickMsg{X: 10, Y: 5, Button: tea.MouseLeft})
	time.Sleep(50 * time.Millisecond)
	p.Send(tea.MouseReleaseMsg{X: 10, Y: 5, Button: tea.MouseLeft})
	time.Sleep(200 * time.Millisecond)
	for _, r := range script {
		if r == '\n' {
			p.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		} else {
			p.Send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		time.Sleep(30 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	p.Send(tea.KeyPressMsg{Code: tea.KeyF1})
	time.Sleep(300 * time.Millisecond)
	p.Send(tea.KeyPressMsg{Code: tea.KeyF1})
	time.Sleep(300 * time.Millisecond)
	if path := os.Getenv("SLATE_TRACE"); path != "" {
		draws, drawBytes := h.block.Stats()
		trace, _ := json.MarshalIndent(map[string]any{
			"window": []int{h.w, h.h}, "cell": []int{h.cellW, h.cellH},
			"background": h.background, "draws": draws, "drawBytes": drawBytes,
		}, "", "  ")
		os.WriteFile(path, trace, 0o644)
	}
	p.Send(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	time.Sleep(300 * time.Millisecond)
	p.Send(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
}
