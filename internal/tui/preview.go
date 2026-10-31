package tui

import (
	"bytes"
	"fmt"
	"image"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/CtrlPy/manga2pdf/internal/tui/termimg"
	"github.com/gdamore/tcell/v2"
)

// One page, as large as the terminal can show it.
//
// The point of the screen is judging readability: a profile's SSIM target
// says a page is close to its source, and this says whether the lettering can
// still be read. So the page is shown as it is — no contrast stretching, no
// sharpening. A preview that flatters the page answers the wrong question.

// previewImageID is the identifier the terminal knows this image by. One is
// enough: there is one preview, and placing a new page replaces the old.
const previewImageID = 0x6d32 // "m2"

// zoomLevels are the magnifications + and - step through. Small lettering is
// the reason to zoom at all, so the steps are coarse enough to get there in
// two presses.
var zoomLevels = []float64{1, 1.5, 2, 3, 4}

// placement is an image currently on the terminal, outside tcell's knowledge
// of the screen. It has to be remembered so it can be taken away again.
type placement struct {
	key              string
	escape, clear    []byte
	x, y, cols, rows int
}

func (a *App) openPreview() {
	if a.plan == nil || a.volI >= len(a.plan.Volumes) {
		return
	}
	if len(a.plan.Volumes[a.volI].Pages) == 0 {
		a.err = "this volume has no pages to look at"
		return
	}
	a.zoom, a.panX, a.panY = 0, 0.5, 0.5
	a.state = statePreview
}

func (a *App) keyPreview(ev *tcell.EventKey) bool {
	vol := a.plan.Volumes[a.volI]
	zoomed := zoomLevels[a.zoom] > 1

	switch ev.Key() {
	case tcell.KeyEscape:
		a.leavePreview()
		return false
	case tcell.KeyLeft:
		if zoomed {
			a.panX = clampF(a.panX-panStep, 0, 1)
		} else {
			a.pageI = clamp(a.pageI-1, 0, len(vol.Pages)-1)
		}
	case tcell.KeyRight:
		if zoomed {
			a.panX = clampF(a.panX+panStep, 0, 1)
		} else {
			a.pageI = clamp(a.pageI+1, 0, len(vol.Pages)-1)
		}
	case tcell.KeyUp:
		if zoomed {
			a.panY = clampF(a.panY-panStep, 0, 1)
		} else {
			a.pageI = clamp(a.pageI-1, 0, len(vol.Pages)-1)
		}
	case tcell.KeyDown:
		if zoomed {
			a.panY = clampF(a.panY+panStep, 0, 1)
		} else {
			a.pageI = clamp(a.pageI+1, 0, len(vol.Pages)-1)
		}
	case tcell.KeyPgUp:
		a.pageI = clamp(a.pageI-1, 0, len(vol.Pages)-1)
	case tcell.KeyPgDn:
		a.pageI = clamp(a.pageI+1, 0, len(vol.Pages)-1)
	}

	switch ev.Rune() {
	case 'q':
		a.leavePreview()
		return true
	case 'p':
		a.leavePreview()
	case '+', '=':
		a.zoom = clamp(a.zoom+1, 0, len(zoomLevels)-1)
	case '-', '_':
		a.zoom = clamp(a.zoom-1, 0, len(zoomLevels)-1)
		if zoomLevels[a.zoom] == 1 {
			a.panX, a.panY = 0.5, 0.5
		}
	case 't':
		a.cycleTier()
	case '?':
		a.openDiagnostics()
	case 'n':
		a.pageI = clamp(a.pageI+1, 0, len(vol.Pages)-1)
	}
	return false
}

// panStep is how far one press moves the view, as a share of the travel. Five
// presses cross the page, which is enough to find a speech bubble without
// being enough to lose your place.
const panStep = 0.2

// leavePreview takes the image off the terminal before going back. An image
// placed by a protocol that cannot delete it has to be painted over, which is
// what the full repaint in unplace is for.
func (a *App) leavePreview() {
	a.unplace()
	a.state = statePlan
}

// cycleTier moves to the next renderer the terminal can manage. Cells is
// always in the list, so the way back to the one that always works is always
// one press away.
func (a *App) cycleTier() {
	a.lastFallback = ""
	avail := a.caps.Available()
	for i, p := range avail {
		if p == a.proto {
			a.proto = avail[(i+1)%len(avail)]
			a.autoTier = a.proto == a.caps.Best
			return
		}
	}
	a.proto = avail[0]
	a.autoTier = a.proto == a.caps.Best
}

