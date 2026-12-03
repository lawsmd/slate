package obsidian

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the picture formats Picture reads
	"image/jpeg"
	"image/png"
	"os"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// maxPictureFile and maxPicturePixels bound what Picture decodes.
	maxPictureFile   = 96 << 20
	maxPicturePixels = 120_000_000
	// asIs is the largest file sent unchanged when it is narrow enough.
	asIs = 512 << 10
)

// Picture reads the picture at path for an editor that can show it at most
// maxWidth pixels wide. A small picture is returned as its file holds it. A
// larger one is scaled down to maxWidth and returned as a JPEG, or as a PNG
// when it has transparent parts. It reads PNG, JPEG, GIF, WebP and BMP
// files. An animated GIF gives its first frame.
func Picture(path string, maxWidth int) (mime string, data []byte, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	if info.Size() > maxPictureFile {
		return "", nil, fmt.Errorf("%s: the picture is too large to show", info.Name())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", info.Name(), err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width*cfg.Height > maxPicturePixels {
		return "", nil, fmt.Errorf("%s: the picture is too large to show", info.Name())
	}
	maxWidth = max(maxWidth, 16)
	if cfg.Width <= maxWidth && len(raw) <= asIs && format != "bmp" {
		return "image/" + format, raw, nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", info.Name(), err)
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

// Pictures keeps the pictures Picture made, so that a note shown again, or
// a second note with the same picture, does not wait for it. A picture is
// made again when its file changes. The zero value is ready to use.
type Pictures struct {
	mu    sync.Mutex
	made  map[pictureKey]madePicture
	bytes int
}

type pictureKey struct {
	path     string
	width    int
	size     int64
	modified time.Time
}

type madePicture struct {
	mime string
	data []byte
}

// maxKept is the most bytes Pictures keeps before it starts over.
const maxKept = 96 << 20

// Get returns the picture at path as Picture does.
func (p *Pictures) Get(path string, maxWidth int) (mime string, data []byte, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	if info.IsDir() {
		return "", nil, errors.New(info.Name() + ": a folder")
	}
	key := pictureKey{path, maxWidth, info.Size(), info.ModTime()}
	p.mu.Lock()
	have, ok := p.made[key]
	p.mu.Unlock()
	if ok {
		return have.mime, have.data, nil
	}
	mime, data, err = Picture(path, maxWidth)
	if err != nil {
		return "", nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.made == nil || p.bytes+len(data) > maxKept {
		p.made, p.bytes = map[pictureKey]madePicture{}, 0
	}
	if _, ok := p.made[key]; !ok {
		p.made[key] = madePicture{mime, data}
		p.bytes += len(data)
	}
	return mime, data, nil
}
