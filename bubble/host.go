package bubble

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/lawsmd/slate/herdr"
)

// Host is a terminal multiplexer, or another program between the host
// program and the terminal, that Open treats in its own way: it gets its own
// painter, its pane is named in the listing of package link, or it is
// refused because no image can reach the screen. A terminal that shows what
// the program writes needs no Host.
type Host struct {
	// Name is used in errors, in the notice of a block that cannot be
	// drawn, and in the listing of package link.
	Name string
	// Detect reports whether the program runs inside this host.
	Detect func() bool
	// Open returns the painter for this host. A painter with a Close method
	// is closed by the model's Close. An error that wraps ErrNoImage means
	// the host drops the image and there is no way round it.
	Open func() (Painter, error)
	// Pane returns the host's name for the pane the program runs in, for
	// the listing of package link. Nil means the host has none.
	Pane func() string
	// Mute says the host answers no colour query. The colours then come
	// from the terminal's settings, where slate can read them (see
	// Terminal), and the model reads them again every two seconds.
	Mute bool
}

// ErrNoImage is the error of a host that passes no image to the terminal.
// Open starts anyway, with the default painter, when SLATE_FORCE=1 is set.
var ErrNoImage = errors.New("the host passes no image to the terminal")

// forced reports whether SLATE_FORCE is set: draw even where the host or
// the terminal says it shows no image.
func forced() bool { return os.Getenv("SLATE_FORCE") != "" }

var (
	hostsMu sync.Mutex
	hosts   = []Host{
		inPlace("tmux", "TMUX", "TMUX_PANE"),
		inPlace("Zellij", "ZELLIJ", "ZELLIJ_PANE_ID"),
		{
			Name:   "Herdr",
			Detect: herdr.Inside,
			Open: func() (Painter, error) {
				pane, err := herdr.Open()
				if errors.Is(err, herdr.ErrUnsupported) {
					// No way round Herdr on this system. What the pane
					// itself shows is for the model to ask.
					return stdout{}, nil
				}
				if err != nil {
					return nil, fmt.Errorf("slate could not reach the terminal behind it: %w", err)
				}
				return ownedHerdr{herdrPainter{pane}}, nil
			},
			Pane: func() string { return os.Getenv("HERDR_PANE_ID") },
			Mute: true,
		},
	}
)

// Register adds a host that Open looks for before the ones slate knows. A
// program calls it at start, before the first Open, to draw in a multiplexer
// slate has no painter for.
func Register(h Host) {
	hostsMu.Lock()
	defer hostsMu.Unlock()
	hosts = append([]Host{h}, hosts...)
}

// inPlace is a multiplexer whose panes get the default painter: the program
// writes the image to the pane like anything else. Whether the image reaches
// the screen depends on how the multiplexer was built and on the terminal
// behind it, so the model asks the pane what it shows (see Model.Init). The
// host is found by the variable env, which it sets in its panes, and its
// name for the pane is in the variable pane.
func inPlace(name, env, pane string) Host {
	return Host{
		Name:   name,
		Detect: func() bool { return os.Getenv(env) != "" },
		Open:   func() (Painter, error) { return stdout{}, nil },
		Pane:   func() string { return os.Getenv(pane) },
	}
}

// findPainter returns the painter of the first host the program runs in, and
// that host. With no such host it returns the default painter and a Host
// with no name.
func findPainter() (Painter, Host, error) {
	hostsMu.Lock()
	list := append([]Host(nil), hosts...)
	hostsMu.Unlock()
	for _, h := range list {
		if !h.Detect() {
			continue
		}
		p, err := h.Open()
		if errors.Is(err, ErrNoImage) && forced() {
			continue
		}
		if err != nil {
			return nil, h, fmt.Errorf("this shell runs inside %s: %w", h.Name, err)
		}
		return p, h, nil
	}
	return stdout{}, Host{}, nil
}

// ownedHerdr is the Herdr painter that Open makes. The model closes its pane.
type ownedHerdr struct{ herdrPainter }

func (o ownedHerdr) Close() { o.pane.Close() }
