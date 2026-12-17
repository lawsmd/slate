// Package clipboard reads an image from the system clipboard. A terminal
// pastes text alone, so a host that takes a pasted image reads the clipboard
// itself.
package clipboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"net/http"

	"golang.org/x/image/bmp"
)

// ErrNoImage is the error of Image when the clipboard holds none.
var ErrNoImage = errors.New("there is no image on the clipboard")

// Image returns the image on the clipboard and its media type, such as
// "image/png". The clipboard is the one of the machine the process runs on:
// over SSH that is not the clipboard of the machine the user sits at.
func Image(ctx context.Context) (mime string, data []byte, err error) {
	if data, err = read(ctx); err != nil {
		return "", nil, err
	}
	if len(data) == 0 {
		return "", nil, ErrNoImage
	}
	switch mime = http.DetectContentType(data); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mime, data, nil
	}
	return "", nil, ErrNoImage
}

// dibToPNG converts a device-independent bitmap, the form Windows keeps a
// copied image in, to PNG. A bitmap is a BMP file without its file header.
// The alpha of a bitmap is ignored: many programs leave it at zero.
func dibToPNG(dib []byte) ([]byte, error) {
	const fileHeader, infoHeader, bitfields = 14, 40, 3
	if len(dib) < infoHeader {
		return nil, errors.New("the bitmap on the clipboard is cut short")
	}
	u32 := func(at int) int { return int(binary.LittleEndian.Uint32(dib[at:])) }
	size, bits, compression, colours := u32(0), int(binary.LittleEndian.Uint16(dib[14:])), u32(16), u32(32)
	if size < infoHeader || size > len(dib) {
		return nil, errors.New("the bitmap on the clipboard cannot be read")
	}
	pixels := size
	if compression == bitfields {
		// The masks follow a short header, and are part of a long one.
		const masks = 12
		if len(dib) < infoHeader+masks {
			return nil, errors.New("the bitmap on the clipboard is cut short")
		}
		if u32(40) != 0xff0000 || u32(44) != 0xff00 || u32(48) != 0xff {
			return nil, errors.New("the bitmap on the clipboard has an unusual order of colours")
		}
		if size == infoHeader {
			pixels += masks
		}
		compression = 0
	}
	var palette []byte
	if bits <= 8 && colours == 0 {
		colours = 1 << bits
	}
	if colours < 0 || colours > 256 || pixels+4*colours > len(dib) {
		return nil, errors.New("the bitmap on the clipboard cannot be read")
	}
	if bits <= 8 {
		palette = dib[pixels : pixels+4*colours]
	}
	pixels += 4 * colours

	// Every bitmap is written again with the short header, which the
	// decoder takes as opaque.
	header := bytes.Clone(dib[:infoHeader])
	binary.LittleEndian.PutUint32(header[0:], infoHeader)
	binary.LittleEndian.PutUint32(header[16:], uint32(compression))
	binary.LittleEndian.PutUint32(header[32:], uint32(len(palette)/4))
	file := make([]byte, fileHeader, fileHeader+infoHeader+len(palette)+len(dib)-pixels)
	copy(file, "BM")
	binary.LittleEndian.PutUint32(file[2:], uint32(cap(file)))
	binary.LittleEndian.PutUint32(file[10:], uint32(fileHeader+infoHeader+len(palette)))
	file = append(append(append(file, header...), palette...), dib[pixels:]...)

	img, err := bmp.Decode(bytes.NewReader(file))
	if err != nil {
		return nil, fmt.Errorf("the bitmap on the clipboard cannot be read: %w", err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
