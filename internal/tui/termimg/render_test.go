package termimg

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func page(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(0xff)
			if (x/7+y/9)%3 == 0 {
				v = 0x20
			}
			i := (y*w + x) * 4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v, v, 0xff
		}
	}
	return img
}

func colourPage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] =
				uint8(x*255/w), uint8(y*255/h), 0x40, 0xff
		}
	}
	return img
}

var konsole = Caps{Kitty: true, Sixel: true, CellW: 9, CellH: 20, CellSource: "CSI 16 t"}

// Whatever the protocol, the page comes back fitted to the pane. A drawing
// bigger than the pane is one that runs over the rest of the screen.
func TestRender_FitsThePaneWhateverTheProtocol(t *testing.T) {
	for _, proto := range []Protocol{Kitty, ITerm2, Sixel, Cells} {
		p := Render(page(800, 1130), Request{
			Caps: konsole, Proto: proto, Mode: ModeQuadrant, MaxCols: 60, MaxRows: 40,
		})
		if p.Cols < 1 || p.Rows < 1 || p.Cols > 60 || p.Rows > 40 {
			t.Errorf("%v: drew %dx%d inside 60x40", proto, p.Cols, p.Rows)
		}
		if p.FellBack != "" {
			t.Errorf("%v fell back: %s", proto, p.FellBack)
		}
	}
}

// A page is taller than it is wide, so it should use the full height of a
// pane that is wider than it needs, rather than being stretched across it.
func TestRender_APageKeepsItsShape(t *testing.T) {
	p := Render(page(800, 1130), Request{
		Caps: konsole, Proto: Cells, Mode: ModeQuadrant, MaxCols: 120, MaxRows: 40,
	})
	if p.Rows != 40 {
		t.Errorf("a tall page in a wide pane used %d of 40 rows", p.Rows)
	}
	// 1130/800 of the height, over a cell twice as tall as it is wide.
	want := int(float64(p.Rows) * 20 / 9 * 800 / 1130)
	if diff := p.Cols - want; diff > 2 || diff < -2 {
		t.Errorf("drew %d columns, want about %d", p.Cols, want)
	}
}

func TestRender_CellsCarryTheGridAndNoEscape(t *testing.T) {
	p := Render(page(400, 560), Request{
		Caps: konsole, Proto: Cells, Mode: ModeQuadrant, MaxCols: 40, MaxRows: 30,
	})
	if p.Proto != Cells {
		t.Fatalf("asked for cells, got %v", p.Proto)
	}
	if len(p.Escape) != 0 || len(p.Clear) != 0 {
		t.Error("the cell renderer produced escape bytes")
	}
	if p.Art.Cols != p.Cols || p.Art.Rows != p.Rows || len(p.Art.Cells) != p.Cols*p.Rows {
		t.Errorf("art is %dx%d (%d cells) for a %dx%d painting",
			p.Art.Cols, p.Art.Rows, len(p.Art.Cells), p.Cols, p.Rows)
	}
}

// Each protocol's bytes have to be its own envelope. The wrong one does not
// fail — it prints as garbage across the interface.
func TestRender_EachProtocolHasItsOwnEnvelope(t *testing.T) {
	cases := []struct {
		proto      Protocol
		head, tail []byte
	}{
		{Kitty, []byte("\x1b_G"), []byte("\x1b\\")},
		{ITerm2, []byte("\x1b]1337;File="), []byte("\a")},
		{Sixel, []byte("\x1bP"), []byte("\x1b\\")},
	}
	for _, c := range cases {
		t.Run(c.proto.String(), func(t *testing.T) {
			p := Render(page(400, 560), Request{
				Caps: konsole, Proto: c.proto, MaxCols: 30, MaxRows: 20,
			})
			if p.Proto != c.proto {
				t.Fatalf("fell back to %v: %s", p.Proto, p.FellBack)
			}
			if !bytes.HasPrefix(p.Escape, c.head) {
				t.Errorf("starts with %q, want %q", first(p.Escape, 16), c.head)
			}
			if !bytes.HasSuffix(p.Escape, c.tail) {
				t.Errorf("ends with %q, want %q", last(p.Escape, 8), c.tail)
			}
			if len(p.Escape) < 64 {
				t.Errorf("only %d bytes for a page", len(p.Escape))
			}
		})
	}
}

func first(b []byte, n int) []byte {
	if len(b) < n {
		return b
	}
	return b[:n]
}

func last(b []byte, n int) []byte {
	if len(b) < n {
		return b
	}
	return b[len(b)-n:]
}

