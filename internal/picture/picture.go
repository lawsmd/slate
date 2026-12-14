// Package picture makes a picture ready for a page to show: a still picture
// no wider than the page can show it, in a format every browser reads.
package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif" // the picture formats Fit reads
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// MaxBytes and MaxPixels bound what Fit decodes.
	MaxBytes  = 96 << 20
	MaxPixels = 120_000_000
	// AsIs is the most bytes of a picture returned unchanged when it is
	// narrow enough and does not move.
	AsIs = 512 << 10
)

// ErrTooLarge is the error for a picture past MaxBytes or MaxPixels.
var ErrTooLarge = errors.New("the picture is too large to show")

// Fit returns the picture in raw for a page that can show it at most
// maxWidth pixels wide. A small still picture is returned as raw holds it. A
// larger one is scaled down to maxWidth and returned as a JPEG, or as a PNG
// when it has transparent parts. A picture that moves, such as an animated
// GIF, gives its first frame. Fit reads PNG, JPEG, GIF, WebP and BMP.
func Fit(raw []byte, maxWidth int) (mime string, data []byte, err error) {
	if len(raw) > MaxBytes {
		return "", nil, ErrTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > MaxPixels {
		return "", nil, ErrTooLarge
	}
	maxWidth = max(maxWidth, 16)
	if cfg.Width <= maxWidth && len(raw) <= AsIs && format != "bmp" && !moves(raw, format) {
		return "image/" + format, raw, nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", nil, err
	}
	w := min(cfg.Width, maxWidth)
	h := max(cfg.Height*w/cfg.Width, 1)
	opaque := false
	if o, ok := src.(interface{ Opaque() bool }); ok {
		opaque = o.Opaque()
	}
	var out bytes.Buffer
	if opaque {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 88}); err != nil {
			return "", nil, err
		}
		return "image/jpeg", out.Bytes(), nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	if err := png.Encode(&out, dst); err != nil {
		return "", nil, err
	}
	return "image/png", out.Bytes(), nil
}

// moves reports whether a picture may hold more than one frame. A GIF is
// taken to: counting its frames means reading all of it.
func moves(raw []byte, format string) bool {
	switch format {
	case "gif":
		return true
	case "png":
		// An animated PNG has an acTL chunk before its first IDAT.
		for at := 8; at+8 <= len(raw); {
			size := int(binary.BigEndian.Uint32(raw[at:]))
			switch string(raw[at+4 : at+8]) {
			case "acTL":
				return true
			case "IDAT":
				return false
			}
			if size < 0 || at+12+size < at {
				return true
			}
			at += 12 + size
		}
	case "webp":
		// The extended header's flags say whether frames follow.
		return len(raw) > 20 && string(raw[12:16]) == "VP8X" && raw[20]&0x02 != 0
	}
	return false
}
