package termimg

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"
)

// Drawing an image out of character cells, which is what every terminal can
// do and therefore what the preview falls back to.
//
// A cell holds exactly two colours — one foreground, one background — so the
// question for each cell is: given its subpixels, which two-colour split and
// which glyph lose the least? That is answered exactly, by trying all of them,
// rather than by thresholding on brightness the way most libraries do.
// Thresholding picks the wrong glyph whenever a cell's detail is coloured
// rather than merely light or dark, and on manga line art it visibly thickens
// strokes.
//
// Colours are averaged in linear light. Averaging gamma-encoded sRGB darkens
// midtones, and is the single commonest cause of muddy terminal images.

// Mode is how finely one cell is divided.
type Mode int

const (
	// ModeHalf divides a cell in two, using U+2580 alone. Every terminal and
	// every font has it.
	ModeHalf Mode = iota
	// ModeQuadrant divides it in four, using the sixteen Block Elements
	// glyphs. They have been in Unicode since 1.0, so this is as safe as half
	// blocks and strictly sharper.
	ModeQuadrant
	// ModeSextant divides it in six, using Symbols for Legacy Computing.
	// Sharper again, but the block is from Unicode 13 and a font may not have
	// it — a page drawn in tofu is worse than a slightly coarser one.
	ModeSextant
)

func (m Mode) String() string {
	switch m {
	case ModeQuadrant:
		return "quadrants"
	case ModeSextant:
		return "sextants"
	default:
		return "half blocks"
	}
}

// subdivision is how many subpixels a cell carries, across and down.
func (m Mode) subdivision() (sx, sy int) {
	switch m {
	case ModeQuadrant:
		return 2, 2
	case ModeSextant:
		return 2, 3
	default:
		return 1, 2
	}
}

// ArtCell is one character cell: a glyph and the two colours it is drawn in.
type ArtCell struct {
	R      rune
	Fg, Bg color.RGBA
}

// Art is an image drawn as character cells, row-major.
type Art struct {
	Cols, Rows int
	Cells      []ArtCell
}

// At is the cell at a position, or a blank one outside the image.
func (a Art) At(col, row int) ArtCell {
	if col < 0 || row < 0 || col >= a.Cols || row >= a.Rows {
		return ArtCell{R: ' '}
	}
	return a.Cells[row*a.Cols+col]
}

// Options controls the drawing.
type Options struct {
	Mode Mode
	// Cols and Rows are the size of the drawing in character cells.
	Cols, Rows int
	// AutoContrast stretches the brightness to the full range. Manga scans are
	// usually washed-out grey rather than true black on white, and at small
	// sizes this recovers a lot of apparent sharpness.
	AutoContrast bool
	// Gamma is applied before downscaling: below 1 darkens, which keeps thin
	// strokes from vanishing on a heavy reduction. Zero and 1 both mean none.
	Gamma float64
}

// Fit is the cell size that keeps an image's proportions inside a pane.
//
// A terminal cell is about twice as tall as it is wide, so the pixel size of a
// cell has to come into it; ignoring it squashes the page to half its height.
func Fit(imgW, imgH, maxCols, maxRows, cellW, cellH int) (cols, rows int) {
	if imgW <= 0 || imgH <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 1, 1
	}
	if cellW <= 0 {
		cellW = 8
	}
	if cellH <= 0 {
		cellH = 17
	}
	// The drawing is rows*cellH tall and cols*cellW wide; set that ratio equal
	// to the image's and solve.
	want := float64(imgH) / float64(imgW) * float64(cellW) / float64(cellH)
	cols = maxCols
	rows = int(math.Round(float64(cols) * want))
	if rows > maxRows {
		rows = maxRows
		if want > 0 {
			cols = int(math.Round(float64(rows) / want))
		}
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols > maxCols {
		cols = maxCols
	}
	if rows > maxRows {
		rows = maxRows
	}
	return cols, rows
}

