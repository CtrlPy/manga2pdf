package termimg

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// Turning the drawing back into a picture is the only way to look at what the
// cell renderer actually produces without reading it through a terminal, a
// font and a screenshot. It is how the claim "this is readable at a hundred
// columns" gets checked rather than asserted.
//
//	go test ./internal/tui/termimg -run TestContactSheet \
//	    -sheet /path/to/page.jpg -sheet-out /tmp/sheet
//
// It asserts nothing: it writes pictures to be looked at.
var (
	sheetFlag = flag.String("sheet", "", "draw this page with every renderer")
	sheetOut  = flag.String("sheet-out", "", "where to write the pictures")
	sheetZoom = flag.Float64("sheet-zoom", 1, "draw this much of the page, as the preview's zoom would")
)

func TestContactSheet(t *testing.T) {
	if *sheetFlag == "" || *sheetOut == "" {
		t.Skip("drawing a contact sheet needs -sheet and -sheet-out")
	}
	raw, err := os.ReadFile(*sheetFlag)
	if err != nil {
		t.Fatal(err)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(*sheetOut, 0o755); err != nil {
		t.Fatal(err)
	}

	if *sheetZoom > 1 {
		// The same crop the preview takes when it is zoomed in, low on the
		// page where the dialogue usually is.
		if sub, ok := src.(interface {
			SubImage(image.Rectangle) image.Image
		}); ok {
			b := src.Bounds()
			w, h := int(float64(b.Dx())/(*sheetZoom)), int(float64(b.Dy())/(*sheetZoom))
			x0 := b.Min.X + (b.Dx()-w)/2
			y0 := b.Min.Y + int(float64(b.Dy()-h)*0.75)
			src = sub.SubImage(image.Rect(x0, y0, x0+w, y0+h))
		}
		t.Logf("zoomed %.1fx: %v", *sheetZoom, src.Bounds())
	}

	// The cell of the terminal this was developed against.
	const cellW, cellH = 9, 20
	for _, size := range [][2]int{{60, 45}, {80, 56}, {100, 70}, {140, 90}} {
		for _, m := range []Mode{ModeHalf, ModeQuadrant, ModeSextant} {
			b := src.Bounds()
			cols, rows := Fit(b.Dx(), b.Dy(), size[0], size[1], cellW, cellH)
			art := RenderArt(src, Options{Mode: m, Cols: cols, Rows: rows})
			out := artToImage(art, m, cellW, cellH)
			name := filepath.Join(*sheetOut, fmt.Sprintf("%dx%d-%v.png", size[0], size[1], m))
			writePNGFile(t, name, out)
			t.Logf("%3dx%-3d %-12v -> %d x %d cells, rms %.4f",
				size[0], size[1], m, cols, rows, artError(src, Options{Mode: m, Cols: cols, Rows: rows}))
		}
	}
	// And the page itself, scaled to the same height, for comparison.
	writePNGFile(t, filepath.Join(*sheetOut, "source.png"), src)
}

// artToImage paints the drawing back into pixels at the size a terminal would
// show it, so that what comes out is what the eye would see.
func artToImage(a Art, m Mode, cellW, cellH int) image.Image {
	sx, sy := m.subdivision()
	out := image.NewRGBA(image.Rect(0, 0, a.Cols*cellW, a.Rows*cellH))
	// The subpixel boundaries are computed rather than stepped, because a cell
	// nine pixels wide does not divide into two: stepping leaves the last
	// column of every cell unpainted, which draws a white grid over the page
	// that the terminal would never show.
	for row := 0; row < a.Rows; row++ {
		for col := 0; col < a.Cols; col++ {
			c := a.At(col, row)
			mask := maskOf(m, c.R)
			for k := 0; k < sx*sy; k++ {
				yy, xx := k/sx, k%sx
				fill := c.Bg
				if mask&(1<<k) != 0 {
					fill = c.Fg
				}
				for y := yy * cellH / sy; y < (yy+1)*cellH/sy; y++ {
					for x := xx * cellW / sx; x < (xx+1)*cellW/sx; x++ {
						out.Set(col*cellW+x, row*cellH+y, fill)
					}
				}
			}
		}
	}
	return out
}

func writePNGFile(t *testing.T, name string, img image.Image) {
	t.Helper()
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
