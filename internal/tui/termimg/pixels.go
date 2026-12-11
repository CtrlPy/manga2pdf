package termimg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	stddraw "image/draw"
	"image/png"

	"github.com/BourgeoisBear/rasterm"
	"golang.org/x/image/draw"
)

// The three pixel protocols. Encoding each of them is rasterm's job; deciding
// which one to use, how big to make the image and how to take it away again is
// this file's.
//
// rasterm's own capability checks are not used: they read environment
// variables only and say so in their comments. What the terminal answers when
// it is asked is better evidence, and that is what caps.go collects.

// kittyChunk is how much base64 goes in one escape. The protocol's limit is
// four kilobytes of payload per chunk.
const kittyChunk = 4096

// KittyEscape is an image placed at the cursor, sized to a number of character
// cells, under an id so that it can be removed again later.
//
// This is written out here rather than handed to rasterm for one reason: the
// quiet flag. Without q=2 the terminal answers every transmission with
// ESC _ G i=… ; OK ESC \, and that answer arrives on the tty as input. In a
// full-screen interface the input is being read by tcell, which would make
// sense of it as best it could — so an image appearing would press keys.
// Verified in Konsole: without the flag the reply is there, with it the
// picture arrives in silence.
func KittyEscape(img image.Image, cols, rows int, id uint32) ([]byte, error) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		return nil, fmt.Errorf("kitty: %w", err)
	}
	data := base64.StdEncoding.EncodeToString(raw.Bytes())
	if data == "" {
		return nil, fmt.Errorf("kitty: nothing to send")
	}

	var b bytes.Buffer
	for first := true; len(data) > 0; first = false {
		n := kittyChunk
		if n > len(data) {
			n = len(data)
		}
		part := data[:n]
		data = data[n:]
		more := 0
		if len(data) > 0 {
			more = 1
		}
		b.WriteString("\x1b_G")
		if first {
			// a=T transmit and display, f=100 PNG, t=d the data is here,
			// q=2 say nothing back.
			fmt.Fprintf(&b, "a=T,f=100,t=d,q=2,i=%d,c=%d,r=%d,m=%d", id, cols, rows, more)
		} else {
			fmt.Fprintf(&b, "q=2,m=%d", more)
		}
		b.WriteByte(';')
		b.WriteString(part)
		b.WriteString("\x1b\\")
	}
	return b.Bytes(), nil
}

// KittyClear removes a placement and frees the image behind it. kitty is the
// only one of the three that can be told to take an image away; the others
// are removed by painting over the cells they were drawn in.
func KittyClear(id uint32) []byte {
	return []byte(fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id))
}

// ITermEscape is an image inline, sized in character cells.
func ITermEscape(img image.Image, cols, rows int) ([]byte, error) {
	var b bytes.Buffer
	err := rasterm.ItermWriteImageWithOptions(&b, img, rasterm.ItermImgOpts{
		Width:             fmt.Sprintf("%d", cols),
		Height:            fmt.Sprintf("%d", rows),
		DisplayInline:     true,
		IgnoreAspectRatio: true,
	})
	if err != nil {
		return nil, fmt.Errorf("iterm2: %w", err)
	}
	return b.Bytes(), nil
}

// SixelEscape is an image as sixels. Sixel is a paletted format, so the image
// is reduced to a colour table first — see quantise for which one.
func SixelEscape(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	if err := rasterm.SixelWriteImage(&b, quantise(img)); err != nil {
		return nil, fmt.Errorf("sixel: %w", err)
	}
	return b.Bytes(), nil
}

// greyLevels is how many shades a grey page is reduced to for sixel. Sixel
// encodes one pass per colour, so the table is not free; at sixty-four levels
// the banding is already below what a scan's own noise shows, and the output
// is a quarter the size of a full table.
const greyLevels = 64

// quantise reduces an image to a palette.
//
// A manga page is grey, and a grey page gets the whole table as greys rather
// than the handful a general-purpose colour cube would spare it — the
// difference is visible immediately on screentone. Only a page that actually
// has colour in it pays for a colour table, and that one is dithered, because
// a coarse colour cube without dithering bands the sky in a colour plate.
func quantise(img image.Image) *image.Paletted {
	b := img.Bounds()
	if coloured(img) {
		out := image.NewPaletted(b, palette.Plan9)
		stddraw.FloydSteinberg.Draw(out, b, img, b.Min)
		return out
	}
	out := image.NewPaletted(b, greyPalette(greyLevels))
	stddraw.Draw(out, b, img, b.Min, stddraw.Src)
	return out
}

