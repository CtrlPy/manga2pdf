// Package cellart renders images as Unicode block characters with truecolor
// SGR, the universal fallback that works in every terminal.
//
// Three modes, in increasing spatial resolution per character cell:
//
//	Half     2 subpixels per cell (1 wide x 2 tall), glyph U+2580 only.
//	Quadrant 4 subpixels (2x2), 16 glyphs from the Block Elements block.
//	Sextant  6 subpixels (2x3), 64 glyphs from Symbols for Legacy Computing
//	         (Unicode 13, 2020). Highest resolution, but needs a modern font.
//
// Every mode emits exactly two colors per cell (a foreground and a background),
// because that is all a terminal cell can hold. The interesting problem is
// therefore: given N subpixel colors, choose the 2-color partition and the
// glyph that minimize error. We solve it exactly by enumerating all 2^N
// partitions -- 64 at worst, which is cheap -- rather than thresholding on
// luminance the way most Go libraries do. Thresholding picks the wrong glyph
// whenever a cell's detail is chromatic rather than tonal, and on manga line
// art it visibly thickens strokes.
//
// Colors are averaged in LINEAR light, not gamma-encoded sRGB. Averaging in
// sRGB darkens midtones and is the single most common cause of muddy terminal
// image output.
package cellart

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

type Mode int

const (
	Half Mode = iota
	Quadrant
	Sextant
)

func ParseMode(s string) Mode {
	switch strings.ToLower(s) {
	case "quadrant", "quad":
		return Quadrant
	case "sextant", "sext":
		return Sextant
	default:
		return Half
	}
}

func (m Mode) String() string {
	switch m {
	case Quadrant:
		return "quadrant"
	case Sextant:
		return "sextant"
	default:
		return "half"
	}
}

// subdivision returns how many subpixels per cell, horizontally and vertically.
func (m Mode) subdivision() (sx, sy int) {
	switch m {
	case Quadrant:
		return 2, 2
	case Sextant:
		return 2, 3
	default:
		return 1, 2
	}
}

// Options controls rendering.
type Options struct {
	Mode Mode
	// Cols, Rows are the character-cell dimensions of the target pane.
	Cols, Rows int
	// CellW, CellH are the pixel dimensions of one cell, used to correct the
	// aspect ratio. Terminal cells are roughly twice as tall as they are wide,
	// so ignoring this squashes the image by ~2x.
	CellW, CellH int
	// AutoContrast stretches the luminance histogram to full range. Manga scans
	// are usually washed-out gray rather than true black-on-white; this
	// recovers a lot of apparent sharpness at small sizes.
	AutoContrast bool
	// Gamma applied before downscaling. <1 darkens (thickens strokes), >1
	// lightens. 1.0 is neutral. On heavy downscales of line art, a value
	// around 0.75 keeps thin strokes from vanishing.
	Gamma float64
}

