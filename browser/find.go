package browser

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const (
	// PathEnv names the environment variable that holds the browser to
	// start: a path, or a command on PATH. It wins over the search.
	PathEnv = "SLATE_BROWSER"
	// ArgsEnv names the environment variable that holds further
	// command-line switches for the browser, separated by spaces.
	ArgsEnv = "SLATE_BROWSER_ARGS"
)

// Find returns the path of the Chromium browser to start: the one PathEnv
// names, or else an installed Chrome, Chromium, Edge or Brave.
func Find() (string, error) {
	home, _ := os.UserHomeDir()
	exists := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && !info.IsDir()
	}
	return find(runtime.GOOS, os.Getenv, home, exists, exec.LookPath)
}

// find is Find for the system goos, with the machine's state passed in.
func find(goos string, getenv func(string) string, home string,
	exists func(string) bool, look func(string) (string, error)) (string, error) {
	if p := getenv(PathEnv); p != "" {
		if exists(p) {
			return p, nil
		}
		if found, err := look(p); err == nil {
			return found, nil
		}
		return "", fmt.Errorf("%s names %q, which is neither a file nor a command", PathEnv, p)
	}
	for _, p := range candidates(goos, getenv, home) {
		if exists(p) {
			return p, nil
		}
	}
	for _, name := range commands(goos) {
		if p, err := look(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chromium browser found (Chrome, Chromium, Edge or Brave); set " +
		PathEnv + " to the path of one")
}

// candidates returns the places a browser is installed to on the system
// goos, in the order they are tried. A browser that is only on PATH is found
// by commands.
func candidates(goos string, getenv func(string) string, home string) []string {
	var out []string
	switch goos {
	case "windows":
		for _, root := range []string{getenv("ProgramFiles(x86)"), getenv("ProgramFiles"), getenv("LocalAppData")} {
			if root == "" {
				continue
			}
			out = append(out,
				root+`\Microsoft\Edge\Application\msedge.exe`,
				root+`\Google\Chrome\Application\chrome.exe`,
				root+`\Chromium\Application\chrome.exe`,
				root+`\BraveSoftware\Brave-Browser\Application\brave.exe`)
		}
	case "darwin":
		roots := []string{"/Applications"}
		if home != "" {
			roots = append(roots, home+"/Applications")
		}
		for _, root := range roots {
			for _, app := range []string{"Google Chrome", "Chromium", "Microsoft Edge", "Brave Browser"} {
				out = append(out, root+"/"+app+".app/Contents/MacOS/"+app)
			}
		}
	}
	return out
}

// commands returns the names a browser has on PATH on the system goos, in
// the order they are tried.
func commands(goos string) []string {
	if goos == "windows" {
		return []string{"msedge", "chrome", "chromium", "brave"}
	}
	return []string{
		"chromium", "google-chrome-stable", "google-chrome", "chromium-browser",
		"microsoft-edge-stable", "microsoft-edge", "brave", "brave-browser",
	}
}

// minMajor is the oldest Chromium the editor page runs in. It is the target
// that web/build.mjs builds the page for.
const minMajor = 120

// checkVersion returns an error when product, as Browser.getVersion gives it
// ("HeadlessChrome/131.0.6778.86", "Edg/157.0.0.0"), names a Chromium older
// than minMajor. A product it cannot read passes.
func checkVersion(path, product string) error {
	_, version, ok := strings.Cut(product, "/")
	if !ok {
		return nil
	}
	major := 0
	for _, c := range version {
		if c < '0' || c > '9' {
			break
		}
		major = major*10 + int(c-'0')
	}
	if major == 0 || major >= minMajor {
		return nil
	}
	return fmt.Errorf("%s is %s, and slate needs Chromium %d or later", path, product, minMajor)
}
