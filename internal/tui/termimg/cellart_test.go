package termimg

import (
	"image"
	"image/color"
	"math"
	"testing"

	"golang.org/x/image/draw"
)

// Every mask has to map to its own glyph, and the two holes in the sextant
// block have to be accounted for. Getting the holes wrong shifts every glyph
// above mask 21 by one, which garbles the whole image — and it garbles it
// consistently, so it looks like a rendering bug rather than a table bug.
func TestSextantGlyphsAreAllDistinct(t *testing.T) {
	seen := map[rune]int{}
	for mask := 0; mask < 64; mask++ {
		g := sextantGlyph(mask)
		if prev, ok := seen[g]; ok {
			t.Errorf("masks %d and %d both give %q", prev, mask, g)
		}
		seen[g] = mask
	}
}

func TestSextantHolesAreBlockElements(t *testing.T) {
	cases := map[int]rune{0: ' ', 21: '▌', 42: '▐', 63: '█'}
	for mask, want := range cases {
		if got := sextantGlyph(mask); got != want {
			t.Errorf("mask %d = %q, want %q", mask, got, want)
		}
	}
	// The first and last of the Symbols for Legacy Computing range, which is
	// where the off-by-one from the holes would show.
	if got := sextantGlyph(1); got != 0x1FB00 {
		t.Errorf("mask 1 = %U, want U+1FB00", got)
	}
	if got := sextantGlyph(62); got != 0x1FB3B {
		t.Errorf("mask 62 = %U, want U+1FB3B", got)
	}
	// Either side of each hole.
	if got := sextantGlyph(22); got != 0x1FB14 {
		t.Errorf("mask 22 = %U, want U+1FB14", got)
	}
	if got := sextantGlyph(43); got != 0x1FB28 {
		t.Errorf("mask 43 = %U, want U+1FB28", got)
	}
}

func TestQuadrantGlyphsAreAllDistinct(t *testing.T) {
	seen := map[rune]bool{}
	for mask := 0; mask < 16; mask++ {
		g := quadrantGlyphs[mask]
		if seen[g] {
			t.Errorf("mask %d repeats glyph %q", mask, g)
		}
		seen[g] = true
	}
}

// solid builds an image of one colour.
func solid(w, h int, c color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[i*4] = c.R
		img.Pix[i*4+1] = c.G
		img.Pix[i*4+2] = c.B
		img.Pix[i*4+3] = 0xff
	}
	return img
}

// halves builds an image whose top half is one colour and bottom half another.
func halves(w, h int, top, bottom color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		c := top
		if y >= h/2 {
			c = bottom
		}
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 0xff
		}
	}
	return img
}

var (
	white = color.RGBA{0xff, 0xff, 0xff, 0xff}
	black = color.RGBA{0, 0, 0, 0xff}
)

func TestRenderArt_FillsExactlyTheCellsItWasGiven(t *testing.T) {
	for _, m := range []Mode{ModeHalf, ModeQuadrant, ModeSextant} {
		art := RenderArt(solid(100, 100, white), Options{Mode: m, Cols: 13, Rows: 7})
		if art.Cols != 13 || art.Rows != 7 {
			t.Errorf("%v: drew %dx%d, want 13x7", m, art.Cols, art.Rows)
		}
		if len(art.Cells) != 13*7 {
			t.Errorf("%v: %d cells for a 13x7 drawing", m, len(art.Cells))
		}
	}
}

// A page of one colour must come back as that colour, not as a slightly
// different one: averaging in the wrong space shows up here first.
func TestRenderArt_AFlatColourSurvivesUntouched(t *testing.T) {
	for _, c := range []color.RGBA{white, black, {0x80, 0x80, 0x80, 0xff}, {0xe8, 0x59, 0x3c, 0xff}} {
		art := RenderArt(solid(60, 60, c), Options{Mode: ModeQuadrant, Cols: 6, Rows: 6})
		for i, cell := range art.Cells {
			for _, got := range []color.RGBA{cell.Fg, cell.Bg} {
				if absDiff(got.R, c.R) > 1 || absDiff(got.G, c.G) > 1 || absDiff(got.B, c.B) > 1 {
					t.Fatalf("cell %d of a flat %v page came back %v", i, c, got)
				}
			}
		}
	}
}

func absDiff(a, b uint8) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

// A hard edge must stay a hard edge. Averaging the two halves into one grey —
// which is what a renderer that does not search the partitions does — is the
// failure this guards.
func TestRenderArt_AHardEdgeIsNotAveragedAway(t *testing.T) {
	art := RenderArt(halves(40, 40, white, black), Options{Mode: ModeHalf, Cols: 1, Rows: 1})
	cell := art.At(0, 0)
	if cell.R != '▀' && cell.R != '▄' {
		t.Fatalf("a half-white half-black cell came back as %q", cell.R)
	}
	light, dark := cell.Fg, cell.Bg
	if cell.R == '▄' {
		light, dark = cell.Bg, cell.Fg
	}
	// Not exactly black and white: the resampling kernel reaches across the
	// boundary, and at a forty-to-one reduction it reaches a long way. What
	// matters is that the two halves are still two, rather than one grey.
	if light.R < 0xc0 || dark.R > 0x40 {
		t.Errorf("the edge was averaged away: %v over %v", light, dark)
	}
}