// RenderArt draws an image into character cells.
func RenderArt(src image.Image, o Options) Art {
	if o.Cols < 1 || o.Rows < 1 {
		return Art{}
	}
	sx, sy := o.Mode.subdivision()
	pw, ph := o.Cols*sx, o.Rows*sy

	// CatmullRom for the last step, not a box filter. For line art the
	// difference is the point: a box filter turns a thin stroke into uniform
	// grey, while CatmullRom's negative lobes keep the edge. reduce halves
	// the way down to it, because reaching across a whole page for every
	// output pixel is what made a thumbnail take two thirds of a second.
	dst, ok := reduce(src, pw, ph).(*image.RGBA)
	if !ok {
		dst = image.NewRGBA(image.Rect(0, 0, pw, ph))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	}

	lin := make([][3]float64, pw*ph)
	for i := range lin {
		p := dst.Pix[i*4 : i*4+3]
		lin[i] = [3]float64{srgbToLinear(p[0]), srgbToLinear(p[1]), srgbToLinear(p[2])}
	}
	if o.Gamma > 0 && o.Gamma != 1 {
		for i := range lin {
			for c := 0; c < 3; c++ {
				lin[i][c] = math.Pow(lin[i][c], o.Gamma)
			}
		}
	}
	if o.AutoContrast {
		autoContrast(lin)
	}

	art := Art{Cols: o.Cols, Rows: o.Rows, Cells: make([]ArtCell, o.Cols*o.Rows)}
	cell := make([][3]float64, sx*sy)
	for row := 0; row < o.Rows; row++ {
		for col := 0; col < o.Cols; col++ {
			// Gather the subpixels in glyph bit order: left to right, top to
			// bottom.
			k := 0
			for yy := 0; yy < sy; yy++ {
				for xx := 0; xx < sx; xx++ {
					cell[k] = lin[(row*sy+yy)*pw+(col*sx+xx)]
					k++
				}
			}
			mask, fg, bg := bestPartition(cell)
			art.Cells[row*o.Cols+col] = ArtCell{
				R:  glyphFor(o.Mode, mask),
				Fg: toRGBA(fg),
				Bg: toRGBA(bg),
			}
		}
	}
	return art
}

// bestPartition finds the two-colour split of a cell's subpixels that loses
// the least, and returns the bitmask of the subpixels that go to the
// foreground along with the two colours.
//
// It is an exact search over every partition. There are at most six
// subpixels, so at most sixty-four candidates per cell, which is cheap enough
// not to be worth approximating.
func bestPartition(px [][3]float64) (bestMask int, fg, bg [3]float64) {
	n := len(px)
	best := math.Inf(1)
	for mask := 0; mask < 1<<n; mask++ {
		var sumF, sumB [3]float64
		cntF, cntB := 0, 0
		for i := 0; i < n; i++ {
			if mask&(1<<i) != 0 {
				for c := 0; c < 3; c++ {
					sumF[c] += px[i][c]
				}
				cntF++
			} else {
				for c := 0; c < 3; c++ {
					sumB[c] += px[i][c]
				}
				cntB++
			}
		}
		var mf, mb [3]float64
		for c := 0; c < 3; c++ {
			if cntF > 0 {
				mf[c] = sumF[c] / float64(cntF)
			}
			if cntB > 0 {
				mb[c] = sumB[c] / float64(cntB)
			}
		}
		// A flat cell is described equally well by every partition, and the
		// first one tried puts everything in the background. Leaving the
		// foreground at zero would then paint a blank glyph black on white:
		// invisible until something inverts the cell, and then not. An empty
		// side takes the other side's colour.
		if cntF == 0 {
			mf = mb
		}
		if cntB == 0 {
			mb = mf
		}
		e := 0.0
		for i := 0; i < n; i++ {
			ref := mb
			if mask&(1<<i) != 0 {
				ref = mf
			}
			e += weightedSqDist(px[i], ref)
		}
		if e < best {
			best, bestMask, fg, bg = e, mask, mf, mb
		}
	}
	return bestMask, fg, bg
}

// lumaWeights approximate how much each channel matters to the eye. Weighting
// the error this way stops the search trading brightness detail away to match
// a hue, which on near-monochrome manga is exactly the wrong trade.
var lumaWeights = [3]float64{0.2126, 0.7152, 0.0722}

