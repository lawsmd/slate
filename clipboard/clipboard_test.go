package clipboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// dib makes a bitmap two pixels wide and one high, red and then blue. size
// is the length of its header and compression 0 or 3, for colour masks.
func dib(size, bits, compression int) []byte {
	b := make([]byte, size)
	put := func(at, v int) { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }
	put(0, size)
	put(4, 2)
	put(8, 1)
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], uint16(bits))
	put(16, compression)
	if compression == 3 {
		if size == 40 {
			b = append(b, make([]byte, 12)...)
		}
		put(40, 0xff0000)
		put(44, 0xff00)
		put(48, 0xff)
	}
	if bits == 24 {
		return append(b, 0, 0, 255, 255, 0, 0, 0, 0)
	}
	return append(b, 0, 0, 255, 0, 255, 0, 0, 0) // an alpha of zero
}

func TestBitmapBecomesPNG(t *testing.T) {
	for _, c := range []struct {
		name                    string
		size, bits, compression int
	}{
		{"24 bits", 40, 24, 0},
		{"32 bits", 40, 32, 0},
		{"32 bits with masks after the header", 40, 32, 3},
		{"32 bits with masks in a V5 header", 124, 32, 3},
		{"32 bits with a V5 header", 124, 32, 0},
	} {
		data, err := dibToPNG(dib(c.size, c.bits, c.compression))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if img.Bounds() != image.Rect(0, 0, 2, 1) || !same(img.At(0, 0), color.RGBA{R: 255, A: 255}) ||
			!same(img.At(1, 0), color.RGBA{B: 255, A: 255}) {
			t.Errorf("%s: %v, %v and %v", c.name, img.Bounds(), img.At(0, 0), img.At(1, 0))
		}
	}
}

func same(a, b color.Color) bool {
	r, g, bl, al := a.RGBA()
	r2, g2, bl2, al2 := b.RGBA()
	return r == r2 && g == g2 && bl == bl2 && al == al2
}

func TestABrokenBitmapIsAnError(t *testing.T) {
	whole := dib(40, 32, 3)
	for n := range len(whole) {
		if _, err := dibToPNG(whole[:n]); err == nil {
			t.Errorf("%d of %d bytes gave an image", n, len(whole))
		}
	}
}
