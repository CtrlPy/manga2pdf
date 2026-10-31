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
	"github.com/mattn/go-runewidth"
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
	a.animating = false
	a.wantPlace = nil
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
	case statePreview:
		a.drawPreview(w, h)
	case stateConverting:
		a.animating = true
		a.drawConverting(w, h)
	case stateDone:
		a.animating = true
		a.drawDone(w, h)
	}
	a.screen.Show()
	// Anything written straight to the terminal goes after the paint, or the
	// paint would go over it.
	a.syncPlacement()
}

// ── chrome ───────────────────────────────────────────────────────────────────

func (a *App) drawHeader(w int) {
	for i, row := range sealRows {
		a.text(1, i, w, stAccent, row)
	}
	a.text(9, 1, w, stBase.Bold(true), "manga2pdf")
	// The tagline yields to the version, which is the one thing here a user
	// may need to read back to someone.
	versionX := w - cols(version) - 2
	a.text(20, 1, versionX-2, stDim,
		fitRight("·  convert manga for tablets and e-readers", versionX-22))
	a.text(versionX, 1, w, stDim, version)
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
		cw := runewidth.RuneWidth(r)
		if cw < 1 {
			cw = 1
		}
		if x+cw > maxX {
			break
		}
		a.screen.SetContent(x, y, r, nil, st)
		x += cw
	}
	return x
}

// tag draws an inverted label, the motif every footer row starts with.
func (a *App) tag(x, y, maxX int, c tcell.Color, label string) int {
	x = a.text(x, y, maxX, tagStyle(c), " "+label+" ")
	return a.text(x, y, maxX, stBase, " ")
}

// ── plan ─────────────────────────────────────────────────────────────────────