func (a *App) drawPreview(w, h int) {
	vol := a.plan.Volumes[a.volI]
	a.pageI = clamp(a.pageI, 0, len(vol.Pages)-1)
	pg := vol.Pages[a.pageI]

	x := a.tag(1, 4, w, colVermilion, "PAGE")
	where := fmt.Sprintf("%d of %d", a.pageI+1, len(vol.Pages))
	whereX := w - cols(where) - 2
	a.text(x, 4, whereX-2, stBase, fitLeft(vol.Name+" · "+pg.Rel, whereX-2-x))
	a.text(whereX, 4, w, stDim, where)
	a.hline(5, w)

	top, bottom := 6, h-3
	paneW, paneH := w-4, bottom-top
	a.drawPage(pg, 2, top, paneW, paneH)

	a.drawRenderer(h-3, w)

	hints := []string{"←→ page", "+ - zoom", "t renderer", "? terminal", "esc back"}
	if zoomLevels[a.zoom] > 1 {
		hints = []string{"↑↓←→ move", "+ - zoom", "n next page", "t renderer", "esc back"}
	}
	a.keybar(h-1, w, hints)
}

// drawPage puts the page in the pane, however this terminal can manage it.
func (a *App) drawPage(pg core.Page, px, py, pw, ph int) {
	if pw < 1 || ph < 1 {
		return
	}
	img, err, ready := a.pages.get(pg)
	switch {
	case !ready:
		a.animating = true
		a.text(px, py+ph/2, px+pw, stDim,
			fitRight(spinnerAt(a.frame)+" reading the page", pw))
		return
	case err != nil:
		a.text(px, py+ph/2, px+pw, stWarn,
			fitRight("⚠ this page cannot be read — it will be skipped", pw))
		return
	case img == nil:
		return
	}

	view := cropTo(img, zoomLevels[a.zoom], a.panX, a.panY)
	p := termimg.Render(view, termimg.Request{
		Caps:    a.caps,
		Proto:   a.proto,
		Mode:    termimg.ModeQuadrant,
		MaxCols: pw,
		MaxRows: ph,
		ID:      previewImageID,
	})
	// Whether the renderer that was asked for could be used — and the answer
	// is recorded even when it is yes, so that a note about a failure that is
	// over does not stay on the screen. Saying so matters: a preview that
	// quietly changes how it is drawn is a bug report nobody can write.
	a.lastFallback = p.FellBack
	if p.FellBack != "" {
		a.proto = termimg.Cells
	}

	x := px + (pw-p.Cols)/2
	y := py + (ph-p.Rows)/2
	if p.Proto == termimg.Cells {
		a.drawArt(p.Art, x, y)
		return
	}
	a.wantPlace = &placement{
		key: fmt.Sprintf("%s|%d|%v|%dx%d|%d|%.2f,%.2f",
			pageKey(pg), a.zoom, p.Proto, p.Cols, p.Rows, previewImageID, a.panX, a.panY),
		escape: p.Escape,
		clear:  p.Clear,
		x:      x, y: y, cols: p.Cols, rows: p.Rows,
	}
}

func (a *App) drawArt(art termimg.Art, x0, y0 int) {
	for row := 0; row < art.Rows; row++ {
		for col := 0; col < art.Cols; col++ {
			c := art.At(col, row)
			st := tcell.StyleDefault.
				Foreground(tcell.NewRGBColor(int32(c.Fg.R), int32(c.Fg.G), int32(c.Fg.B))).
				Background(tcell.NewRGBColor(int32(c.Bg.R), int32(c.Bg.G), int32(c.Bg.B)))
			a.screen.SetContent(x0+col, y0+row, c.R, nil, st)
		}
	}
}

