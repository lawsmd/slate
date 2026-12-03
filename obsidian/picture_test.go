package obsidian

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// writePNG makes a PNG of noise, which does not compress, w by h pixels.
func writePNG(t *testing.T, path string, w, h int, alpha uint8) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(rnd.Intn(256)), uint8(rnd.Intn(256)), uint8(rnd.Intn(256)), alpha
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPicture(t *testing.T) {
	dir := t.TempDir()
	size := func(mime string, data []byte) (int, int) {
		t.Helper()
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || "image/"+format != mime {
			t.Fatalf("the picture is %s and was sent as %s: %v", format, mime, err)
		}
		return cfg.Width, cfg.Height
	}

	// A small picture is sent as it is.
	small := filepath.Join(dir, "small.png")
	writePNG(t, small, 40, 30, 255)
	raw, _ := os.ReadFile(small)
	mime, data, err := Picture(small, 800)
	if err != nil || mime != "image/png" || !bytes.Equal(data, raw) {
		t.Fatalf("a small picture: %s, %d bytes of %d, %v", mime, len(data), len(raw), err)
	}

	// A wide one is scaled down, and keeps its shape.
	wide := filepath.Join(dir, "wide.png")
	writePNG(t, wide, 1200, 600, 255)
	mime, data, err = Picture(wide, 300)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := size(mime, data); mime != "image/jpeg" || w != 300 || h != 150 {
		t.Errorf("a wide picture came back as %s, %dx%d", mime, w, h)
	}

	// One with transparent parts stays a PNG.
	clear := filepath.Join(dir, "clear.png")
	writePNG(t, clear, 1000, 500, 128)
	mime, data, err = Picture(clear, 200)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := size(mime, data); mime != "image/png" || w != 200 || h != 100 {
		t.Errorf("a picture with transparent parts came back as %s, %dx%d", mime, w, h)
	}

	// A narrow picture in a large file is made smaller without growing.
	heavy := filepath.Join(dir, "heavy.png")
	writePNG(t, heavy, 500, 500, 255)
	if info, _ := os.Stat(heavy); info.Size() <= asIs {
		t.Fatalf("the test's large file is only %d bytes", info.Size())
	}
	mime, data, err = Picture(heavy, 800)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := size(mime, data); w != 500 || len(data) > asIs {
		t.Errorf("a heavy picture came back %d wide in %d bytes", w, len(data))
	}

	// A JPEG is read too, and a file that is no picture is refused.
	photo := filepath.Join(dir, "photo.jpg")
	var buf bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 900, 300))
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(photo, buf.Bytes(), 0o644)
	if mime, data, err = Picture(photo, 90); err != nil {
		t.Fatal(err)
	}
	if w, h := size(mime, data); w != 90 || h != 30 {
		t.Errorf("a photo came back %dx%d", w, h)
	}
	note := filepath.Join(dir, "note.png")
	os.WriteFile(note, []byte("not a picture"), 0o644)
	if _, _, err := Picture(note, 100); err == nil {
		t.Error("a text file was read as a picture")
	}
	if _, _, err := Picture(filepath.Join(dir, "none.png"), 100); err == nil {
		t.Error("a missing file was read as a picture")
	}
}

func TestPicturesKeepsWhatItMade(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wide.png")
	writePNG(t, path, 800, 400, 255)
	var kept Pictures
	_, first, err := kept.Get(path, 200)
	if err != nil {
		t.Fatal(err)
	}
	_, again, _ := kept.Get(path, 200)
	if &first[0] != &again[0] {
		t.Error("the picture was made twice")
	}
	if _, other, _ := kept.Get(path, 100); len(other) == len(first) {
		t.Error("another width gave the same picture")
	}
	// A changed file is read again.
	writePNG(t, path, 400, 400, 255)
	_, changed, err := kept.Get(path, 200)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _, _ := image.DecodeConfig(bytes.NewReader(changed)); cfg.Height != 200 {
		t.Errorf("after the file changed the picture is %d high, want 200", cfg.Height)
	}
	if _, _, err := kept.Get(dir, 200); err == nil {
		t.Error("a folder was read as a picture")
	}
}
