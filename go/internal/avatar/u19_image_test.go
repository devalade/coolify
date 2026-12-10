package avatar

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
)

func u19Picture(width, height int) *image.RGBA {
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			picture.Set(x, y, color.RGBA{R: 200, G: uint8(x % 256), B: uint8(y % 256), A: 255})
		}
	}

	return picture
}

func u19Encode(t *testing.T, encode func(*bytes.Buffer) error) []byte {
	t.Helper()

	var out bytes.Buffer
	if err := encode(&out); err != nil {
		t.Fatalf("encode the test picture: %v", err)
	}

	return out.Bytes()
}

func TestCompressKeepsASmallJPEGAndShrinksTheRest(t *testing.T) {
	small := u19Encode(t, func(out *bytes.Buffer) error { return jpeg.Encode(out, u19Picture(200, 100), nil) })
	kept, err := Compress(small)
	if err != nil || !bytes.Equal(kept, small) {
		t.Fatalf("a JPEG within 256 pixels = %v, %v; want it unchanged", len(kept), err)
	}

	for name, raw := range map[string][]byte{
		"large jpeg": u19Encode(t, func(out *bytes.Buffer) error { return jpeg.Encode(out, u19Picture(900, 500), nil) }),
		"png":        u19Encode(t, func(out *bytes.Buffer) error { return png.Encode(out, u19Picture(300, 700)) }),
	} {
		compressed, err := Compress(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		decoded, format, err := image.Decode(bytes.NewReader(compressed))
		if err != nil || format != "jpeg" || decoded.Bounds().Dx() != Size || decoded.Bounds().Dy() != Size {
			t.Fatalf("%s: stored %v %s %v, want a %d pixel square JPEG", name, decoded.Bounds(), format, err, Size)
		}
	}
}

func TestCompressRefusesWhatItCannotUse(t *testing.T) {
	wide := u19Encode(t, func(out *bytes.Buffer) error {
		return png.Encode(out, image.NewRGBA(image.Rect(0, 0, MaxDimension+1, 2)))
	})
	if _, err := Compress(wide); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a picture over %d pixels = %v, want ErrTooLarge", MaxDimension, err)
	}
	// A raw WebP: the browser converts WebP before it uploads, so the server has no decoder.
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 16)...)
	for name, raw := range map[string][]byte{"text": []byte("hello"), "webp": webp, "empty": nil} {
		if _, err := Compress(raw); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s = %v, want ErrUnreadable", name, err)
		}
	}
}

func TestReadAllStopsAtTheLimit(t *testing.T) {
	if _, err := ReadAll(strings.NewReader("12345"), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a stream over the limit = %v, want ErrTooLarge", err)
	}
	if data, err := ReadAll(strings.NewReader("1234"), 4); err != nil || string(data) != "1234" {
		t.Fatalf("a stream at the limit = %q, %v", data, err)
	}
}

func TestTheLocalDiskStaysInsideItsRoot(t *testing.T) {
	root := t.TempDir()
	disk := localDisk{root: root}

	for _, name := range []string{"../escape.jpg", "avatars/../../escape.jpg", "/etc/passwd"} {
		full, err := disk.resolve(name)
		if err != nil {
			t.Fatalf("resolve %q: %v", name, err)
		}
		if relative, err := filepath.Rel(root, full); err != nil || strings.HasPrefix(relative, "..") {
			t.Fatalf("%q resolved to %q, outside the root", name, full)
		}
	}
	if _, err := disk.resolve(""); err == nil {
		t.Fatal("an empty name should not resolve")
	}
}
