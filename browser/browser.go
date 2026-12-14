// Package browser launches a headless Chromium and talks to it over the
// DevTools debugging pipe. The pipe is private to the two processes, where a
// debugging port would be open to every local program.
package browser

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Options configures Launch.
type Options struct {
	// Path is the browser executable. Empty means the one Find returns.
	Path string
	// GPU leaves GPU compositing on. Software compositing is the default
	// because a screenshot of a GPU frame needs a read-back from the card.
	GPU bool
	// Online lets the browser reach the network. By default it is started
	// with a proxy that does not exist, at Nowhere, and told to use it for
	// every address: no request, and no connection made ahead of one, leaves
	// the machine. slate's pages load nothing from the network.
	Online bool
	// Args are extra command-line switches. Those in the environment
	// variable ArgsEnv follow them.
	Args []string
}

// Nowhere is the proxy of a browser that is not Online. Nothing listens on
// the port, so a connection to it is refused at once.
const Nowhere = "http://127.0.0.1:1"

// Browser is one running headless browser.
type Browser struct {
	Conn *Conn
	Path string

	cmd *exec.Cmd
	dir string
}

// Launch starts a headless browser with a fresh profile directory.
func Launch(opts Options) (*Browser, error) {
	path := opts.Path
	if path == "" {
		var err error
		if path, err = Find(); err != nil {
			return nil, err
		}
	}
	sweepProfiles()
	dir, err := os.MkdirTemp("", profilePrefix)
	if err != nil {
		return nil, err
	}
	os.WriteFile(filepath.Join(dir, ownerFile), []byte(strconv.Itoa(os.Getpid())), 0o644)

	args := []string{
		"--headless=new",
		"--remote-debugging-pipe",
		"--user-data-dir=" + dir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-background-networking",
		"--disable-sync",
		// msWindowTabManagerPublic is Edge on Windows asking Explorer to
		// list each tab in the Alt-Tab switcher. Explorer keeps the entry
		// after a headless Edge exits, and the user can neither switch to it
		// nor close it. Another Chromium ignores the names it does not know.
		"--disable-features=Translate,msEdgeSidebarV2,msWindowTabManagerPublic",
		"--hide-scrollbars",
		"--mute-audio",
		"--force-device-scale-factor=1",
	}
	if !opts.GPU {
		args = append(args, "--disable-gpu")
	}
	if !opts.Online {
		// A browser sends nothing to its proxy for an address of the machine
		// itself, unless the list of exceptions takes that rule away.
		args = append(args, "--proxy-server="+Nowhere, "--proxy-bypass-list=<-loopback>")
	}
	args = append(args, opts.Args...)
	args = append(args, strings.Fields(os.Getenv(ArgsEnv))...)

	// toBrowser carries our commands, fromBrowser the answers and events.
	toBrowserR, toBrowserW, err := os.Pipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	fromBrowserR, fromBrowserW, err := os.Pipe()
	if err != nil {
		toBrowserR.Close()
		toBrowserW.Close()
		os.RemoveAll(dir)
		return nil, err
	}

	cmd := exec.Command(path, args...)
	err = startWithPipes(cmd, toBrowserR, fromBrowserW)
	toBrowserR.Close()
	fromBrowserW.Close()
	if err != nil {
		toBrowserW.Close()
		fromBrowserR.Close()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("start %s: %w", path, err)
	}

	b := &Browser{Conn: NewConn(fromBrowserR, toBrowserW), Path: path, cmd: cmd, dir: dir}
	var v struct {
		Product string `json:"product"`
	}
	if err := b.Conn.Call("", "Browser.getVersion", nil, &v); err != nil {
		b.Close()
		return nil, fmt.Errorf("browser did not answer on the debugging pipe: %w", err)
	}
	if err := checkVersion(path, v.Product); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

const (
	profilePrefix = "slate-profile-"
	ownerFile     = "slate-owner.pid" // holds the process ID of the program that made the profile
)

// sweepProfiles deletes the profile directories of programs that exited
// without closing their browser. A browser whose owner is gone has exited
// too: it stops when its debugging pipe closes.
func sweepProfiles() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), profilePrefix+"*"))
	for _, dir := range dirs {
		data, err := os.ReadFile(filepath.Join(dir, ownerFile))
		if err != nil {
			continue // not ours to judge
		}
		if pid, err := strconv.Atoi(string(data)); err == nil && !alive(pid) {
			os.RemoveAll(dir)
		}
	}
}

// Version returns the browser's product string, for example "Edg/157.0.0.0".
func (b *Browser) Version() string {
	var v struct {
		Product string `json:"product"`
	}
	b.Conn.Call("", "Browser.getVersion", nil, &v)
	return v.Product
}

// NewPage opens a blank page and returns the session ID to address it with.
func (b *Browser) NewPage() (string, error) {
	_, session, err := b.OpenPage()
	return session, err
}

// OpenPage opens a blank page. It returns the page's target ID, which
// ClosePage takes, and the session ID to address the page with.
func (b *Browser) OpenPage() (target, session string, err error) {
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := b.Conn.Call("", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
		return "", "", err
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	err = b.Conn.Call("", "Target.attachToTarget",
		map[string]any{"targetId": created.TargetID, "flatten": true}, &attached)
	return created.TargetID, attached.SessionID, err
}

// ClosePage closes a page that OpenPage opened and ends its subscriptions.
func (b *Browser) ClosePage(target, session string) error {
	b.Conn.Forget(session)
	return b.Conn.Call("", "Target.closeTarget", map[string]any{"targetId": target}, nil)
}

// Close stops the browser and deletes its profile directory.
func (b *Browser) Close() error {
	b.Conn.Send("", "Browser.close", nil)
	exited := make(chan struct{})
	go func() {
		b.cmd.Wait()
		close(exited)
	}()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		b.cmd.Process.Kill()
		<-exited
	}
	b.Conn.Close()
	// The browser's child processes can hold files for a moment after it exits.
	var err error
	for i := 0; i < 20; i++ {
		if err = os.RemoveAll(b.dir); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}
