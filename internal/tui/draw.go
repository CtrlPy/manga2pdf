package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	meta := fmt.Sprintf("%s · %d pages · %s",
		plural(len(a.plan.Volumes), "volume"), a.plan.Pages(), humanBytes(a.plan.Bytes()))
	metaX := w - len([]rune(meta)) - 2
	a.text(10, 4, w, stBase, elideLeft(a.plan.Source, metaX-12))
	a.text(metaX, 4, w, stDim, meta)
	a.hline(5, w)

	top, bottom := 6, h-5
	a.vline(leftPaneWidth, top, bottom)
	a.drawVolumes(top, bottom)
	a.drawPages(leftPaneWidth+2, top, w, bottom)

	a.hline(bottom, w)
	a.drawQuality(bottom+1, w)
	a.drawOutput(bottom+2, w)

	switch {
	case a.conflicts != nil:
		a.drawConflictAsk(h-1, w)
	case a.err != "":
		// The status row carries the complaint: it is where the keys are, so
		// it is where the eye already is.
		a.hline(h-2, w)
		a.text(2, h-1, w, stAccent, "⚠ "+a.err)
	case a.editing:
		a.keybar(h-1, w, []string{"⏎ accept", "tab complete", "^w up", "^u clear", "esc cancel"})
	default:
		a.keybar(h-1, w, []string{
			"↑↓ move", "space select", "a all", "→ pages",
			"1 2 3 quality", "o output", "⏎ convert", "q quit",
		})
	}
}

// drawConflictAsk replaces the key hints with the question, so the answer is
// where the user is already looking and nothing covers the plan.
func (a *App) drawConflictAsk(y, w int) {
	a.hline(y-1, w)
	x := a.tag(1, y, w, colAmber, "ALREADY THERE")
	x = a.text(x+1, y, w, stWarn,
		fmt.Sprintf("%s in the output folder", plural(len(a.conflicts), "file")))
	x = a.text(x+2, y, w, stBase, "r")
	x = a.text(x+1, y, w, stDim, "replace")
	x = a.text(x+2, y, w, stBase, "k")
	x = a.text(x+1, y, w, stDim, "keep both")
	x = a.text(x+2, y, w, stBase, "s")
	x = a.text(x+1, y, w, stDim, "skip them")
	x = a.text(x+2, y, w, stBase, "esc")
	a.text(x+1, y, w, stDim, "cancel")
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
		if a.outputExists(v) {
			// Already converted at this quality: say so here, so the question
			// at the end is never a surprise.
			est := stWarn
			if i == a.volI {
				est = stSelected
			}
			a.text(leftPaneWidth-len(count)-3, y, leftPaneWidth, est, "•")
		}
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

// outputExists reports whether this volume's PDF is already in the output
// folder at the quality currently chosen.
func (a *App) outputExists(v core.Volume) bool {
	if !v.Selected {
		return false
	}
	_, err := os.Stat(a.plan.OutputPath(v, a.profile))
	return err == nil
}

func (a *App) drawPages(x0, top, w, bottom int) {
	if a.volI >= len(a.plan.Volumes) {
		return
	}
	vol := a.plan.Volumes[a.volI]
	a.text(x0, top, w, stHeading, "PAGES")
	x := a.text(x0+7, top, w, stDim, fmt.Sprintf("%d pages", len(vol.Pages)))

	// The file this volume would produce, spelled out: the name carries the
	// quality, so it changes as the quality does.
	x = a.text(x+2, top, w, stDim, "→ ")
	st := stOK
	switch {
	case !vol.Selected:
		st = stFaint
	case a.outputExists(vol):
		st = stWarn
	}
	x = a.text(x, top, w, st, core.OutputName(vol.Name, a.profile, a.plan.Names))
	switch {
	case vol.Shallow && !vol.Selected:
		// Why this one is not ticked: it is whatever was lying loose in the
		// source folder, which is rarely the manga.
		a.text(x+2, top, w, stDim, "loose files in the source folder")
	case !vol.Selected:
		a.text(x+2, top, w, stDim, "not selected")
	case a.outputExists(vol):
		a.text(x+2, top, w, stDim, "already there")
	}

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

// drawOutput is the OUTPUT row, which doubles as the editor for the folder the
// PDFs go to. Editing happens on the row itself: the plan stays on screen, and
// the full path being written to is always the thing in front of you.
func (a *App) drawOutput(y, w int) {
	x := a.tag(1, y, w, colJade, "OUTPUT")

	if a.editing {
		st := core.CheckOutput(expandHome(strings.TrimSpace(a.editBuf)))
		note, nst := "✓ ready", stOK
		switch {
		case st.Err != nil:
			note, nst = "⚠ "+st.Err.Error(), stAccent
		case st.WillCreate:
			note, nst = "+ will be created", stWarn
		}
		// The note says whether this path can be used, so it keeps its room:
		// a long path is shown from the end, which is the part being typed.
		noteX := w - len([]rune(note)) - 2
		x = a.text(x, y, w, stBase.Underline(true), elideLeft(a.editBuf, noteX-x-2))
		a.screen.SetContent(x, y, '▏', nil, stAccent)
		a.screen.ShowCursor(x, y)
		a.text(noteX, y, w, nst, note)
		return
	}
	a.screen.HideCursor()

	st := core.CheckOutput(a.plan.Output)
	pst := stBase
	if !st.OK() {
		pst = stAccent
	}
	note, nst := "o  change folder", stDim
	switch {
	case st.Err != nil:
		note, nst = "⚠ "+st.Err.Error()+" — press o", stAccent
	case st.WillCreate:
		note, nst = "+ will be created · o change", stWarn
	}
	noteX := w - len([]rune(note)) - 2
	a.text(x, y, w, pst, elideLeft(a.plan.Output, noteX-x-2))
	a.text(noteX, y, w, nst, note)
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

	// The heading states the outcome rather than the fact that the run ended:
	// "DONE" over a run that wrote nothing is the one thing the screen must
	// never say.
	outcome := core.OutcomeNothing
	if res != nil {
		outcome = res.Outcome()
	}
	m, tagText, tagColour, head := moodDone, "DONE", colJade, "everything converted"
	switch outcome {
	case core.OutcomePartial:
		m, tagText, tagColour, head = moodWarning, "PARTLY DONE", colAmber, "some volumes were left out"
	case core.OutcomeNothing:
		m, tagText, tagColour, head = moodWarning, "NOTHING WRITTEN", colVermilion, "no PDF was produced"
	}
	a.tag(1, 4, w, tagColour, tagText)
	a.text(len(tagText)+5, 4, w, stBase, head)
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
			a.text(x0+2, y, w, stBase, trim(filepath.Base(v.Path), nameRoom))
			a.text(w-len(stat)-2, y, w, stDim, stat)
			y++
		}
	} else if a.convErr != nil && res == nil {
		a.text(x0, y, w, stWarn, a.convErr.Error())
		y += 2
	}

	y = a.drawLeftOut(x0, y, w, h, res)

	hints := []string{"o open folder", "n convert again", "q quit"}
	if res != nil && len(res.Conflicts()) > 0 {
		// The answer to a conflict lives on the plan screen, so point at it
		// rather than at a flag that cannot be typed here.
		hints = []string{"n back to the plan — ⏎ there offers replace or keep both", "o open folder", "q quit"}
	}
	a.keybar(h-1, w, hints)
}