func greyPalette(n int) color.Palette {
	if n < 2 {
		n = 2
	}
	pal := make(color.Palette, n)
	for i := range pal {
		v := uint8(i * 255 / (n - 1))
		pal[i] = color.RGBA{R: v, G: v, B: v, A: 0xff}
	}
	return pal
}

// colourThreshold is how far apart two channels have to be before a page
// counts as coloured. Scans are rarely neutral — paper yellows and scanners
// drift — so a small difference across the whole page is still a grey page.
const colourThreshold = 24

// coloured samples the image rather than reading all of it: a colour plate
// announces itself within a few hundred pixels, and a page preview is redrawn
// on every resize.
func coloured(img image.Image) bool {
	b := img.Bounds()
	stepX, stepY := b.Dx()/48, b.Dy()/48
	if stepX < 1 {
		stepX = 1
	}
	if stepY < 1 {
		stepY = 1
	}
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(bl>>8)
			if abs(r8-g8) > colourThreshold || abs(g8-b8) > colourThreshold ||
				abs(r8-b8) > colourThreshold {
				return true
			}
		}
	}
	return false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// scaleTo resizes an image to a pixel size, which is what the pixel protocols
// need: kitty will scale an image to fit the cells it was given, but sixel
// will not, and sending more pixels than the pane can show is bytes down the
// tty for nothing.
func scaleTo(src image.Image, w, h int) image.Image {
	return reduce(src, w, h)
}

// reduce scales an image down, halving it first when the reduction is steep.
//
// A resampling filter's cost grows with how far it has to reach, and reaching
// is exactly what it does on a steep reduction: taking a scanned page down to
// a thumbnail twenty cells wide, CatmullRom samples a couple of hundred source
// pixels for every output pixel, and one thumbnail measured 643 ms. Halving
// first is a handful of passes over ever-smaller images — the whole chain
// costs about twice the first one — and leaves the filter a reduction it can
// do in one reach.
//
// Averaging four pixels into one is what a box filter does, and at a halving
// that is the correct answer rather than an approximation of one.
func reduce(src image.Image, w, h int) image.Image {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	b := src.Bounds()
	cur := src
	if b.Dx()/2 >= w && b.Dy()/2 >= h {
		// Halving reads every pixel several times over, and reading a pixel
		// out of a JPEG's three planes converts it from Y'CbCr every time.
		// One pass to lay it out flat first is cheaper than the four per
		// output pixel that follow.
		cur = flatten(src)
		b = cur.Bounds()
	}
	for b.Dx()/2 >= w && b.Dy()/2 >= h && b.Dx() > 1 && b.Dy() > 1 {
		cur = halve(cur)
		b = cur.Bounds()
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), cur, cur.Bounds(), draw.Src, nil)
	return dst
}

// flatten copies an image into packed RGBA bytes, which every later pass
// reads directly. image/draw has a fast path for each of the formats a page
// arrives in.
func flatten(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	stddraw.Draw(out, out.Bounds(), src, b.Min, stddraw.Src)
	return out
}

// halve averages each 2x2 block into one pixel.
func halve(src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx()/2, b.Dy()/2
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if rgba, ok := src.(*image.RGBA); ok {
		halveRGBA(rgba, out)
		return out
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, bl, a uint32
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					cr, cg, cb, ca := src.At(b.Min.X+x*2+dx, b.Min.Y+y*2+dy).RGBA()
					r, g, bl, a = r+cr, g+cg, bl+cb, a+ca
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i] = uint8(r >> 10)
			out.Pix[i+1] = uint8(g >> 10)
			out.Pix[i+2] = uint8(bl >> 10)
			out.Pix[i+3] = uint8(a >> 10)
		}
	}
	return out
}

// halveRGBA is the same over packed bytes, which is what every step after the
// first works on.
func halveRGBA(src, out *image.RGBA) {
	b := src.Bounds()
	w, h := out.Bounds().Dx(), out.Bounds().Dy()
	for y := 0; y < h; y++ {
		r0 := src.PixOffset(b.Min.X, b.Min.Y+y*2)
		r1 := src.PixOffset(b.Min.X, b.Min.Y+y*2+1)
		o := out.PixOffset(0, y)
		for x := 0; x < w; x++ {
			for c := 0; c < 4; c++ {
				sum := int(src.Pix[r0+c]) + int(src.Pix[r0+4+c]) +
					int(src.Pix[r1+c]) + int(src.Pix[r1+4+c])
				out.Pix[o+c] = uint8(sum / 4)
			}
			r0 += 8
			r1 += 8
			o += 4
		}
	}
}
