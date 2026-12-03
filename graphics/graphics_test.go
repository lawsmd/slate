package graphics

import (
	"bytes"
	"testing"

	"github.com/lawsmd/slate/sixel"
)

// The Sixel format writes what the encoder writes, and nothing to clear.
func TestSixel(t *testing.T) {
	const w, h = 24, 12
	pix := make([]byte, w*h*4)
	for i := range pix {
		pix[i] = byte(i * 7)
	}
	var enc sixel.Encoder
	want := enc.Encode([]byte("before"), pix, w*4, w, h)

	f := Sixel()
	got := f.Draw([]byte("before"), pix, w*4, w, h, Cells{X: 3, Y: 4, W: 3, H: 1})
	if !bytes.Equal(got, want) {
		t.Fatalf("Draw wrote %d bytes, the encoder %d, and they differ", len(got), len(want))
	}
	if out := f.Clear([]byte("x"), Cells{W: 3, H: 1}); string(out) != "x" {
		t.Fatalf("Clear appended %q", out[1:])
	}
	if !f.InCells() || f.Name() != "sixel" {
		t.Fatalf("InCells %v, Name %q", f.InCells(), f.Name())
	}
}
