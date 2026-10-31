package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
)

// What happened, for every volume that was asked for — not only the ones that
// worked. A volume missing from the list because it failed is the screen
// telling the reader less than it knows.

// resultRow is one volume's outcome, whatever that outcome was.
type resultRow struct {
	// volume is the volume's name; file is what was written, or empty.
	volume, file string
	state        queueState
	// pages written and pages the volume started with.
	pages, total int
	src, out     int64
	reason       string
	path         string
}

func (r resultRow) ok() bool { return r.state == queueWritten && r.pages == r.total }

// resultRows pairs what the conversion reported with the order it was asked
// to work in, so that every volume appears exactly once and in the order the
// reader chose them.
func (a *App) resultRows() []resultRow {
	res := a.result
	if res == nil {
		return nil
	}
	written := map[string]core.VolumeResult{}
	for _, v := range res.Volumes {
		written[v.Name] = v
	}
	skipped := map[string]core.Skipped{}
	for _, s := range res.Skipped {
		if s.Kind != core.SkipPage {
			skipped[s.Volume] = s
		}
	}

	order := make([]string, 0, len(a.queue))
	seen := map[string]bool{}
	for _, q := range a.queue {
		order, seen[q.name] = append(order, q.name), true
	}
	for _, v := range res.Volumes {
		if !seen[v.Name] {
			order, seen[v.Name] = append(order, v.Name), true
		}
	}
	for _, s := range res.Skipped {
		if s.Kind != core.SkipPage && !seen[s.Volume] {
			order, seen[s.Volume] = append(order, s.Volume), true
		}
	}

	rows := make([]resultRow, 0, len(order))
	for _, name := range order {
		row := resultRow{volume: name, state: queueFailed}
		switch v, ok := written[name]; {
		case ok:
			row = resultRow{
				volume: name, file: filepath.Base(v.Path), state: queueWritten,
				pages: v.Pages, total: v.PagesTotal,
				src: v.SourceBytes, out: v.OutputBytes, path: v.Path,
			}
			if len(v.Skipped) > 0 {
				row.reason = plural(len(v.Skipped), "page") + " left out"
			}
		default:
			s := skipped[name]
			row.reason, row.path = s.Reason, s.Path
			if s.Kind == core.SkipExists {
				row.state = queueExists
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// took is how long the run lasted, said at the precision the number
// deserves. A conversion that finished in four tenths of a second reported as
// "00:00" reads as a clock that is not working.
func took(d time.Duration) string {
	switch s := d.Seconds(); {
	case s < 10:
		return fmt.Sprintf("%.1f s", s)
	case s < 60:
		return fmt.Sprintf("%.0f s", s)
	default:
		return clock(d)
	}
}

// sizeNote says how the file compares with what went into it. Growth is as
// real an outcome as saving — the lossless profile wraps the pages untouched
// and the PDF around them is not free — and a screen that only knows how to
// report savings reports nothing at all in that case.
func sizeNote(src, out int64, long bool) (string, tcell.Style) {
	if src <= 0 || out <= 0 {
		return "", stDim
	}
	pct := float64(out-src) / float64(src) * 100
	switch {
	case pct < -0.5:
		if long {
			return fmt.Sprintf("%.0f%% smaller", -pct), stOK
		}
		return fmt.Sprintf("-%.0f%%", -pct), stOK
	case pct > 0.5:
		if long {
			return fmt.Sprintf("%.0f%% larger", pct), stWarn
		}
		return fmt.Sprintf("+%.0f%%", pct), stWarn
	}
	return "same size", stDim
}

func (a *App) drawDone(w, h int) {
	res := a.result

	outcome := core.OutcomeNothing
	if res != nil {
		outcome = res.Outcome()
	}
	tagText, tagColour, head := "DONE", colJade, "everything converted"
	switch outcome {
	case core.OutcomePartial:
		tagText, tagColour, head = "PARTLY DONE", colAmber, "some volumes were left out"
	case core.OutcomeNothing:
		tagText, tagColour, head = "NOTHING WRITTEN", colVermilion, "no PDF was produced"
	}
	x := a.tag(1, 4, w, tagColour, tagText)
	took := took(a.elapsed) + " elapsed"
	tookX := w - cols(took) - 2
	a.text(x, 4, tookX-2, stBase, fitRight(head, tookX-2-x))
	a.text(tookX, 4, w, stDim, took)
	a.hline(5, w)

	y := a.drawSummary(6, w, res)
	rows := a.resultRows()
	y = a.drawResults(y+1, w, h, rows)
	a.drawLeftOut(y, w, h, res)

	hints := []string{"o open folder", "e error log", "n convert again", "q quit"}
	if len(a.retryable()) > 0 {
		hints = []string{"o open folder", "r retry what was left out",
			"e error log", "n convert again", "q quit"}
	}
	a.keybar(h-1, w, hints)
}

// drawSummary is the mascot and the three facts beside it: how many files,
// how many pages of how many, and what it came to. It returns the row after.
func (a *App) drawSummary(top, w int, res *core.Result) int {
	sprite := moodDone.sprite(a.frame)
	colour := moodDone.color()
	if res == nil || res.Outcome() != core.OutcomeComplete {
		sprite, colour = moodWarning.sprite(a.frame), moodWarning.color()
	}
	for i, row := range sprite {
		a.text(4, top+i, w, stBase.Foreground(colour), row)
	}

	x0 := 20
	y := top
	if res != nil && len(res.Volumes) > 0 {
		a.text(x0, y, w, stBase.Bold(true), plural(len(res.Volumes), "PDF")+" written")
		y++
		pages := fmt.Sprintf("%d of %s", res.Pages(), plural(a.pagesTotal(), "page"))
		x := a.text(x0, y, w, stDim, pages)
		x = a.text(x+2, y, w, stFaint, "·")
		x = a.text(x+2, y, w, stDim,
			fmt.Sprintf("%s → %s", humanBytes(res.SourceBytes), humanBytes(res.OutputBytes)))
		if note, st := sizeNote(res.SourceBytes, res.OutputBytes, true); note != "" {
			x = a.text(x+2, y, w, stFaint, "·")
			a.text(x+2, y, w, st, note)
		}
		y += 2
	} else if a.convErr != nil {
		a.text(x0, y, w, stWarn, fitRight(a.convErr.Error(), w-x0-2))
		y += 2
	}

	// Where they are, or would have been. One folder, spelled out, because
	// the file names in the list below are relative to it.
	if a.plan != nil {
		a.text(x0, y, w, stBase, fitLeft(shortHome(a.plan.Output)+"/", w-x0-2))
		y++
	}
	// What was left alone is said even when nothing was written, because then
	// it is the whole of what happened.
	switch n := len(res.Conflicts()); {
	case res == nil:
	case n == 0:
		a.text(x0, y, w, stFaint, "nothing existing was overwritten")
		y++
	default:
		a.text(x0, y, w, stWarn, fitRight(
			plural(n, "volume")+" already in the output folder — left alone", w-x0-2))
		y++
	}
	if n := top + len(sprite); n > y {
		return n
	}
	return y
}

// drawResults lists every volume that was asked for, with what became of it.
func (a *App) drawResults(top, w, h int, rows []resultRow) int {
	if len(rows) == 0 {
		return top
	}
	a.text(2, top, w, stHeading, "RESULTS")
	y := top + 1

	names := make([]string, len(rows))
	pagesW, sizeW, deltaW := 0, 0, 0
	for i, r := range rows {
		names[i] = r.volume
		if r.file != "" {
			names[i] = r.file
		}
		if c := cols(resultPages(r)); c > pagesW {
			pagesW = c
		}
		if c := cols(resultSize(r)); c > sizeW {
			sizeW = c
		}
		if note, _ := sizeNote(r.src, r.out, false); cols(note) > deltaW {
			deltaW = cols(note)
		}
	}
	fit := nameFitter(names)

	// The columns from the right: how much smaller, the sizes, the pages.
	// A narrow window drops them in that order, the name keeping what is left.
	right := w - 2
	cut := func(need int) int {
		if right-need < 24 {
			return 0
		}
		right -= need + 2
		return right + 2
	}
	deltaX := cut(deltaW)
	sizeX := cut(sizeW)
	pagesX := cut(pagesW)
	// The name column is as wide as the names, not as wide as the window: a
	// column stretched across a large terminal pushes the figures to the far
	// side, where they stop reading as part of the same line.
	nameW := right - 4
	if longest := longestOf(names); longest < nameW {
		nameW = longest
		if pagesX > 0 {
			shift := right - 4 - nameW - 2
			deltaX, sizeX, pagesX = deltaX-shift, sizeX-shift, pagesX-shift
		}
	}

	for i, r := range rows {
		if y >= h-5 {
			a.text(4, y, w, stFaint, fmt.Sprintf("… and %d more", len(rows)-i))
			y++
			break
		}
		mark, mst := "◉", stOK
		switch {
		case r.state == queueExists:
			mark, mst = "•", stDim
		case r.state != queueWritten:
			mark, mst = "⚠", stAccent
		case !r.ok():
			mark, mst = "⚠", stWarn
		}
		a.text(2, y, w, mst, mark)

		nst := stBase
		if r.state != queueWritten {
			nst = stDim
		}
		a.text(4, y, w, nst, fit(names[i], nameW))

		if r.state != queueWritten {
			if reason := r.reason; reason != "" && pagesX > 0 {
				a.text(pagesX, y, w, stDim, fitRight(reason, w-pagesX-2))
			}
			y++
			continue
		}
		if pagesX > 0 {
			st := stDim
			if !r.ok() {
				st = stWarn
			}
			a.text(pagesX, y, w, st, resultPages(r))
		}
		if sizeX > 0 {
			a.text(sizeX, y, w, stDim, resultSize(r))
		}
		if deltaX > 0 {
			note, st := sizeNote(r.src, r.out, false)
			a.text(deltaX+deltaW-cols(note), y, w, st, note)
		}
		y++
	}
	return y
}

func resultPages(r resultRow) string {
	if r.state != queueWritten {
		return ""
	}
	if r.pages == r.total {
		return fmt.Sprintf("%d pages", r.pages)
	}
	return fmt.Sprintf("%d / %d pages", r.pages, r.total)
}

func resultSize(r resultRow) string {
	if r.state != queueWritten {
		return ""
	}
	return fmt.Sprintf("%s → %s", humanBytes(r.src), humanBytes(r.out))
}

// drawLeftOut spells out the first thing that went wrong, in full. The list
// above says which volumes; this says what happened and what it means for the
// file, which is the question a warning actually raises.
func (a *App) drawLeftOut(y, w int, h int, res *core.Result) int {
	if res == nil || y >= h-4 {
		return y
	}
	troubles := append(append([]core.Skipped{}, res.Failures()...), res.SkippedPages()...)
	if len(troubles) == 0 {
		return y
	}
	a.hline(y, w)
	y++

	first := troubles[0]
	head := plural(len(res.SkippedPages()), "page") + " skipped"
	if n := len(res.Failures()); n > 0 {
		head = plural(n, "volume") + " could not be converted"
		if len(res.SkippedPages()) > 0 {
			head += ", " + plural(len(res.SkippedPages()), "page") + " skipped"
		}
	}
	a.text(2, y, w, stWarn, "⚠ "+fitRight(head, w-4))
	y++
	if y < h-2 {
		a.text(4, y, w, stDim, fitRight(skipLine(first), w-6))
		y++
	}
	if y < h-2 && len(troubles) > 1 {
		a.text(4, y, w, stFaint,
			fitRight(fmt.Sprintf("… and %d more — e for the full log", len(troubles)-1), w-6))
		y++
	}
	return y
}

// skipLine is one line of the log: which volume, which page, and why.
func skipLine(s core.Skipped) string {
	parts := []string{s.Volume}
	if s.Page != "" {
		parts = append(parts, s.Page)
	}
	line := strings.Join(parts, " · ")
	if s.Reason != "" {
		line += " — " + s.Reason
	}
	return line
}

// ── the error log ────────────────────────────────────────────────────────────

// drawLog is every page and volume that did not make it, in full and in one
// place. The results screen has room for the first of them; a run over a
// library can leave dozens.
func (a *App) drawLog(w, h int) {
	res := a.result
	var all []core.Skipped
	if res != nil {
		all = res.Skipped
	}

	x := a.tag(1, 4, w, colAmber, "ERROR LOG")
	count := plural(len(all), "entry")
	if len(all) != 1 {
		count = fmt.Sprintf("%d entries", len(all))
	}
	countX := w - cols(count) - 2
	a.text(x, 4, countX-2, stBase, fitRight("what was left out, and why", countX-2-x))
	a.text(countX, 4, w, stDim, count)
	a.hline(5, w)

	top, bottom := 6, h-2
	rows := bottom - top
	if len(all) == 0 {
		a.text(2, top, w, stOK, "◉ nothing was left out")
		a.keybar(h-1, w, []string{"esc back", "q quit"})
		return
	}
	a.logI = clamp(a.logI, 0, len(all)-1)
	start := 0
	if rows > 0 && a.logI >= rows {
		start = a.logI - rows + 1
	}
	for i := start; i < len(all) && top < bottom; i++ {
		s := all[i]
		st := stWarn
		switch s.Kind {
		case core.SkipExists:
			st = stDim
		case core.SkipVolume:
			st = stAccent
		}
		a.text(2, top, w, st, "⚠")
		a.text(4, top, w, stBase, fitRight(skipLine(s), w-6))
		top++
		// The file that is in the way, where there is one, spelled out in
		// full: a path half shown is a path you cannot go and look at.
		if s.Path != "" && top < bottom {
			a.text(6, top, w, stFaint, fitLeft(shortHome(s.Path), w-8))
			top++
		}
	}
	if len(all) > rows {
		a.text(2, bottom-1, w, stFaint,
			fmt.Sprintf("%d of %d — ↑↓ to scroll", a.logI+1, len(all)))
	}
	a.keybar(h-1, w, []string{"↑↓ scroll", "esc back", "q quit"})
}

// ── retrying ─────────────────────────────────────────────────────────────────

// retryable is the volumes that were not written in full: the ones that
// failed, the ones that lost a page, and the ones left alone because a file
// was already there. Everything else came out whole and has nothing to redo.
func (a *App) retryable() []string {
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, r := range a.resultRows() {
		if r.state != queueWritten || !r.ok() {
			add(r.volume)
		}
	}
	return out
}

// retry starts again on what was left out.
//
// The source is scanned afresh first: the usual reason a page could not be
// read is that it was still being downloaded, and by now it may be there. The
// volumes that came out whole are left unticked, so nothing that worked is
// touched — and where a file is already in place the ordinary question is
// asked before anything is replaced.
func (a *App) retry(ctx context.Context) {
	want := a.retryable()
	if len(want) == 0 {
		return
	}
	a.result, a.convErr = nil, nil
	a.reloadPlan(ctx)
	if a.plan == nil {
		return
	}
	keep := map[string]bool{}
	for _, name := range want {
		keep[name] = true
	}
	any := false
	for i := range a.plan.Volumes {
		a.plan.Volumes[i].Selected = keep[a.plan.Volumes[i].Name]
		any = any || a.plan.Volumes[i].Selected
	}
	if !any {
		a.err = "nothing left to retry — the source no longer has those volumes"
		return
	}
	a.convertOrAsk(ctx)
}

func (a *App) keyDone(ctx context.Context, ev *tcell.EventKey) bool {
	switch ev.Rune() {
	case 'q':
		return true
	case 'n':
		a.result, a.convErr = nil, nil
		a.reloadPlan(ctx)
	case 'o':
		a.openOutputFolder()
	case 'e':
		a.logI = 0
		a.state = stateLog
	case 'r':
		a.retry(ctx)
	case '?':
		a.openDiagnostics()
	}
	if ev.Key() == tcell.KeyEscape {
		a.result, a.convErr = nil, nil
		a.reloadPlan(ctx)
	}
	return false
}

func (a *App) keyLog(ev *tcell.EventKey) bool {
	n := 0
	if a.result != nil {
		n = len(a.result.Skipped)
	}
	switch ev.Key() {
	case tcell.KeyUp:
		a.logI = clamp(a.logI-1, 0, n-1)
	case tcell.KeyDown:
		a.logI = clamp(a.logI+1, 0, n-1)
	case tcell.KeyEscape:
		a.state = stateDone
	}
	switch ev.Rune() {
	case 'q':
		return true
	case 'e':
		a.state = stateDone
	}
	return false
}
