package tui

import (
	"fmt"
	"os/exec"
	"strings"
	"sync"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
)

const (
	leftPaneWidth = 30
	thumbW        = 10
	thumbH        = 7
)

// drawMu serialises a repaint against anything else inspecting the screen.
// Only the tests take it from the other side; the cost in normal use is one
// uncontended lock per frame.
var drawMu sync.Mutex

// drawHook is nil in normal use. Tests set it to learn when a repaint has
// finished, so they can read the screen between frames rather than spinning.
var drawHook func()

func (a *App) draw() {
	drawMu.Lock()
	defer drawMu.Unlock()
	if drawHook != nil {
		defer drawHook()
	}

	a.screen.Clear()
	w, h := a.screen.Size()
	if w < 60 || h < 18 {
		a.text(0, 0, w, stWarn, "The window is too small — 60x18 or more, please.")
		a.screen.Show()
		return
	}

	a.drawHeader(w)
	switch a.state {
	case stateBrowse:
		a.drawBrowse(w, h)
	case statePlan:
		a.drawPlan(w, h)
	case stateConverting:
		a.drawConverting(w, h)
	case stateDone:
		a.drawDone(w, h)
	}
	a.screen.Show()
}

// ── chrome ───────────────────────────────────────────────────────────────────

func (a *App) drawHeader(w int) {
	for i, row := range sealRows {
		a.text(1, i, w, stAccent, row)
	}
	a.text(9, 1, w, stBase.Bold(true), "manga2pdf")
	a.text(20, 1, w, stDim, "·  convert manga for tablets and e-readers")
	a.text(w-len(version)-2, 1, w, stDim, version)
	a.hline(3, w)
}

var version = "v0.2.0"

// SetVersion lets the binary show the version it was built with.
func SetVersion(v string) {
	if v != "" {
		version = v
	}
}

func (a *App) hline(y, w int) {
	for x := 0; x < w; x++ {
		a.screen.SetContent(x, y, '─', nil, stLine)
	}
}

func (a *App) vline(x, y0, y1 int) {
	for y := y0; y < y1; y++ {
		a.screen.SetContent(x, y, '│', nil, stLine)
	}
}

// text draws s at (x,y), clipped to maxX, and returns the next free column.
func (a *App) text(x, y, maxX int, st tcell.Style, s string) int {
	for _, r := range s {
		if x >= maxX {
			break
		}
		a.screen.SetContent(x, y, r, nil, st)
		x++
	}
	return x
}

// tag draws an inverted label, the motif every footer row starts with.
func (a *App) tag(x, y, maxX int, c tcell.Color, label string) int {
	x = a.text(x, y, maxX, tagStyle(c), " "+label+" ")
	return a.text(x, y, maxX, stBase, " ")
}

// ── browse ───────────────────────────────────────────────────────────────────

func (a *App) drawBrowse(w, h int) {
	a.tag(1, 4, w, colVermilion, "OPEN")
	a.text(9, 4, w, stBase, a.cwd)
	a.hline(5, w)

	top := 6
	rows := h - top - 2
	start := 0
	if a.browseI >= rows {
		start = a.browseI - rows + 1
	}
	for i := 0; i < rows && start+i < len(a.entries); i++ {
		e := a.entries[start+i]
		y := top + i
		st := stBase
		glyph, gst := "▸", stDim
		if e.isCBZ {
			glyph, gst = "▪", stBase.Foreground(colViolet)
		}
		if start+i == a.browseI {
			st = stSelected
			gst = stSelected
			for x := 0; x < w; x++ {
				a.screen.SetContent(x, y, ' ', nil, st)
			}
		}
		a.text(2, y, w, gst, glyph)
		a.text(4, y, w-2, st, e.name)
	}
	if a.err != "" {
		a.text(2, h-2, w, stWarn, "⚠ "+a.err)
	}
	a.keybar(h-1, w, []string{"↑↓ move", "→ enter", "← up", "~ home", "⏎ open", "q quit"})
}

// ── plan ─────────────────────────────────────────────────────────────────────

func (a *App) drawPlan(w, h int) {
	if a.plan == nil {
		a.text(2, 5, w, stWarn, "Nothing loaded. Press ← to choose a folder.")
		a.keybar(h-1, w, []string{"← open", "q quit"})
		return
	}

	a.tag(1, 4, w, colVermilion, "SOURCE")
	a.text(10, 4, w, stBase, a.plan.Source)
	meta := fmt.Sprintf("%s · %d pages · %s",
		plural(len(a.plan.Volumes), "volume"), a.plan.Pages(), humanBytes(a.plan.Bytes()))
	a.text(w-len(meta)-2, 4, w, stDim, meta)
	a.hline(5, w)

	top, bottom := 6, h-5
	a.vline(leftPaneWidth, top, bottom)
	a.drawVolumes(top, bottom)
	a.drawPages(leftPaneWidth+2, top, w, bottom)

	a.hline(bottom, w)
	a.drawQuality(bottom+1, w)
	a.drawOutput(bottom+2, w)
	a.keybar(h-1, w, []string{
		"↑↓ move", "space select", "a all", "→ pages", "1 2 3 quality", "⏎ convert", "q quit",
	})
}

