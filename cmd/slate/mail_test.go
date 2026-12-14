package main

import (
	"strings"
	"testing"

	"github.com/lawsmd/slate"
)

// TestReaderLines checks the lines slate mail draws around a message.
func TestReaderLines(t *testing.T) {
	msg, err := readMail("../../testdata/mail/report.eml")
	if err != nil {
		t.Fatal(err)
	}
	r := &reader{msg: msg, name: "report.eml", w: 80, h: 24}
	head := strings.Join(r.header(), "\n")
	for _, want := range []string{
		"Grace Hopper <grace@harbour.example>",
		"committee@harbour.example, Ada Lovelace <ada@example.com>",
		"minutes.pdf (28 B), pontoon.png (", // the files the HTML does not show
		" minutes",
	} {
		if !strings.Contains(head, want) {
			t.Errorf("the header lacks %q:\n%s", want, head)
		}
	}

	r.blocked = 2
	if line := r.statusLine(); !strings.Contains(line, "2 remote pictures not shown: r shows them") {
		t.Errorf("the status line with pictures left out: %q", line)
	}
	r.remote = true
	r.hover = "https://example.com/there"
	r.at = slate.Scrolled{Top: 300, Height: 1200, View: 300}
	if line := r.statusLine(); !strings.Contains(line, "50%") || !strings.Contains(line, r.hover) || strings.Contains(line, "remote") {
		t.Errorf("the status line over a link: %q", line)
	}

	for href, want := range map[string]bool{
		"https://example.com": true, "HTTP://example.com": true, "mailto:ada@example.com": true,
		"file:///C:/Windows/system32/calc.exe": false, "javascript:alert(1)": false, "ms-settings:": false, "": false,
	} {
		if opens(href) != want {
			t.Errorf("opens(%q) = %v", href, !want)
		}
	}
}