func weightedSqDist(a, b [3]float64) float64 {
	s := 0.0
	for c := 0; c < 3; c++ {
		d := a[c] - b[c]
		s += lumaWeights[c] * d * d
	}
	return s
}

// quadrantGlyphs is indexed by a four-bit mask: bit 0 top left, 1 top right,
// 2 bottom left, 3 bottom right.
var quadrantGlyphs = [16]rune{
	0: ' ', 1: '▘', 2: '▝', 3: '▀',
	4: '▖', 5: '▌', 6: '▞', 7: '▛',
	8: '▗', 9: '▚', 10: '▐', 11: '▜',
	12: '▄', 13: '▙', 14: '▟', 15: '█',
}

// sextantGlyph maps a six-bit mask to a rune. Symbols for Legacy Computing
// runs from U+1FB00 and deliberately leaves out the two patterns that already
// existed as Block Elements — the left and right halves. Forgetting those two
// holes shifts every glyph above mask 21 by one and garbles the whole image,
// which is the classic way to get this wrong.
func sextantGlyph(mask int) rune {
	switch mask {
	case 0:
		return ' '
	case 63:
		return '█'
	case 21:
		return '▌'
	case 42:
		return '▐'
	}
	off := mask - 1
	if mask > 21 {
		off--
	}
	if mask > 42 {
		off--
	}
	return rune(0x1FB00 + off)
}

func glyphFor(m Mode, mask int) rune {
	switch m {
	case ModeQuadrant:
		return quadrantGlyphs[mask]
	case ModeSextant:
		return sextantGlyph(mask)
	default:
		// Two subpixels: bit 0 is the top. The upper half block carries both
		// colours, so only which half is foreground matters.
		switch mask {
		case 0:
			return ' '
		case 3:
			return '█'
		case 1:
			return '▀'
		default:
			return '▄'
		}
	}
}

func toRGBA(c [3]float64) color.RGBA {
	return color.RGBA{
		R: linearToSRGB(c[0]), G: linearToSRGB(c[1]), B: linearToSRGB(c[2]), A: 0xff,
	}
}

func srgbToLinear(v uint8) float64 {
	f := float64(v) / 255
	if f <= 0.04045 {
		return f / 12.92
	}
	return math.Pow((f+0.055)/1.055, 2.4)
}

func linearToSRGB(f float64) uint8 {
	switch {
	case f <= 0:
		return 0
	case f >= 1:
		return 255
	}
	var s float64
	if f <= 0.0031308 {
		s = f * 12.92
	} else {
		s = 1.055*math.Pow(f, 1/2.4) - 0.055
	}
	return uint8(math.Round(s * 255))
}

// autoContrast stretches brightness to the full range between the half-percent
// and ninety-nine-and-a-half-percent points, so that a few stray black or
// white pixels cannot defeat it.
func autoContrast(lin [][3]float64) {
	if len(lin) == 0 {
		return
	}
	const bins = 1024
	var hist [bins]int
	lum := make([]float64, len(lin))
	for i, p := range lin {
		l := lumaWeights[0]*p[0] + lumaWeights[1]*p[1] + lumaWeights[2]*p[2]
		lum[i] = l
		b := int(l * (bins - 1))
		if b < 0 {
			b = 0
		}
		if b >= bins {
			b = bins - 1
		}
		hist[b]++
	}
	lo, hi := percentile(&hist, len(lin), 0.005), percentile(&hist, len(lin), 0.995)
	if hi-lo < 1e-6 {
		return
	}
	for i := range lin {
		if lum[i] <= 0 {
			continue
		}
		stretched := math.Max(0, math.Min(1, (lum[i]-lo)/(hi-lo)))
		scale := stretched / lum[i]
		for c := 0; c < 3; c++ {
			lin[i][c] = math.Min(1, lin[i][c]*scale)
		}
	}
}

func percentile(hist *[1024]int, total int, p float64) float64 {
	target := int(float64(total) * p)
	acc := 0
	for i, n := range hist {
		acc += n
		if acc >= target {
			return float64(i) / float64(len(hist)-1)
		}
	}
	return 1
}
