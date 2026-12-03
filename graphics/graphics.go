// Package graphics holds the ways slate has to put an image on a terminal's
// screen. Sixel is the one it has. A terminal that shows no Sixel, such as
// kitty or Ghostty, needs another Format.
package graphics

import "github.com/lawsmd/slate/sixel"

// Cells is a rectangle of terminal cells, counted from 0.
type Cells struct{ X, Y, W, H int }

// Format is one way to put pixels on the screen. A Format holds its working
// buffers and whatever it has to remember of the images it drew, so each
// block has its own. A Format is not safe for concurrent use.
type Format interface {
	// Name is the format's name, such as "sixel".
	Name() string
	// Draw appends to dst the sequence that shows a w by h pixel image with
	// its top left corner at the cursor's cell, and returns the extended
	// slice. The caller has moved the cursor there. pix holds RGBA bytes,
	// row y starting at pix[y*stride]. cells is the rectangle of the screen
	// the image covers, for a format that has to know which of its earlier
	// images the new one replaces.
	Draw(dst, pix []byte, stride, w, h int, cells Cells) []byte
	// Clear appends to dst the sequence that removes what Draw put in
	// cells. A format whose image goes when text is written over it appends
	// nothing: the caller writes the text.
	Clear(dst []byte, cells Cells) []byte
	// InCells reports whether the image is held in the cells it covers, so
	// that text written to a cell removes the image there and the terminal
	// scrolls and clears the image with its text. An image that is not in
	// the cells lies over them until Clear removes it.
	InCells() bool
}

// Sixel returns a Format that draws Sixel images.
func Sixel() Format { return &sixelFormat{} }

type sixelFormat struct{ enc sixel.Encoder }

func (*sixelFormat) Name() string { return "sixel" }

func (f *sixelFormat) Draw(dst, pix []byte, stride, w, h int, _ Cells) []byte {
	return f.enc.Encode(dst, pix, stride, w, h)
}

func (*sixelFormat) Clear(dst []byte, _ Cells) []byte { return dst }

func (*sixelFormat) InCells() bool { return true }