// Dividing a cell more finely has to describe the image better, or there is
// no reason to have the finer modes at all.
func TestFinerModesAreCloserToTheOriginal(t *testing.T) {
	src := lineArt(240, 240)
	const cols, rows = 30, 30
	var last float64
	for i, m := range []Mode{ModeHalf, ModeQuadrant, ModeSextant} {
		e := artError(src, Options{Mode: m, Cols: cols, Rows: rows})
		t.Logf("%-12v rms %.4f", m, e)
		if i > 0 && e > last {
			t.Errorf("%v scores %.4f, worse than the coarser mode's %.4f", m, e, last)
		}
		last = e
	}
}

// lineArt draws thin strokes on white — the thing a manga page is made of and
// the thing a brightness threshold ruins.
func lineArt(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = 0xff, 0xff, 0xff, 0xff
	}
	set := func(x, y int) {
		if x < 0 || y < 0 || x >= w || y >= h {
			return
		}
		i := (y*w + x) * 4
		img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 0, 0, 0
	}
	for x := 0; x < w; x++ {
		set(x, h/3)                                           // a horizontal rule
		set(x, int(float64(h)*0.7+12*math.Sin(float64(x)/9))) // a wavy one
	}
	for y := 0; y < h; y++ {
		set(w/4, y)
		set(y*w/h, y) // a diagonal
	}
	return img
}

// artError is the root-mean-square difference between the drawing and the
// original, both reconstructed on one fine grid. The drawing has to be put
// back into pixels to be compared at all: a cell's error against its own
// subpixels says nothing, because two subpixels and two colours describe each
// other exactly whatever the image was.
func artError(src image.Image, o Options) float64 {
	const fine = 6 // divides evenly by every mode's subdivision
	pw, ph := o.Cols*fine, o.Rows*fine
	ref := image.NewRGBA(image.Rect(0, 0, pw, ph))
	draw.CatmullRom.Scale(ref, ref.Bounds(), src, src.Bounds(), draw.Src, nil)

	sx, sy := o.Mode.subdivision()
	bw, bh := fine/sx, fine/sy
	art := RenderArt(src, o)

	var sum float64
	var n int
	for row := 0; row < o.Rows; row++ {
		for col := 0; col < o.Cols; col++ {
			cell := art.At(col, row)
			mask := maskOf(o.Mode, cell.R)
			for k := 0; k < sx*sy; k++ {
				yy, xx := k/sx, k%sx
				c := cell.Bg
				if mask&(1<<k) != 0 {
					c = cell.Fg
				}
				got := srgbToLinear(c.R)
				for py := 0; py < bh; py++ {
					for px := 0; px < bw; px++ {
						x := col*fine + xx*bw + px
						y := row*fine + yy*bh + py
						want := srgbToLinear(ref.Pix[(y*pw+x)*4])
						d := want - got
						sum += d * d
						n++
					}
				}
			}
		}
	}
	return math.Sqrt(sum / float64(n))
}

// maskOf reads a glyph back into the subpixel pattern it stands for.
func maskOf(m Mode, r rune) int {
	sx, sy := m.subdivision()
	for mask := 0; mask < 1<<(sx*sy); mask++ {
		if glyphFor(m, mask) == r {
			return mask
		}
	}
	return 0
}

// Fit keeps a page's proportions and never asks for more room than it has.
func TestFitKeepsTheProportionsOfAPage(t *testing.T) {
	// A page is taller than it is wide, and a cell is taller than it is wide,
	// so the two partly cancel.
	cols, rows := Fit(800, 1130, 100, 60, 9, 20)
	if cols < 1 || rows < 1 || cols > 100 || rows > 60 {
		t.Fatalf("Fit gave %dx%d inside 100x60", cols, rows)
	}
	gotRatio := float64(rows*20) / float64(cols*9)
	wantRatio := 1130.0 / 800.0
	if math.Abs(gotRatio-wantRatio) > 0.05 {
		t.Errorf("drawn shape is %.3f, the page is %.3f", gotRatio, wantRatio)
	}
}

func TestFitNeverOverflowsThePane(t *testing.T) {
	for _, c := range [][6]int{
		{800, 1130, 10, 60, 9, 20}, {800, 1130, 200, 5, 9, 20},
		{1130, 800, 40, 40, 9, 20}, {1, 10000, 50, 50, 9, 20},
		{10000, 1, 50, 50, 9, 20}, {800, 1130, 1, 1, 0, 0},
	} {
		cols, rows := Fit(c[0], c[1], c[2], c[3], c[4], c[5])
		if cols < 1 || rows < 1 || cols > c[2] || rows > c[3] {
			t.Errorf("Fit%v = %dx%d", c, cols, rows)
		}
	}
}

func TestFitSurvivesNonsense(t *testing.T) {
	for _, c := range [][6]int{{0, 0, 10, 10, 9, 20}, {800, 1130, 0, 0, 9, 20}, {-5, -5, -5, -5, -5, -5}} {
		cols, rows := Fit(c[0], c[1], c[2], c[3], c[4], c[5])
		if cols < 1 || rows < 1 {
			t.Errorf("Fit%v = %dx%d", c, cols, rows)
		}
	}
}