// Fit computes the cell dimensions that preserve the image's aspect ratio
// inside a Cols x Rows pane, given the cell's pixel aspect.
func Fit(imgW, imgH, maxCols, maxRows, cellW, cellH int) (cols, rows int) {
	if cellW <= 0 {
		cellW = 8
	}
	if cellH <= 0 {
		cellH = 17
	}
	// Displayed height/width = (rows*cellH)/(cols*cellW). Set equal to the
	// image's aspect ratio and solve.
	want := float64(imgH) / float64(imgW) * float64(cellW) / float64(cellH)
	cols = maxCols
	rows = int(math.Round(float64(cols) * want))
	if rows > maxRows {
		rows = maxRows
		cols = int(math.Round(float64(rows) / want))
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
	return
}

// Render returns an ANSI string: Rows lines, each Cols cells wide, with a
// trailing SGR reset on every line so that a partial redraw cannot leak color
// into the rest of the TUI.
func Render(src image.Image, o Options) string {
	sx, sy := o.Mode.subdivision()
	pw, ph := o.Cols*sx, o.Rows*sy

	// Downscale with CatmullRom. For line art this matters: a box filter turns
	// thin strokes to uniform gray, while CatmullRom's negative lobes preserve
	// edge contrast. It is slower, but we are scaling once per page view.
	dst := image.NewRGBA(image.Rect(0, 0, pw, ph))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)

	// Convert to linear-light float once.
	lin := make([][3]float64, pw*ph)
	for i := 0; i < pw*ph; i++ {
		p := dst.Pix[i*4 : i*4+4]
		lin[i] = [3]float64{srgbToLinear(p[0]), srgbToLinear(p[1]), srgbToLinear(p[2])}
	}

	if o.Gamma > 0 && o.Gamma != 1.0 {
		for i := range lin {
			for c := 0; c < 3; c++ {
				lin[i][c] = math.Pow(lin[i][c], o.Gamma)
			}
		}
	}
	if o.AutoContrast {
		applyAutoContrast(lin)
	}

	var b strings.Builder
	b.Grow(o.Cols * o.Rows * 24)

	cell := make([][3]float64, sx*sy)
	for row := 0; row < o.Rows; row++ {
		var lastFg, lastBg [3]float64
		haveLast := false
		for col := 0; col < o.Cols; col++ {
			// Gather this cell's subpixels in glyph bit order: row-major,
			// left to right, top to bottom.
			k := 0
			for yy := 0; yy < sy; yy++ {
				for xx := 0; xx < sx; xx++ {
					lin := lin[(row*sy+yy)*pw+(col*sx+xx)]
					cell[k] = lin
					k++
				}
			}
			mask, fg, bg := bestPartition(cell)
			glyph := glyphFor(o.Mode, mask)

			// Emit SGR only when the colors actually change. On manga pages,
			// which are mostly flat white, this cuts output size by well over
			// half and makes redraws visibly faster.
			if !haveLast || fg != lastFg || bg != lastBg {
				writeSGR(&b, fg, bg)
				lastFg, lastBg, haveLast = fg, bg, true
			}
			b.WriteRune(glyph)
		}
		b.WriteString("\x1b[0m")
		if row != o.Rows-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// bestPartition finds the 2-color split of a cell's subpixels that minimizes
// total squared perceptual error. Returns the bitmask of subpixels assigned to
// the foreground, plus the two linear-light colors.
//
// This is an exact search over all 2^N partitions. N <= 6, so at most 64
// candidates per cell.
func bestPartition(px [][3]float64) (bestMask int, fg, bg [3]float64) {
	n := len(px)
	full := 1 << n
	bestErr := math.Inf(1)
	for mask := 0; mask < full; mask++ {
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
		if cntF > 0 {
			for c := 0; c < 3; c++ {
				mf[c] = sumF[c] / float64(cntF)
			}
		}
		if cntB > 0 {
			for c := 0; c < 3; c++ {
				mb[c] = sumB[c] / float64(cntB)
			}
		}
		e := 0.0
		for i := 0; i < n; i++ {
			ref := mb
			if mask&(1<<i) != 0 {
				ref = mf
			}
			e += perceptualSqDist(px[i], ref)
		}
		if e < bestErr {
			bestErr, bestMask, fg, bg = e, mask, mf, mb
		}
	}
	return
}

// lumaWeights approximate perceptual sensitivity; weighting the squared error
// this way keeps the search from trading away luminance detail to match hue,
// which on near-monochrome manga is exactly the wrong trade.
var lumaWeights = [3]float64{0.2126, 0.7152, 0.0722}

func perceptualSqDist(a, b [3]float64) float64 {
	s := 0.0
	for c := 0; c < 3; c++ {
		d := a[c] - b[c]
		s += lumaWeights[c] * d * d
	}
	return s
}

// ---- glyph tables ----

// quadrantGlyphs is indexed by a 4-bit mask: bit0 TL, bit1 TR, bit2 BL, bit3 BR.
var quadrantGlyphs = [16]rune{
	0: ' ', 1: '▘', 2: '▝', 3: '▀',
	4: '▖', 5: '▌', 6: '▞', 7: '▛',
	8: '▗', 9: '▚', 10: '▐', 11: '▜',
	12: '▄', 13: '▙', 14: '▟', 15: '█',
}

// sextantGlyph maps a 6-bit mask (bit0 TL, bit1 TR, bit2 ML, bit3 MR,
// bit4 BL, bit5 BR) to a rune. The Symbols for Legacy Computing block runs
// U+1FB00..U+1FB3B and deliberately OMITS the two masks that already exist as
// Block Elements: 0b010101 (left half) and 0b101010 (right half). Forgetting
// those two holes is the classic sextant bug -- it shifts every glyph above
// mask 21 by one and produces garbage.
func sextantGlyph(mask int) rune {
	switch mask {
	case 0:
		return ' '
	case 63:
		return '█'
	case 21: // left column
		return '▌'
	case 42: // right column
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
	case Quadrant:
		return quadrantGlyphs[mask]
	case Sextant:
		return sextantGlyph(mask)
	default:
		// Half mode: subpixel 0 is the top, 1 is the bottom. We always emit
		// the upper half block and let fg/bg carry the two colors, so the
		// mask from bestPartition is normalized here.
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

// ---- color ----

func writeSGR(b *strings.Builder, fg, bg [3]float64) {
	fr, fg8, fb := linearToSRGB(fg[0]), linearToSRGB(fg[1]), linearToSRGB(fg[2])
	br, bg8, bb := linearToSRGB(bg[0]), linearToSRGB(bg[1]), linearToSRGB(bg[2])
	b.WriteString("\x1b[38;2;")
	b.WriteString(strconv.Itoa(int(fr)))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(int(fg8)))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(int(fb)))
	b.WriteString(";48;2;")
	b.WriteString(strconv.Itoa(int(br)))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(int(bg8)))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(int(bb)))
	b.WriteByte('m')
}

func srgbToLinear(v uint8) float64 {
	f := float64(v) / 255.0
	if f <= 0.04045 {
		return f / 12.92
	}
	return math.Pow((f+0.055)/1.055, 2.4)
}

func linearToSRGB(f float64) uint8 {
	if f <= 0 {
		return 0
	}
	if f >= 1 {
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

// applyAutoContrast stretches luminance to the full range using 0.5th and
// 99.5th percentiles, so a few stray black or white pixels cannot defeat it.
func applyAutoContrast(lin [][3]float64) {
	if len(lin) == 0 {
		return
	}
	const bins = 1024
	var hist [bins]int
	lum := make([]float64, len(lin))
	for i, p := range lin {
		l := lumaWeights[0]*p[0] + lumaWeights[1]*p[1] + lumaWeights[2]*p[2]
		lum[i] = l
		bi := int(l * (bins - 1))
		if bi < 0 {
			bi = 0
		}
		if bi >= bins {
			bi = bins - 1
		}
		hist[bi]++
	}
	lo, hi := percentile(&hist, len(lin), 0.005), percentile(&hist, len(lin), 0.995)
	if hi-lo < 1e-6 {
		return
	}
	for i := range lin {
		if lum[i] <= 0 {
			continue
		}
		stretched := (lum[i] - lo) / (hi - lo)
		stretched = math.Max(0, math.Min(1, stretched))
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
	return 1.0
}

var _ = color.RGBA{}
