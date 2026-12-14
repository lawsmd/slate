package picture

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

func TestFitStillsAMovingPicture(t *testing.T) {
	pal := color.Palette{color.Black, color.White}
	frame := func(c uint8) *image.Paletted {
		img := image.NewPaletted(image.Rect(0, 0, 20, 10), pal)
		for i := range img.Pix {
			img.Pix[i] = c
		}
		return img
	}
	var buf bytes.Buffer
	err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{frame(0), frame(1)}, Delay: []int{5, 5}})
	if err != nil {
		t.Fatal(err)
	}
	mime, data, err := Fit(buf.Bytes(), 800)
	if err != nil {
		t.Fatal(err)
	}
	if mime == "image/gif" {
		t.Fatalf("a GIF of two frames came back a GIF")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 20 || cfg.Height != 10 {
		t.Fatalf("the still picture: %+v, %v", cfg, err)
	}

	// An animated PNG is told by its acTL chunk and is not sent as it is.
	buf.Reset()
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	still := buf.Bytes()
	if moves(still, "png") {
		t.Fatal("a plain PNG is taken to move")
	}
	actl := append([]byte{}, still[:33]...) // the signature and IHDR
	actl = append(actl, 0, 0, 0, 8, 'a', 'c', 'T', 'L', 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0)
	actl = append(actl, still[33:]...)
	if !moves(actl, "png") {
		t.Fatal("a PNG with an acTL chunk is taken to stand still")
	}
}

func TestFitRefuses(t *testing.T) {
	if _, _, err := Fit([]byte("not a picture"), 100); err == nil {
		t.Error("text was read as a picture")
	}
	if _, _, err := Fit([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), 100); err == nil {
		t.Error("an SVG was read as a picture")
	}
}