func (a *App) drawVolumes(top, bottom int) {
	a.text(2, top, leftPaneWidth, stHeading, "VOLUMES")
	y := top + 2
	for i, v := range a.plan.Volumes {
		if y >= bottom {
			break
		}
		st := stBase
		if i == a.volI {
			st = stSelected
			for x := 0; x < leftPaneWidth; x++ {
				a.screen.SetContent(x, y, ' ', nil, st)
			}
		}
		mark, mst := "◯", stFaint
		if v.Selected {
			mark, mst = "◉", stOK
		}
		if i == a.volI {
			mst = stSelected
		}
		a.text(2, y, leftPaneWidth, mst, mark)
		name := v.Name
		if len(name) > leftPaneWidth-12 {
			name = name[:leftPaneWidth-13] + "…"
		}
		a.text(4, y, leftPaneWidth, st, name)
		count := fmt.Sprintf("%d", len(v.Pages))
		cst := stDim
		if i == a.volI {
			cst = stSelected
		}
		a.text(leftPaneWidth-len(count)-1, y, leftPaneWidth, cst, count)
		y++
	}

	sel := len(a.plan.Selected())
	a.text(2, bottom-2, leftPaneWidth, stDim,
		fmt.Sprintf("selected %d of %d", sel, len(a.plan.Volumes)))
}

func (a *App) drawPages(x0, top, w, bottom int) {
	if a.volI >= len(a.plan.Volumes) {
		return
	}
	vol := a.plan.Volumes[a.volI]
	a.text(x0, top, w, stHeading, "PAGES")
	a.text(x0+7, top, w, stDim, fmt.Sprintf("%s · %d pages", vol.Name, len(vol.Pages)))

	cols := (w - x0) / (thumbW + 2)
	if cols < 1 {
		return
	}
	rows := (bottom - top - 2) / (thumbH + 1)
	if rows < 1 {
		return
	}

	for i := 0; i < cols*rows && i < len(vol.Pages); i++ {
		cx := x0 + (i%cols)*(thumbW+2)
		cy := top + 2 + (i/cols)*(thumbH+1)
		a.drawThumb(cx, cy, vol.Pages[i])
		label := fmt.Sprintf("%d", i+1)
		a.text(cx, cy+thumbH, w, stDim, label)
	}
	if len(vol.Pages) > cols*rows {
		a.text(x0, bottom-1, w, stDim,
			fmt.Sprintf("… and %d more", len(vol.Pages)-cols*rows))
	}
}

func (a *App) drawThumb(x, y int, p core.Page) {
	cells, ready := a.thumbs.get(p, thumbW, thumbH)
	if !ready {
		for j := 0; j < thumbH; j++ {
			for i := 0; i < thumbW; i++ {
				a.screen.SetContent(x+i, y+j, '░', nil, stFaint)
			}
		}
		return
	}
	for j := 0; j < thumbH && j < len(cells); j++ {
		for i := 0; i < thumbW && i < len(cells[j]); i++ {
			c := cells[j][i]
			st := tcell.StyleDefault.
				Foreground(tcell.NewRGBColor(int32(c.top[0]), int32(c.top[1]), int32(c.top[2]))).
				Background(tcell.NewRGBColor(int32(c.bottom[0]), int32(c.bottom[1]), int32(c.bottom[2])))
			a.screen.SetContent(x+i, y+j, '▀', nil, st)
		}
	}
}

func (a *App) drawQuality(y, w int) {
	x := a.tag(1, y, w, colViolet, "QUALITY")
	names := []core.Profile{core.ProfileOriginal, core.ProfileBalanced, core.ProfileCompact}
	labels := []string{"Original", "Balanced", "Compact"}
	for i, p := range names {
		st, mark := stBase.Foreground(colPaper), "○"
		if p == a.profile {
			st, mark = stSelected, "◉"
		}
		x = a.text(x, y, w, st, " "+mark+" "+labels[i]+" ")
		x = a.text(x, y, w, stBase, " ")
	}
	hint := "palette pages thinned · photos re-encoded · never larger than the original"
	if len(hint)+x+2 < w {
		a.text(w-len(hint)-2, y, w, stDim, hint)
	}
}

func (a *App) drawOutput(y, w int) {
	x := a.tag(1, y, w, colJade, "OUTPUT")
	a.text(x, y, w, stBase, a.plan.Output)
	if a.profile != core.ProfileOriginal {
		note := "estimate shown after conversion"
		a.text(w-len(note)-2, y, w, stDim, note)
	} else {
		note := "lossless — pages embedded unchanged"
		a.text(w-len(note)-2, y, w, stDim, note)
	}
}

// ── converting ───────────────────────────────────────────────────────────────

