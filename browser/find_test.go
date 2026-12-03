package browser

import (
	"errors"
	"strings"
	"testing"
)

// machine is a made-up system for find: its variables, the files it holds
// and the commands on its PATH.
type machine struct {
	goos, home string
	env        map[string]string
	files      []string
	commands   map[string]string
}

func (m machine) find() (string, error) {
	exists := func(p string) bool {
		for _, f := range m.files {
			if f == p {
				return true
			}
		}
		return false
	}
	look := func(name string) (string, error) {
		if p, ok := m.commands[name]; ok {
			return p, nil
		}
		return "", errors.New("not on PATH")
	}
	return find(m.goos, func(k string) string { return m.env[k] }, m.home, exists, look)
}

func TestFind(t *testing.T) {
	windows := map[string]string{"ProgramFiles(x86)": `C:\Program Files (x86)`, "ProgramFiles": `C:\Program Files`}
	const (
		edge      = `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`
		chrome    = `C:\Program Files\Google\Chrome\Application\chrome.exe`
		macChrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
		macEdge   = "/Users/ada/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"
	)
	cases := []struct {
		name string
		m    machine
		want string
	}{
		{"windows takes Edge before Chrome",
			machine{goos: "windows", env: windows, files: []string{chrome, edge}}, edge},
		{"windows with Chrome only",
			machine{goos: "windows", env: windows, files: []string{chrome}}, chrome},
		{"windows falls back to PATH",
			machine{goos: "windows", env: windows, commands: map[string]string{"chrome": `D:\tools\chrome.exe`}}, `D:\tools\chrome.exe`},
		{"macOS in /Applications",
			machine{goos: "darwin", home: "/Users/ada", files: []string{macEdge, macChrome}}, macChrome},
		{"macOS in the user's Applications",
			machine{goos: "darwin", home: "/Users/ada", files: []string{macEdge}}, macEdge},
		{"macOS falls back to PATH",
			machine{goos: "darwin", home: "/Users/ada", commands: map[string]string{"chromium": "/opt/homebrew/bin/chromium"}}, "/opt/homebrew/bin/chromium"},
		{"Linux takes chromium before Chrome",
			machine{goos: "linux", commands: map[string]string{"google-chrome-stable": "/usr/bin/google-chrome-stable", "chromium": "/usr/bin/chromium"}}, "/usr/bin/chromium"},
		{"Linux with Chrome only",
			machine{goos: "linux", commands: map[string]string{"google-chrome-stable": "/usr/bin/google-chrome-stable"}}, "/usr/bin/google-chrome-stable"},
		{"the variable wins over an installed browser",
			machine{goos: "windows", env: map[string]string{"ProgramFiles": `C:\Program Files`, PathEnv: `D:\b\brave.exe`},
				files: []string{chrome, `D:\b\brave.exe`}}, `D:\b\brave.exe`},
		{"the variable may name a command",
			machine{goos: "linux", env: map[string]string{PathEnv: "brave"},
				commands: map[string]string{"brave": "/usr/bin/brave", "chromium": "/usr/bin/chromium"}}, "/usr/bin/brave"},
	}
	for _, c := range cases {
		got, err := c.m.find()
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestFindFails(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		_, err := machine{goos: goos}.find()
		if err == nil || !strings.Contains(err.Error(), PathEnv) {
			t.Errorf("%s with no browser: %v, want an error that names %s", goos, err, PathEnv)
		}
	}
	// A variable that names nothing is an error, not a reason to search.
	m := machine{goos: "linux", env: map[string]string{PathEnv: "/opt/gone"},
		commands: map[string]string{"chromium": "/usr/bin/chromium"}}
	if got, err := m.find(); err == nil {
		t.Errorf("a variable that names no file: got %q, want an error", got)
	}
}

func TestCheckVersion(t *testing.T) {
	for product, ok := range map[string]bool{
		"HeadlessChrome/131.0.6778.86": true,
		"Edg/157.0.0.0":                true,
		"Chrome/120.0.0.0":             true,
		"Chrome/119.0.6045.105":        false,
		"HeadlessChrome/90.0.4430.212": false,
		"something else":               true,
		"":                             true,
	} {
		if err := checkVersion("browser", product); (err == nil) != ok {
			t.Errorf("checkVersion(%q) = %v, want ok %v", product, err, ok)
		}
	}
}
