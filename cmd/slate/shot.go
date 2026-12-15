package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lawsmd/slate"
	"github.com/lawsmd/slate/bubble"
	"github.com/lawsmd/slate/internal/textfile"
)

// shot renders a file and writes the editor's frame as a PNG. It needs no
// terminal, so it serves for checking the rendering. A file is read as open
// reads it: a .txt file as plain text, a note in an Obsidian vault with
// Obsidian's links, and any other as Markdown. -target names another target.
// An .eml file is a mail message, and the frame is the mail viewer's.
func shot(args []string) error {
	fs := flag.NewFlagSet("shot", flag.ExitOnError)
	out := fs.String("o", "slate.png", "PNG file to write")
	cols := fs.Int("cols", 80, "width in cells")
	rows := fs.Int("rows", 40, "height in cells")
	keys := fs.String("keys", "", "keys to press after loading, separated by spaces: a character, a key name such as Enter or ArrowDown, or ctrl+b; \"space\" for a space, \"wait\" to pause")
	blur := fs.Bool("blur", false, "take the focus away before the picture")
	adf := fs.Bool("adf", false, "print the document as ADF")
	md := fs.Bool("md", false, "print the document as Markdown")
	title := fs.Bool("title", false, "show the file's name above the text, as slate FILE does")
	terminal := fs.Bool("terminal", false, "use the colours and code font from the settings of the terminal slate runs in")
	as := fs.String("target", "", "the target to read the file as: markdown, obsidian, jira or text")
	remote := fs.Bool("remote", false, "for an .eml file: fetch the message's pictures from the web")
	fs.Parse(args)

	if fs.NArg() > 0 && strings.EqualFold(filepath.Ext(fs.Arg(0)), ".eml") {
		var theme slate.Theme
		if *terminal {
			theme, _ = bubble.TerminalTheme()
		}
		return shotMail(fs.Arg(0), *out, *cols, *rows, *remote, theme)
	}

	var doc []byte
	target, name := "", ""
	if fs.NArg() > 0 {
		var err error
		if doc, err = os.ReadFile(fs.Arg(0)); err != nil {
			return err
		}
		target, _ = textfile.Target(fs.Arg(0))
		if _, ok := inVault(fs.Arg(0)); ok && target == "markdown" {
			target = "obsidian" // as slate FILE reads a vault's note
		}
		if *title {
			name = textfile.Title(fs.Arg(0))
		}
	}
	if *as != "" {
		target = *as
	}
	var theme slate.Theme
	if *terminal {
		theme, _ = bubble.TerminalTheme()
	}
	start := time.Now()
	opts := slate.Options{Markdown: string(doc), Target: target, Name: name, Theme: theme,
		Cols: *cols, Rows: *rows, Mentions: demoMentions,
		SteadyCursor: true, // the picture does not depend on when it is taken
	}
	if fs.NArg() > 0 {
		opts.Assets = picturesBeside(fs.Arg(0))
	}
	ed, err := slate.New(opts)
	if err != nil {
		return err
	}
	defer ed.Close()
	ctx := context.Background()
	fmt.Fprintln(os.Stderr, "editor ready in", time.Since(start).Round(time.Millisecond))

	for _, word := range strings.Fields(*keys) {
		if word == "wait" {
			time.Sleep(300 * time.Millisecond)
			continue
		}
		var k slate.Key
		parts := strings.Split(word, "+")
		for _, mod := range parts[:len(parts)-1] {
			switch mod {
			case "ctrl":
				k.Mod |= slate.Ctrl
			case "alt":
				k.Mod |= slate.Alt
			case "shift":
				k.Mod |= slate.Shift
			}
		}
		k.Name = parts[len(parts)-1]
		if word == "+" {
			k.Name = "+"
		}
		if k.Name == "space" {
			k.Name = " "
		}
		ed.Key(k)
		time.Sleep(15 * time.Millisecond)
	}
	if *blur {
		ed.Focus(false)
	}
	time.Sleep(400 * time.Millisecond)

	if *md {
		s, err := ed.Markdown(ctx)
		if err != nil {
			return err
		}
		fmt.Println(s)
	}
	if *adf {
		doc, err := ed.ADF(ctx)
		if err != nil {
			return err
		}
		fmt.Println(string(doc))
	}
	png, err := ed.Screenshot(ctx)
	if err != nil {
		return err
	}
	return os.WriteFile(*out, png, 0o644)
}