func (a *App) drawConverting(w, h int) {
	p := a.progress
	a.tag(1, 4, w, colAmber, "CONVERTING")
	a.text(14, 4, w, stBase, p.VolumeName)
	a.hline(5, w)

	// The mascot keeps the wait feeling alive without pulling attention from
	// the numbers.
	sprite := moodWorking.sprite(a.frame)
	mst := stBase.Foreground(moodWorking.color())
	sy := 7
	for i, row := range sprite {
		a.text(4, sy+i, w, mst, row)
	}

	x0 := 20
	a.text(x0, sy+1, w, stBase,
		fmt.Sprintf("volume %d of %d", max(p.Volume, 1), max(p.Volumes, 1)))
	a.text(x0, sy+2, w, stDim, fmt.Sprintf("page %d of %d", p.Page, p.Pages))

	barW := w - x0 - 6
	if barW > 50 {
		barW = 50
	}
	a.bar(x0, sy+4, barW, frac(p.Page, p.Pages), colAmber)
	a.bar(x0, sy+5, barW, overallFrac(p), colJade)
	a.text(x0+barW+2, sy+4, w, stWarn, fmt.Sprintf("%3.0f%%", 100*frac(p.Page, p.Pages)))
	a.text(x0+barW+2, sy+5, w, stOK, "total")

	a.keybar(h-1, w, []string{"esc cancel — finished volumes are kept"})
}

func (a *App) bar(x, y, w int, f float64, c tcell.Color) {
	if f < 0 {
		f = 0
	}
	if f > 1 {
		f = 1
	}
	filled := int(float64(w) * f)
	for i := 0; i < w; i++ {
		r, st := '▱', stFaint
		if i < filled {
			r, st = '▰', stBase.Foreground(c)
		}
		a.screen.SetContent(x+i, y, r, nil, st)
	}
}

// overallFrac blends finished volumes with progress inside the current one,
// so the total bar moves even when a volume is the only one.
func overallFrac(p core.Progress) float64 {
	if p.Volumes <= 0 {
		return 0
	}
	done := float64(p.Volume-1) / float64(p.Volumes)
	return done + frac(p.Page, p.Pages)/float64(p.Volumes)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func frac(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ── done ─────────────────────────────────────────────────────────────────────

func (a *App) drawDone(w, h int) {
	res := a.result
	m := moodDone
	head := "finished"
	if a.convErr != nil || (res != nil && len(res.Skipped) > 0) {
		m, head = moodWarning, "finished with warnings"
	}
	a.tag(1, 4, w, colJade, "DONE")
	a.text(8, 4, w, stBase, head)
	a.hline(5, w)

	sprite := m.sprite(a.frame)
	mst := stBase.Foreground(m.color())
	for i, row := range sprite {
		a.text(4, 7+i, w, mst, row)
	}

	y := 7
	x0 := 20
	if res != nil && len(res.Volumes) > 0 {
		a.text(x0, y, w, stBase.Bold(true), plural(len(res.Volumes), "PDF")+" written")
		y++
		a.text(x0, y, w, stDim, fmt.Sprintf("%s → %s", humanBytes(res.SourceBytes), humanBytes(res.OutputBytes)))
		if res.SourceBytes > 0 && res.Saved() > 0 {
			a.text(x0+30, y, w, stOK,
				fmt.Sprintf("saves %d%%", 100*res.Saved()/res.SourceBytes))
		}
		y += 2
		for _, v := range res.Volumes {
			if y >= h-4 {
				break
			}
			a.text(x0, y, w, stOK, "◉")
			stat := fmt.Sprintf("%d pages  %s", v.Pages, humanBytes(v.OutputBytes))
			nameRoom := w - x0 - len(stat) - 6
			a.text(x0+2, y, w, stBase, trim(v.Name+".pdf", nameRoom))
			a.text(w-len(stat)-2, y, w, stDim, stat)
			y++
		}
	} else if a.convErr != nil {
		a.text(x0, y, w, stWarn, a.convErr.Error())
		y += 2
	}

	if res != nil && len(res.Skipped) > 0 {
		y++
		a.text(x0, y, w, stWarn, fmt.Sprintf("⚠ %d page(s) skipped", len(res.Skipped)))
		y++
		for i, s := range res.Skipped {
			if i >= 3 || y >= h-3 {
				break
			}
			line := s.Volume
			if s.Page != "" {
				line += " · " + s.Page
			}
			a.text(x0+2, y, w, stDim, trim(line+" — "+s.Reason, w-x0-4))
			y++
		}
	}

	a.keybar(h-1, w, []string{"o open folder", "n new conversion", "q quit"})
}

func trim(s string, n int) string {
	if n < 4 || len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// ── keybar ───────────────────────────────────────────────────────────────────

func (a *App) keybar(y, w int, items []string) {
	a.hline(y-1, w)
	x := 2
	for _, it := range items {
		if x+len(it)+3 > w {
			break
		}
		parts := strings.SplitN(it, " ", 2)
		x = a.text(x, y, w, stBase, parts[0])
		if len(parts) > 1 {
			x = a.text(x+1, y, w, stDim, parts[1])
		}
		x += 3
	}
}

func execCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	return cmd.Start()
}