// kitty is the only one that can be told to take an image away. Without the
// delete the image stays on screen under whatever is drawn next.
func TestRender_OnlyKittyCarriesAWayToRemoveIt(t *testing.T) {
	k := Render(page(200, 280), Request{Caps: konsole, Proto: Kitty, ID: 7, MaxCols: 20, MaxRows: 10})
	if !bytes.Contains(k.Clear, []byte("a=d")) || !bytes.Contains(k.Clear, []byte("i=7")) {
		t.Errorf("kitty's clear is %q", k.Clear)
	}
	s := Render(page(200, 280), Request{Caps: konsole, Proto: Sixel, MaxCols: 20, MaxRows: 10})
	if len(s.Clear) != 0 {
		t.Errorf("sixel claims it can be deleted: %q", s.Clear)
	}
}

// Nothing is asked of the caller when there is nothing to draw.
func TestRender_NoImageIsNotACrash(t *testing.T) {
	p := Render(nil, Request{Caps: konsole, Proto: Kitty, MaxCols: 20, MaxRows: 10})
	if p.Proto != Cells || len(p.Escape) != 0 {
		t.Errorf("rendering nothing gave %+v", p)
	}
}

func TestRender_APaneWithNoRoomStillReturnsSomething(t *testing.T) {
	for _, proto := range []Protocol{Kitty, Sixel, Cells} {
		p := Render(page(400, 560), Request{Caps: konsole, Proto: proto, MaxCols: 0, MaxRows: 0})
		if p.Cols < 1 || p.Rows < 1 {
			t.Errorf("%v: %dx%d", proto, p.Cols, p.Rows)
		}
	}
}

// A grey page gets the whole colour table as greys. Spending most of it on
// colours a manga page does not have is what bands screentone.
func TestQuantise_AGreyPageGetsAGreyTable(t *testing.T) {
	q := quantise(page(200, 280))
	if len(q.Palette) != greyLevels {
		t.Errorf("a grey page got a table of %d, want %d greys", len(q.Palette), greyLevels)
	}
	for i, c := range q.Palette {
		r, g, b, _ := c.RGBA()
		if r != g || g != b {
			t.Fatalf("entry %d of the grey table is %v", i, c)
		}
	}
}

func TestQuantise_AColourPageGetsAColourTable(t *testing.T) {
	q := quantise(colourPage(200, 280))
	if len(q.Palette) <= greyLevels {
		t.Errorf("a colour page got a table of %d", len(q.Palette))
	}
	var coloured bool
	for _, c := range q.Palette {
		r, g, b, _ := c.RGBA()
		if r != g || g != b {
			coloured = true
			break
		}
	}
	if !coloured {
		t.Error("a colour page was reduced to greys")
	}
}

// A scan is never quite neutral: paper yellows and scanners drift. A page
// that is grey to look at must not be treated as a colour plate.
func TestQuantise_ASlightlyWarmScanIsStillGrey(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 140))
	for i := 0; i < 100*140; i++ {
		v := uint8(0xd8)
		if i%7 == 0 {
			v = 0x30
		}
		img.Pix[i*4] = v
		img.Pix[i*4+1] = v - 6
		img.Pix[i*4+2] = v - 14
		img.Pix[i*4+3] = 0xff
	}
	if coloured(img) {
		t.Error("a warm grey scan was taken for a colour page")
	}
}

// And a page with real colour in only part of it is a colour page.
func TestQuantise_AColourPanelOnAGreyPageIsColour(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 280))
	for i := 0; i < 200*280; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = 0xd0, 0xd0, 0xd0, 0xff
	}
	for y := 100; y < 180; y++ {
		for x := 40; x < 160; x++ {
			i := (y*200 + x) * 4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 0xe8, 0x59, 0x3c
		}
	}
	if !coloured(img) {
		t.Error("a page with a colour panel was taken for grey")
	}
}

// The reduced page has to still be the page: nearest-colour on sixty-four
// greys should be within a step and a half of the original everywhere.
func TestQuantise_TheGreyTableStaysCloseToTheOriginal(t *testing.T) {
	src := page(200, 280)
	q := quantise(src)
	step := 255.0 / float64(greyLevels-1)
	b := src.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 3 {
		for x := b.Min.X; x < b.Max.X; x += 3 {
			r, _, _, _ := src.At(x, y).RGBA()
			qr, _, _, _ := q.At(x, y).RGBA()
			if d := float64(int(r>>8) - int(qr>>8)); d > step || d < -step {
				t.Fatalf("pixel %d,%d went from %d to %d, more than one step of %.1f",
					x, y, r>>8, qr>>8, step)
			}
		}
	}
}

func TestGreyPaletteRunsBlackToWhite(t *testing.T) {
	p := greyPalette(greyLevels)
	if got := p[0].(color.RGBA); got.R != 0 {
		t.Errorf("the table starts at %v", got)
	}
	if got := p[len(p)-1].(color.RGBA); got.R != 255 {
		t.Errorf("the table ends at %v", got)
	}
}