// drawLeftOut reports what did not make it, keeping volumes and pages apart.
// Counting a missing volume among skipped pages once made a missing book read
// as a cosmetic warning.
func (a *App) drawLeftOut(x0, y, w, h int, res *core.Result) int {
	if res == nil {
		return y
	}
	type group struct {
		items []core.Skipped
		label string
		noun  string
	}
	groups := []group{
		{res.Conflicts(), "already in the output folder", "volume"},
		{res.Failures(), "could not be converted", "volume"},
		{res.SkippedPages(), "unreadable", "page"},
	}
	for _, g := range groups {
		if len(g.items) == 0 || y >= h-3 {
			continue
		}
		y++
		a.text(x0, y, w, stWarn, fmt.Sprintf("⚠ %s %s", plural(len(g.items), g.noun), g.label))
		y++
		for i, sk := range g.items {
			if i >= 3 || y >= h-3 {
				if i == 3 {
					a.text(x0+2, y, w, stFaint, fmt.Sprintf("… and %d more", len(g.items)-3))
					y++
				}
				break
			}
			line := sk.Volume
			if sk.Page != "" {
				line += " · " + sk.Page
			}
			if sk.Kind != core.SkipExists {
				line += " — " + sk.Reason
			}
			a.text(x0+2, y, w, stDim, trim(line, w-x0-4))
			y++
		}
	}
	return y
}

// elideLeft keeps the end of a string, which for a path being typed is where
// the attention is.
func elideLeft(s string, n int) string {
	r := []rune(s)
	if n < 4 || len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n+1:])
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