func (a *App) drawPlan(w, h int) {
	if a.plan == nil {
		a.text(2, 5, w, stWarn, "Nothing loaded. Press ← to choose a folder.")
		a.keybar(h-1, w, []string{"← open", "q quit"})
		return
	}

	a.tag(1, 4, w, colVermilion, "SOURCE")
	// What was found, not what was chosen: the footer under the volumes says
	// what will be produced, and a row that changed as volumes were ticked
	// would leave nothing describing the source at all.
	pages, bytes := 0, int64(0)
	for _, v := range a.plan.Volumes {
		pages += len(v.Pages)
		bytes += v.Bytes()
	}
	meta := fmt.Sprintf("%s · %d pages · %s",
		plural(len(a.plan.Volumes), "volume"), pages, humanBytes(bytes))
	metaX := w - cols(meta) - 2
	a.text(10, 4, w, stBase, fitLeft(a.plan.Source, metaX-12))
	a.text(metaX, 4, w, stDim, meta)
	a.hline(5, w)

	names := make([]string, len(a.plan.Volumes))
	maxCount := 0
	for i, v := range a.plan.Volumes {
		names[i] = v.Name
		if len(v.Pages) > maxCount {
			maxCount = len(v.Pages)
		}
	}
	l := planLayout(w, h, names, maxCount)

	a.vline(l.left, l.top, l.bottom)
	a.drawVolumes(l, names)
	a.drawPages(l)

	a.hline(l.bottom, w)
	a.drawQuality(l.bottom+1, w)
	a.drawOutput(l.bottom+2, w)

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
			"↑↓ move", "space select", "→ pages", "p preview",
			"a all", "1 2 3 quality", "o output", "⏎ convert", "q quit",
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

func (a *App) drawVolumes(l layout, names []string) {
	a.text(2, l.top, l.left, stHeading, "VOLUMES")

	// What is left for the name once the mark, the dot and the page count
	// have taken their columns.
	fit := nameFitter(names)
	rows := l.bottom - l.top - 3

	// Keep the cursor on screen in a list longer than the pane.
	start := 0
	if rows > 0 && a.volI >= rows {
		start = a.volI - rows + 1
	}

	y := l.top + 2
	for i := start; i < len(a.plan.Volumes); i++ {
		if y >= l.bottom-2 {
			break
		}
		v := a.plan.Volumes[i]
		st := stBase
		if i == a.volI {
			st = stSelected
			for x := 0; x < l.left; x++ {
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
		a.text(2, y, l.left, mst, mark)

		count := fmt.Sprintf("%d", len(v.Pages))
		room := l.left - 4 - cols(count) - 3
		a.text(4, y, l.left, st, fit(v.Name, room))

		// One column for a mark, and two things that could claim it. A page
		// that will be lost outranks a file that will be asked about: the
		// second is a question, the first is a loss.
		mark, est := "", stWarn
		switch {
		case len(v.Unreadable()) > 0:
			mark = "⚠"
		case a.outputExists(v):
			// Already converted at this quality: say so here, so the question
			// at the end is never a surprise.
			mark = "•"
		}
		if i == a.volI {
			est = stSelected
		}
		if mark != "" {
			a.text(l.left-cols(count)-3, y, l.left, est, mark)
		}
		cst := stDim
		if i == a.volI {
			cst = stSelected
		}
		a.text(l.left-cols(count)-1, y, l.left, cst, count)
		y++
	}

	// What was chosen, and what it comes to. Two lines rather than one: the
	// count answers "did I tick the right ones" and the size answers "will
	// this fit on the tablet", and they are different questions.
	sel := len(a.plan.Selected())
	a.text(2, l.bottom-2, l.left, stDim,
		fitRight(fmt.Sprintf("selected %d of %d", sel, len(a.plan.Volumes)), l.left-3))
	// Both if they fit; the size alone if they do not. The page count is on
	// every row above and in the source line, while the total size is
	// nowhere else — and an elided "12 pages · …" says less than either.
	x := a.text(2, l.bottom-1, l.left, stFaint, "output ")
	room := l.left - x - 1
	out := fmt.Sprintf("%d pages · %s", a.plan.Pages(), humanBytes(a.plan.Bytes()))
	if cols(out) > room {
		out = humanBytes(a.plan.Bytes())
	}
	a.text(x, l.bottom-1, l.left, stDim, fitRight(out, room))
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

func (a *App) drawPages(l layout) {
	if a.volI >= len(a.plan.Volumes) {
		return
	}
	x0, top, w, bottom := l.left+2, l.top, l.w, l.bottom
	vol := a.plan.Volumes[a.volI]
	a.text(x0, top, w, stHeading, "PAGES")
	// What the volume is made of. The name is already on the left, lit up, so
	// the room goes to the chapters instead of repeating it.
	made := fmt.Sprintf("%d pages", len(vol.Pages))
	if ch := vol.Chapters(); len(ch) > 0 {
		made = chapterNote(vol) + " · " + made
	}
	x := a.text(x0+7, top, w, stDim, made)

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
	// The note after the file name explains why a volume is not ticked, so it
	// gets its columns first and the name takes what is left.
	note := ""
	switch {
	case vol.Shallow && !vol.Selected:
		// Why this one is not ticked: it is whatever was lying loose in the
		// source folder, which is rarely the manga.
		note = "loose files in the source folder"
	case !vol.Selected:
		note = "not selected"
	case a.outputExists(vol):
		note = "already there"
	}
	room := w - x - 2
	if note != "" {
		room -= cols(note) + 2
	}
	x = a.text(x, top, w, st,
		fitLeft(core.OutputName(vol.Name, a.profile, a.plan.Names), room))
	if note != "" {
		a.text(x+2, top, w, stDim, note)
	}

	gc, gr := l.gridCols(), l.gridRows()
	a.gridCols = gc
	shown := gc * gr

	// Scroll by whole rows so the page under the cursor is on screen. The
	// grid has to reach page 77 or the preview cannot be opened on it.
	start := 0
	if a.focus == 1 && a.pageI >= shown {
		start = ((a.pageI-shown)/gc + 1) * gc
	}
	for i := 0; i < shown && start+i < len(vol.Pages); i++ {
		cx := x0 + (i%gc)*(l.thumbW+2)
		cy := top + 2 + (i/gc)*(l.thumbH+1)
		if cy+l.thumbH >= bottom {
			break
		}
		n := start + i
		page := vol.Pages[n]
		a.drawThumb(cx, cy, l.thumbW, l.thumbH, page)
		nst := stDim
		if page.Size == 0 {
			nst = stWarn
		}
		if a.focus == 1 && n == a.pageI {
			nst = stSelected
		}
		a.text(cx, cy+l.thumbH, w, nst, fmt.Sprintf("%d", n+1))
	}

	// What is left over, on the left.
	left := ""
	if rest := len(vol.Pages) - start - shown; rest > 0 {
		left = fmt.Sprintf("… and %d more", rest)
		a.text(x0, bottom-1, w, stDim, left)
	}

	// And on the right, the notes, most important first: each is placed from
	// the edge inward and what no longer fits is dropped, so a page that will
	// be lost is never the one that falls off. A reader seeing a coarse
	// preview otherwise cannot tell whether their terminal cannot do better
	// or the program never asked.
	notes := []struct {
		text string
		st   tcell.Style
	}{}
	if bad := vol.Unreadable(); len(bad) > 0 {
		what := plural(len(bad), "page")
		if len(bad) == 1 {
			what = fitLeft(bad[0].Rel, 20)
		}
		notes = append(notes, struct {
			text string
			st   tcell.Style
		}{"⚠ " + what + " unreadable — will be skipped", stWarn})
	}
	notes = append(notes, struct {
		text string
		st   tcell.Style
	}{"p  preview · " + rendererName(a.proto), stDim})

	right := w - 2
	for _, n := range notes {
		x := right - cols(n.text)
		if x < x0+cols(left)+2 {
			break
		}
		a.text(x, bottom-1, right, n.st, n.text)
		right = x - 2
	}
}

func (a *App) drawThumb(x, y, tw, th int, p core.Page) {
	art, ready := a.thumbs.get(p, tw, th)
	if !ready || art.Cols == 0 {
		// Two different nothings: a page still being decoded, and one that
		// cannot be. Only the second is a fact about the manga.
		glyph, st := '░', stFaint
		if ready || p.Size == 0 {
			glyph, st = '▒', stWarn
		}
		for j := 0; j < th; j++ {
			for i := 0; i < tw; i++ {
				a.screen.SetContent(x+i, y+j, glyph, nil, st)
			}
		}
		return
	}
	a.drawArt(art, x, y)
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
		a.text(w-cols(hint)-2, y, w, stDim, hint)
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
		x = a.text(x, y, w, stBase.Underline(true), fitLeft(a.editBuf, noteX-x-2))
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
	a.text(x, y, w, pst, fitLeft(a.plan.Output, noteX-x-2))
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
	a.text(cols(tagText)+5, 4, w, stBase, head)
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
			nameRoom := w - x0 - cols(stat) - 6
			a.text(x0+2, y, w, stBase, fitRight(filepath.Base(v.Path), nameRoom))
			a.text(w-cols(stat)-2, y, w, stDim, stat)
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
			a.text(x0+2, y, w, stDim, fitRight(line, w-x0-4))
			y++
		}
	}
	return y
}

// keybar draws the key hints, dropping what will not fit. The last hint is
// always the way out, so it keeps its columns and the middle gives way first:
// a user who cannot see how to quit is stuck, one who cannot see a shortcut
// is only slower.
func (a *App) keybar(y, w int, items []string) {
	a.hline(y-1, w)
	x := 2
	last := ""
	if len(items) > 1 {
		last = items[len(items)-1]
		items = items[:len(items)-1]
	}
	reserve := 0
	if last != "" {
		reserve = cols(last) + 3
	}
	for _, it := range items {
		if x+cols(it)+3+reserve > w {
			break
		}
		parts := strings.SplitN(it, " ", 2)
		x = a.text(x, y, w, stBase, parts[0])
		if len(parts) > 1 {
			x = a.text(x+1, y, w, stDim, parts[1])
		}
		x += 3
	}
	if last != "" {
		parts := strings.SplitN(last, " ", 2)
		lx := w - reserve
		if lx < x {
			lx = x
		}
		lx = a.text(lx, y, w, stBase, parts[0])
		if len(parts) > 1 {
			a.text(lx+1, y, w, stDim, parts[1])
		}
	}
}

func execCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	return cmd.Start()
}
