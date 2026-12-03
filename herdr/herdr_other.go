//go:build !windows

package herdr

import (
	"io"
	"net"
)

func dial(socket string) (io.ReadWriteCloser, error) { return net.Dial("unix", socket) }

func startHelper(string) (io.WriteCloser, io.Reader, func(), error) {
	return nil, nil, nil, ErrUnsupported
}

// outerCell is unknown here: nothing on this system writes to the terminal
// behind Herdr yet.
func outerCell() (w, h int, ok bool) { return 0, 0, false }
