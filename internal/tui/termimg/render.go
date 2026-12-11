package termimg

import (
	"image"
)

// Request is one page to be drawn, and where.
type Request struct {
	// Caps is what the terminal turned out to be able to do. Its cell size is
	// what the page is fitted against.
	Caps Caps
	// Proto is the protocol to use. It is usually Caps.Best, but the reader
	// can choose another by hand.
	Proto Protocol
	// Mode is how finely a cell is divided, when it comes to that.
	Mode Mode
	// MaxCols and MaxRows are the pane the page has to fit inside.
	MaxCols, MaxRows int
	// ID identifies the image to the terminal, so that it can be taken away
	// again. Only kitty has a use for it.
	ID uint32
	// AutoContrast and Gamma are passed through to the cell renderer.
	AutoContrast bool
	Gamma        float64
}

// Painting is a page ready to go on screen: either a grid of character cells,
// or the bytes to write to the terminal, plus whatever takes it away again.
type Painting struct {
	Proto      Protocol
	Mode       Mode
	Cols, Rows int
	// Art is set when Proto is Cells.
	Art Art
	// Escape is set for a pixel protocol: the bytes to write at the cursor.
	Escape []byte
	// Clear is what removes it, where the protocol has such a thing. kitty
	// does; for the others the cells it occupied are painted over.
	Clear []byte
	// FellBack is why the protocol that was asked for was not used, and is
	// empty when it was. A preview that quietly draws itself a different way
	// is a bug report nobody can write.
	FellBack string
}

// Render draws a page.
//
// It cannot fail. Every pixel protocol can be refused by the terminal, by the
// encoder, or by the image, and in each case there is a renderer that works
// everywhere to fall back to — so the only thing to decide is whether to say
// what happened, and Painting says it.
func Render(img image.Image, r Request) Painting {
	if img == nil {
		return Painting{Proto: Cells}
	}
	cellW, cellH := r.Caps.Cell()
	b := img.Bounds()
	cols, rows := Fit(b.Dx(), b.Dy(), r.MaxCols, r.MaxRows, cellW, cellH)
	p := Painting{Proto: r.Proto, Mode: r.Mode, Cols: cols, Rows: rows}

	if r.Proto != Cells {
		// Scaled to the pane before encoding. kitty would scale it itself,
		// but sixel would not, and in either case more pixels than the pane
		// can show is time down the tty for something nobody sees.
		scaled := scaleTo(img, cols*cellW, rows*cellH)
		var esc []byte
		var err error
		switch r.Proto {
		case Kitty:
			esc, err = KittyEscape(scaled, cols, rows, r.ID)
			p.Clear = KittyClear(r.ID)
		case ITerm2:
			esc, err = ITermEscape(scaled, cols, rows)
		case Sixel:
			esc, err = SixelEscape(scaled)
		}
		if err == nil && len(esc) > 0 {
			p.Escape = esc
			return p
		}
		p.FellBack = r.Proto.String() + " could not be used"
		if err != nil {
			p.FellBack = err.Error()
		}
		p.Clear = nil
	}

	p.Proto = Cells
	p.Art = RenderArt(img, Options{
		Mode:         r.Mode,
		Cols:         cols,
		Rows:         rows,
		AutoContrast: r.AutoContrast,
		Gamma:        r.Gamma,
	})
	return p
}
