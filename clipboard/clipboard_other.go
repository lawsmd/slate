//go:build !windows

package clipboard

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// read asks a program of the system for the image: wl-paste under Wayland,
// xclip under X11, and osascript on macOS.
func read(ctx context.Context) ([]byte, error) {
	if runtime.GOOS == "darwin" {
		// The answer is AppleScript's form of raw data: «data PNGf8950...».
		// The command fails when the clipboard holds no image.
		out, err := exec.CommandContext(ctx, "osascript", "-e", "the clipboard as «class PNGf»").Output()
		if err != nil {
			return nil, missing(err)
		}
		return appleData(out), nil
	}
	name, args := "xclip", []string{"-selection", "clipboard", "-target", "image/png", "-out"}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		name, args = "wl-paste", []string{"--type", "image/png", "--no-newline"}
	}
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return nil, missing(err)
	}
	return out, nil
}

// missing returns the error of a command that could not be run, and
// ErrNoImage for one that ran and found no image.
func missing(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return ErrNoImage
	}
	return err
}

// appleData reads the bytes out of «data PNGf8950...».
func appleData(out []byte) []byte {
	_, rest, ok := bytes.Cut(out, []byte("PNGf"))
	if !ok {
		return nil
	}
	digits, _, _ := bytes.Cut(rest, []byte("»"))
	data := make([]byte, hex.DecodedLen(len(digits)))
	n, err := hex.Decode(data, digits)
	if err != nil {
		return nil
	}
	return data[:n]
}
