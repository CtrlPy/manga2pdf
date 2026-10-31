package core

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sort"

	// Decoders for every format Scan accepts.
	_ "image/gif"
	_ "image/jpeg"

	"github.com/gen2brain/jpegli"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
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
func encodePage(raw []byte, prof Profile) (encodedPage, error) {
	// Decoding the header validates the page and gives us its size. A page
	// that fails here is the corrupt-download case, and is skipped by name.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return encodedPage{}, fmt.Errorf("not a readable image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return encodedPage{}, fmt.Errorf("image has no size (%dx%d)", cfg.Width, cfg.Height)
	}

	// Geometry and colour management describe the page itself, so they are
	// taken from the source and survive whatever the profile does to the
	// pixels: a compressed page is the same page at a lower resolution, not a
	// smaller one.
	page := encodedPage{data: raw, icc: extractICC(raw)}
	dpiX, dpiY := sourceDPI(raw)
	page.widthPt, page.heightPt = pageBox(cfg.Width, cfg.Height, dpiX, dpiY)

	if !prof.lossy() {
		return page, nil
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return encodedPage{}, fmt.Errorf("cannot decode image: %w", err)
	}

	p := prof.params()
	resampled := resample(img, p)

	// Two candidates, because neither wins everywhere: JPEG shrinks
	// photographic pages and oversized scans, while thinning an indexed
	// palette is the only thing that helps a release that was already
	// quantised to a few dozen grey levels — on those, JPEG is larger at
	// every quality setting. Whichever comes out smaller wins, and if neither
	// beats the source the page is left exactly as it arrived.
	// The reference the candidates are scored against. A resampled page has
	// no pixel-to-pixel reference, so for those the resolution floor is the
	// guard instead.
	var ref *image.Gray
	if resampled == img {
		ref = grayOf(img)
	}

	best := raw
	// consider accepts a candidate if it is smaller than what we have and
	// still clears the profile's quality bar. It reports whether it was
	// accepted, so the caller can stop climbing the ladder.
	consider := func(out []byte) bool {
		if len(out) >= len(best) {
			return false
		}
		if ref != nil {
			cand, _, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				return false
			}
			if ssim(ref, grayOf(cand)) < p.minSSIM {
				return false // too lossy for this profile, whatever it saves
			}
		}
		best = out
		return true
	}

	// Only one of the two paths is worth trying per page, and which one is
	// decided by the source. A release already quantised to a small palette
	// is bigger as a JPEG at every quality setting — measured, not assumed —
	// so running that ladder would burn time to reach a worse answer.
	if indexed, ok := resampled.(*image.Paletted); ok && len(indexed.Palette) <= smallPaletteLimit {
		for _, n := range p.paletteColors {
			cand, ok := reducePalette(indexed, n)
			if !ok {
				continue
			}
			// The quality gate reads the candidate before it is encoded. A
			// candidate that fails here never costs a deflate, and one that
			// passes is never decoded back to be checked — both answers are
			// identical to the round trip, because PNG loses nothing.
			if ref != nil && ssim(ref, grayOf(cand)) < p.minSSIM {
				continue
			}
			out, err := encodePNG(cand)
			if err != nil || len(out) >= len(best) {
				continue
			}
			best = out
			break // the most aggressive setting this page tolerates
		}
		page.data = best
		return page, nil
	}

	gray := toGrayIfMonochrome(resampled)
	for _, q := range p.qualities {
		if out, err := encodeJPEG(gray, q); err == nil && consider(out) {
			break // the most aggressive setting this page tolerates
		}
	}
	page.data = best
	return page, nil
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	// Both options default to true only when no option struct is passed at
	// all; supplying one makes them take their zero value, which costs
	// several percent for nothing.
	opts := &jpegli.EncodingOptions{
		Quality:              quality,
		OptimizeCoding:       true,
		AdaptiveQuantization: true,
	}
	if err := jpegli.Encode(&buf, img, opts); err != nil {
		return nil, fmt.Errorf("cannot encode page: %w", err)
	}
	return buf.Bytes(), nil
}

// smallPaletteLimit is the palette size below which a page is treated as
// already-quantised line art rather than a photograph.
const smallPaletteLimit = 64

// reducePalette thins an indexed page down to the colours it actually leans
// on. It only applies to pages that are already indexed: those are the
// scanlation releases where this is the one effective lever. Anything else is
// left for the JPEG path.
//
// It stops short of encoding, because PNG is lossless: the candidate it
// returns is pixel for pixel what the encoded file would decode back to, so
// the quality gate can read it here instead of paying for a deflate and an
// inflate to see the same pixels.
func reducePalette(img image.Image, maxColors int) (*image.Paletted, bool) {
	if maxColors <= 0 {
		return nil, false
	}
	src, ok := img.(*image.Paletted)
	if !ok || len(src.Palette) <= maxColors {
		return nil, false
	}

	counts := make([]int, len(src.Palette))
	for _, idx := range src.Pix {
		if int(idx) < len(counts) {
			counts[idx]++
		}
	}
	keep := make([]int, 0, len(counts))
	for i, c := range counts {
		if c > 0 {
			keep = append(keep, i)
		}
	}
	if len(keep) <= maxColors {
		return nil, false // already within budget; nothing to gain
	}
	sort.Slice(keep, func(i, j int) bool { return counts[keep[i]] > counts[keep[j]] })
	keep = keep[:maxColors]

	newPalette := make(color.Palette, len(keep))
	for i, idx := range keep {
		newPalette[i] = src.Palette[idx]
	}

	// Map every original entry to the nearest surviving colour once, then
	// remap the pixels through that table.
	remap := make([]uint8, len(src.Palette))
	for i, c := range src.Palette {
		remap[i] = uint8(newPalette.Index(c))
	}

	dst := image.NewPaletted(src.Bounds(), newPalette)
	for i, idx := range src.Pix {
		if int(idx) < len(remap) {
			dst.Pix[i] = remap[idx]
		}
	}
	return dst, true
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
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
	short := w
	if h < short {
		short = h
	}
	if short <= p.resampleAbove {
		return img
	}
	target := p.resampleTo
	if target < minShortEdge {
		target = minShortEdge
	}
	if target >= short {
		return img
	}

	scale := float64(target) / float64(short)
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
