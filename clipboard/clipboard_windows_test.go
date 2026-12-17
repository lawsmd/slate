package clipboard

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"runtime"
	"testing"
	"unsafe"
)

var (
	emptyClipboard   = user32.NewProc("EmptyClipboard")
	setClipboardData = user32.NewProc("SetClipboardData")
	globalAlloc      = kernel32.NewProc("GlobalAlloc")
)

// put makes data the one thing on the clipboard, in a format.
func put(t *testing.T, id uintptr, data []byte) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := open(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer closeClipboard.Call()
	emptyClipboard.Call()
	if len(data) == 0 {
		return
	}
	const moveable = 2
	h, _, _ := globalAlloc.Call(moveable, uintptr(len(data)))
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		t.Fatal("no memory for the clipboard")
	}
	moveMemory.Call(p, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	globalUnlock.Call(h)
	if ok, _, err := setClipboardData.Call(id, h); ok == 0 {
		t.Fatal(err)
	}
}

// TestSystemClipboard replaces what is on the clipboard, so it runs only
// when it is asked for with SLATE_CLIPBOARD_TEST=1.
func TestSystemClipboard(t *testing.T) {
	if os.Getenv("SLATE_CLIPBOARD_TEST") != "1" {
		t.Skip("set SLATE_CLIPBOARD_TEST=1 to let this test replace what is on the clipboard")
	}
	defer put(t, 0, nil)
	ctx := context.Background()

	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	put(t, formatOf("PNG"), pic.Bytes())
	mime, data, err := Image(ctx)
	if err != nil || mime != "image/png" || !bytes.HasPrefix(data, pic.Bytes()) {
		t.Errorf("a copied PNG: %s, %d bytes, %v", mime, len(data), err)
	}

	put(t, formatDIB, dib(40, 32, 3))
	mime, data, err = Image(ctx)
	if err != nil || mime != "image/png" {
		t.Fatalf("a copied bitmap: %s, %v", mime, err)
	}
	if img, err := png.Decode(bytes.NewReader(data)); err != nil || img.Bounds().Dx() != 2 {
		t.Errorf("a copied bitmap: %v, %v", img, err)
	}

	const formatText = 13
	put(t, formatText, []byte{'h', 0, 'i', 0, 0, 0})
	if _, _, err := Image(ctx); !errors.Is(err, ErrNoImage) {
		t.Errorf("copied text: %v", err)
	}
	put(t, 0, nil)
	if _, _, err := Image(ctx); !errors.Is(err, ErrNoImage) {
		t.Errorf("an empty clipboard: %v", err)
	}
}
