package core

import (
	"bytes"
	"fmt"
	"image"
	"image/color"

	// Decoders for every format Scan accepts.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/gen2brain/jpegli"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// encodePage turns a source page into the bytes that go into the PDF.
//
// Under ProfileOriginal the source is handed back untouched, so a JPEG is
// embedded byte for byte. Under a lossy profile the page is re-encoded, but the
// result is only used if it is actually smaller — on already-optimised sources,
// re-encoding frequently produces a *larger* page, and silently growing the
// file would be the opposite of what the user asked for.
func encodePage(raw []byte, prof Profile) ([]byte, error) {
	// Decoding the header validates the page and gives us its size. A page
	// that fails here is the corrupt-download case, and is skipped by name.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("not a readable image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("image has no size (%dx%d)", cfg.Width, cfg.Height)
	}
	if !prof.lossy() {
		return raw, nil
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("cannot decode image: %w", err)
	}

	p := prof.params()
	img = resample(img, p)
	img = toGrayIfMonochrome(img)

	var buf bytes.Buffer
	opts := &jpegli.EncodingOptions{
		Quality: p.quality,
		// Both default to true only when no options are passed at all; with a
		// struct they take their zero value, which costs several percent.
		OptimizeCoding:       true,
		AdaptiveQuantization: true,
	}
	if err := jpegli.Encode(&buf, img, opts); err != nil {
		return nil, fmt.Errorf("cannot encode page: %w", err)
	}
	if buf.Len() >= len(raw) {
		return raw, nil // re-encoding did not help; keep the original
	}
	return buf.Bytes(), nil
}

// resample shrinks a page that is larger than a tablet can show, and never
// enlarges one. The floor is a readability limit, not a size target: below it
// small lettering starts to merge.
func resample(img image.Image, p params) image.Image {
	if p.resampleAbove == 0 || p.resampleTo == 0 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	long := w
	if h > long {
		long = h
	}
	if long <= p.resampleAbove {
		return img
	}
	target := p.resampleTo
	if target < minLongEdge {
		target = minLongEdge
	}
	if target >= long {
		return img
	}

	scale := float64(target) / float64(long)
	nw, nh := int(float64(w)*scale+0.5), int(float64(h)*scale+0.5)
	if nw < 1 || nh < 1 {
		return img
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	// CatmullRom keeps thin ink strokes from dissolving the way a box filter
	// would.
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// toGrayIfMonochrome collapses a page that carries no colour into a single
// channel. The gain is not really in bytes — flat chroma planes compress to
// almost nothing — but in correctness: a one-component JPEG lands in the PDF as
// DeviceGray rather than DeviceRGB, which is what a greyscale scan should be.
func toGrayIfMonochrome(img image.Image) image.Image {
	switch src := img.(type) {
	case *image.Gray:
		return src
	case *image.Paletted:
		for _, c := range src.Palette {
			r, g, b, _ := c.RGBA()
			if r != g || g != b {
				return img
			}
		}
	default:
		if !looksGray(img) {
			return img
		}
	}

	b := img.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

// looksGray samples the image rather than scanning every pixel: a page either
// is a greyscale scan or is not, and a sparse grid settles it at a fraction of
// the cost.
func looksGray(img image.Image) bool {
	b := img.Bounds()
	stepX, stepY := b.Dx()/64, b.Dy()/64
	if stepX < 1 {
		stepX = 1
	}
	if stepY < 1 {
		stepY = 1
	}
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r != g || g != bl {
				return false
			}
		}
	}
	return true
}

var _ = color.Gray{}
