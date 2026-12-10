// Package avatar stores and serves the profile pictures of users and the
// pictures of teams, as App\Services\AvatarStorageService and
// TeamAvatarStorageService do: a square 256 pixel JPEG on the instance's
// "images" disk (storage/app/images) or on the S3 storage the instance picks.
package avatar

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // registers the PNG decoder for Compress
	"io"
)

const (
	// Size is the edge of a stored picture, in pixels.
	Size = 256
	// Quality is the JPEG quality of a recompressed picture.
	Quality = 80
	// MaxKilobytes is the largest upload, as the PHP rule max:5120.
	MaxKilobytes = 5120
	// MaxDimension is the largest width or height of an upload, as the PHP rule
	// dimensions:max_width=6000,max_height=6000.
	MaxDimension = 6000
	// ContentType is what every stored picture is served as.
	ContentType = "image/jpeg"
)

// ErrTooLarge means the picture is wider or taller than MaxDimension.
var ErrTooLarge = errors.New("the picture is too large")

// ErrUnreadable means the bytes are not a picture this server can decode.
var ErrUnreadable = errors.New("unable to read the uploaded profile picture")

// Compress turns an upload into the picture to store. A JPEG of at most 256 by
// 256 pixels is kept as it is. Any other JPEG or PNG is cropped to a centered
// square, scaled to 256 pixels, flattened on white, and saved as a JPEG of
// quality 80. WebP is accepted by the form but cannot be decoded here, so the
// browser converts it to a JPEG before it uploads; a raw WebP is ErrUnreadable.
func Compress(raw []byte) ([]byte, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrUnreadable
	}
	if config.Width > MaxDimension || config.Height > MaxDimension {
		return nil, ErrTooLarge
	}
	if format == "jpeg" && config.Width <= Size && config.Height <= Size {
		return raw, nil
	}

	source, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrUnreadable
	}

	return encodeSquare(source)
}

func encodeSquare(source image.Image) ([]byte, error) {
	bounds := source.Bounds()
	crop := min(bounds.Dx(), bounds.Dy())
	if crop <= 0 {
		return nil, ErrUnreadable
	}
	left := bounds.Min.X + (bounds.Dx()-crop)/2
	top := bounds.Min.Y + (bounds.Dy()-crop)/2

	target := image.NewRGBA(image.Rect(0, 0, Size, Size))
	draw.Draw(target, target.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	scaleOnto(target, source, left, top, crop)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, target, &jpeg.Options{Quality: Quality}); err != nil {
		return nil, fmt.Errorf("compress the picture: %w", err)
	}

	return out.Bytes(), nil
}

// scaleOnto fills target with the crop-by-crop square of source at (left, top).
// Each target pixel is the average of the source pixels it covers, composited
// on white, which keeps a large photo sharp when it shrinks to 256 pixels.
func scaleOnto(target *image.RGBA, source image.Image, left, top, crop int) {
	for y := range Size {
		y0 := top + y*crop/Size
		y1 := max(top+(y+1)*crop/Size, y0+1)
		for x := range Size {
			x0 := left + x*crop/Size
			x1 := max(left+(x+1)*crop/Size, x0+1)

			var red, green, blue, count uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					r, g, b, a := source.At(sx, sy).RGBA()
					// Composite on white: premultiplied color plus the missing alpha.
					red += uint64(r) + uint64(0xffff-a)
					green += uint64(g) + uint64(0xffff-a)
					blue += uint64(b) + uint64(0xffff-a)
					count++
				}
			}
			target.SetRGBA(x, y, color.RGBA{
				R: uint8(red / count >> 8),
				G: uint8(green / count >> 8),
				B: uint8(blue / count >> 8),
				A: 0xff,
			})
		}
	}
}

// ReadAll reads at most limit bytes of r and reports a longer stream as an
// error, so a hostile upload never sits in memory whole.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read the picture: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}

	return data, nil
}
