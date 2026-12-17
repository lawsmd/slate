package clipboard

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	getClipboardData = user32.NewProc("GetClipboardData")
	registerFormat   = user32.NewProc("RegisterClipboardFormatW")

	kernel32     = windows.NewLazySystemDLL("kernel32.dll")
	globalLock   = kernel32.NewProc("GlobalLock")
	globalUnlock = kernel32.NewProc("GlobalUnlock")
	globalSize   = kernel32.NewProc("GlobalSize")
	moveMemory   = kernel32.NewProc("RtlMoveMemory")
)

// formatDIB is CF_DIB. Windows makes one from any other bitmap that was
// copied.
const formatDIB = 8

// read returns the image as the program that copied it wrote it, when that
// is PNG, and otherwise the bitmap as PNG.
func read(ctx context.Context) ([]byte, error) {
	// The clipboard is open for one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := open(ctx); err != nil {
		return nil, err
	}
	var dib []byte
	data := func() []byte {
		defer closeClipboard.Call()
		for _, name := range []string{"PNG", "image/png"} {
			if data := format(formatOf(name)); len(data) > 0 {
				return data
			}
		}
		dib = format(formatDIB)
		return nil
	}()
	if data != nil || dib == nil {
		return data, nil
	}
	return dibToPNG(dib)
}

// open opens the clipboard. Another program may have it open for a moment.
func open(ctx context.Context) error {
	for try := 0; ; try++ {
		ok, _, err := openClipboard.Call(0)
		if ok != 0 {
			return nil
		}
		if try == 20 {
			return fmt.Errorf("the clipboard is in use by another program: %w", err)
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			return errors.Join(errors.New("the clipboard is in use by another program"), ctx.Err())
		}
	}
}

func formatOf(name string) uintptr {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	id, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(p)))
	return id
}

// format copies what the open clipboard holds in a format, or returns nil.
func format(id uintptr) []byte {
	if id == 0 {
		return nil
	}
	h, _, _ := getClipboardData.Call(id)
	if h == 0 {
		return nil
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return nil
	}
	defer globalUnlock.Call(h)
	n, _, _ := globalSize.Call(h)
	if n == 0 {
		return nil
	}
	out := make([]byte, n)
	moveMemory.Call(uintptr(unsafe.Pointer(&out[0])), p, n)
	return out
}
