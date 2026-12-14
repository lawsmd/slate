package obsidian

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/lawsmd/slate/internal/picture"
)

// asIs is the largest file sent unchanged when it is narrow enough.
const asIs = picture.AsIs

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
	if info.Size() > picture.MaxBytes {
		return "", nil, fmt.Errorf("%s: %w", info.Name(), picture.ErrTooLarge)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	if mime, data, err = picture.Fit(raw, maxWidth); err != nil {
		return "", nil, fmt.Errorf("%s: %w", info.Name(), err)
	}
	return mime, data, nil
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