// drawRenderer is the DETECTED row: how the page is being drawn, and why.
// Without it a reader seeing a coarse preview has no way of telling whether
// their terminal cannot do better or the program did not ask.
func (a *App) drawRenderer(y, w int) {
	x := a.tag(1, y, w, colViolet, "DETECTED")

	mark, mst := "✓", stOK
	if a.proto == termimg.Cells {
		mark, mst = "·", stDim
	}
	x = a.text(x, y, w, mst, mark+" ")
	x = a.text(x, y, w, stBase, rendererName(a.proto))
	if !a.autoTier {
		x = a.text(x+1, y, w, stWarn, "(chosen by hand)")
	}

	cw, ch := a.caps.Cell()
	note := fmt.Sprintf("cell %d×%d px", cw, ch)
	if a.caps.CellSource == "" {
		note += " assumed"
	}
	if a.caps.InTmux {
		note += " · tmux"
	}
	if a.lastFallback != "" {
		note += " · " + a.lastFallback
	}
	if nx := w - cols(note) - 2; nx > x+2 {
		a.text(nx, y, w, stDim, note)
	}
}

func rendererName(p termimg.Protocol) string {
	switch p {
	case termimg.Kitty:
		return "kitty graphics"
	case termimg.ITerm2:
		return "iTerm2 inline images"
	case termimg.Sixel:
		return "sixel"
	default:
		return "quadrant blocks"
	}
}

// ── putting an image on the terminal ─────────────────────────────────────────

// syncPlacement runs after tcell has painted, because an image written before
// the paint would be painted over. The region it occupies is locked so that
// tcell leaves it alone from then on, including across a resize.
func (a *App) syncPlacement() {
	if a.placed != nil && (a.wantPlace == nil || a.wantPlace.key != a.placed.key) {
		a.unplace()
	}
	if a.wantPlace == nil || a.placed != nil {
		return
	}
	tty, ok := a.screen.Tty()
	if !ok {
		// No terminal to write to — a simulation screen, or a redirected one.
		a.wantPlace = nil
		return
	}
	p := a.wantPlace
	a.screen.LockRegion(p.x, p.y, p.cols, p.rows, true)

	var b bytes.Buffer
	b.WriteString("\x1b7") // keep the cursor where the interface left it
	fmt.Fprintf(&b, "\x1b[%d;%dH", p.y+1, p.x+1)
	b.Write(p.escape)
	b.WriteString("\x1b8")
	if _, err := tty.Write(b.Bytes()); err != nil {
		a.screen.LockRegion(p.x, p.y, p.cols, p.rows, false)
		a.wantPlace = nil
		return
	}
	a.placed = p
}

// unplace takes the image off the terminal. kitty is told to delete it; the
// others have no such command, so the cells it was drawn over are repainted
// instead.
func (a *App) unplace() {
	p := a.placed
	if p == nil {
		return
	}
	a.placed, a.wantPlace = nil, nil
	a.screen.LockRegion(p.x, p.y, p.cols, p.rows, false)
	if tty, ok := a.screen.Tty(); ok && len(p.clear) > 0 {
		var b bytes.Buffer
		b.WriteString("\x1b7")
		b.Write(p.clear)
		b.WriteString("\x1b8")
		_, _ = tty.Write(b.Bytes())
	}
	a.screen.Sync()
}

// refreshCellSize asks the kernel again how big a cell is. It changes with the
// font size and with the monitor, and an image sized against a stale figure
// creeps out of its pane — the classic bug in every terminal image viewer.
//
// The terminal itself is not re-queried: tcell is reading the tty by now, and
// two readers on one tty means the reply goes to whichever wins.
func (a *App) refreshCellSize() {
	tty, ok := a.screen.Tty()
	if !ok {
		return
	}
	ws, err := tty.WindowSize()
	if err != nil {
		return
	}
	if w, h := ws.CellDimensions(); w > 0 && h > 0 {
		a.caps.CellW, a.caps.CellH, a.caps.CellSource = w, h, "TIOCGWINSZ"
	}
}

// cropTo narrows the view to the part being looked at. Zooming by cropping and
// then rendering the crop to the same pane is what makes the lettering bigger;
// scaling the whole page up would only make the same cells blurrier.
func cropTo(img image.Image, zoom, panX, panY float64) image.Image {
	if zoom <= 1 || img == nil {
		return img
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return img
	}
	b := img.Bounds()
	w := int(float64(b.Dx()) / zoom)
	h := int(float64(b.Dy()) / zoom)
	if w < 1 || h < 1 {
		return img
	}
	x0 := b.Min.X + int(float64(b.Dx()-w)*panX)
	y0 := b.Min.Y + int(float64(b.Dy()-h)*panY)
	return sub.SubImage(image.Rect(x0, y0, x0+w, y0+h))
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
