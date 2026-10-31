package tui

import (
	"fmt"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
)

// The screen that is up for as long as the work takes, so it has to answer
// the questions a wait produces: where are we, how much longer, and is
// anything going wrong. The queue answers the first, the clock the second,
// and a volume that could not be written says so the moment it is known
// rather than at the end.

// queueState is what has become of one volume.
type queueState int

const (
	queueWaiting queueState = iota
	queueRunning
	queueWritten
	queueFailed
	queueExists
)

type queueItem struct {
	name  string
	pages int
	state queueState
	// done is how many pages of this volume are finished, while it is the one
	// being written.
	done int
}

// startQueue builds the list the conversion will work through, in the order
// the core will take them.
func (a *App) startQueue() {
	sel := a.plan.Selected()
	a.queue = make([]queueItem, len(sel))
	for i, v := range sel {
		a.queue[i] = queueItem{name: v.Name, pages: len(v.Pages)}
	}
	a.started = time.Now()
}

// onProgress moves the queue along. The core reports which volume and which
// page; which volumes are behind it, and what became of them, arrives
// separately — see onVolumeDone.
func (a *App) onProgress(p core.Progress) {
	a.progress = p
	i := p.Volume - 1
	if i < 0 || i >= len(a.queue) {
		return
	}
	if a.queue[i].state == queueWaiting {
		a.queue[i].state = queueRunning
	}
	a.queue[i].done = p.Page
	if p.Pages > 0 {
		a.queue[i].pages = p.Pages
	}
}

func (a *App) onVolumeDone(name string, skip *core.Skipped) {
	for i := range a.queue {
		if a.queue[i].name != name || a.queue[i].state == queueWritten ||
			a.queue[i].state == queueFailed || a.queue[i].state == queueExists {
			continue
		}
		switch {
		case skip == nil:
			a.queue[i].state = queueWritten
			a.queue[i].done = a.queue[i].pages
		case skip.Kind == core.SkipExists:
			a.queue[i].state = queueExists
		default:
			a.queue[i].state = queueFailed
		}
		return
	}
}

// pagesWritten is how far through the whole run we are, counting the volumes
// behind us as well as the one in hand. It is what the total bar and the
// estimate are built from.
func (a *App) pagesWritten() int {
	n := 0
	for _, q := range a.queue {
		switch q.state {
		case queueWritten, queueFailed, queueExists:
			n += q.pages
		case queueRunning:
			n += q.done
		}
	}
	return n
}

func (a *App) pagesTotal() int {
	n := 0
	for _, q := range a.queue {
		n += q.pages
	}
	return n
}

func (a *App) drawConverting(w, h int) {
	a.animating = a.animate

	name := a.progress.VolumeName
	if name == "" && len(a.queue) > 0 {
		name = a.queue[0].name
	}
	x := a.tag(1, 4, w, colAmber, "CONVERTING")
	where := fmt.Sprintf("%d of %s", max(a.progress.Volume, 1),
		plural(max(len(a.queue), 1), "volume"))
	whereX := w - cols(where) - 2
	a.text(x, 4, whereX-2, stBase, fitLeft(name, whereX-2-x))
	a.text(whereX, 4, w, stDim, where)
	a.hline(5, w)

	l := convertLayout(w, h, a.queue)
	a.vline(l.left, l.top, l.bottom)
	a.drawQueue(l)
	a.drawWorks(l)

	a.hline(l.bottom, w)
	a.drawBars(l.bottom+1, w)

	hints := []string{"esc cancel — finished volumes are kept", "a animation"}
	if !a.animate {
		hints = []string{"esc cancel — finished volumes are kept", "a animation (off)"}
	}
	a.keybar(h-1, w, hints)
}

// drawQueue is the list of volumes and what has become of each.
func (a *App) drawQueue(l layout) {
	a.text(2, l.top, l.left, stHeading, "QUEUE")

	names := make([]string, len(a.queue))
	statusW := 0
	for i, q := range a.queue {
		names[i] = q.name
		if c := cols(queueStatus(q)); c > statusW {
			statusW = c
		}
	}
	fit := nameFitter(names)
	rows := l.bottom - l.top - 4

	// Keep the volume being written on screen in a long queue.
	start := 0
	cur := max(a.progress.Volume-1, 0)
	if rows > 0 && cur >= rows {
		start = cur - rows + 1
	}

	y := l.top + 2
	for i := start; i < len(a.queue) && y < l.bottom-2; i++ {
		q := a.queue[i]
		mark, mst := "◌", stFaint
		switch q.state {
		case queueRunning:
			mark, mst = "◍", stWarn
		case queueWritten:
			mark, mst = "◉", stOK
		case queueFailed:
			mark, mst = "⚠", stAccent
		case queueExists:
			mark, mst = "•", stDim
		}
		a.text(2, y, l.left, mst, mark)

		status := queueStatus(q)
		a.text(4, y, l.left, stBase, fit(q.name, l.left-6-statusW))
		a.text(l.left-1-cols(status), y, l.left, mst, status)
		y++
	}

	a.drawClock(l)
}

func queueStatus(q queueItem) string {
	switch q.state {
	case queueRunning:
		return fmt.Sprintf("%d/%d", q.done, q.pages)
	case queueWritten:
		return "done"
	case queueFailed:
		return "failed"
	case queueExists:
		return "there"
	default:
		return "queued"
	}
}

// drawClock is how long it has taken and how long is left. The estimate is
// the rate so far, which is the only rate anyone has: it settles within a few
// pages and it is honest about being an estimate.
func (a *App) drawClock(l layout) {
	elapsed := time.Since(a.started)
	done, total := a.pagesWritten(), a.pagesTotal()

	a.text(2, l.bottom-2, l.left, stDim,
		fitRight("elapsed "+clock(elapsed), l.left-3))

	rest := "—"
	rate := 0.0
	if s := elapsed.Seconds(); s > 0.5 && done > 0 {
		rate = float64(done) / s
		if rate > 0 && total > done {
			rest = "~" + clock(time.Duration(float64(total-done)/rate*float64(time.Second)))
		}
	}
	// The time left and the rate, or just the time left: an elided
	// "~00:06 left · 4.0 …" says less than either half of it does.
	line := rest + " left"
	room := l.left - 3
	if rate > 0 {
		if full := line + fmt.Sprintf(" · %.1f pg/s", rate); cols(full) <= room {
			line = full
		}
	}
	a.text(2, l.bottom-1, l.left, stDim, fitRight(line, room))
}

func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Seconds() + 0.5)
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// drawWorks is the composition: the mascot, the belt carrying pages, and the
// stack they land in. It is the only part of the screen that is decoration,
// so it is the first thing a small terminal loses.
func (a *App) drawWorks(l layout) {
	x0 := l.left + 2
	pw := l.w - x0 - 1
	rows := l.bottom - l.top

	frame := a.frame
	if !a.animate {
		frame = 0
	}
	cat := append(moodWorking.sprite(frame), mascotFeet)
	belt := beltSprite(frame / 2)
	stack := stackSprite(frac(a.pagesWritten(), a.pagesTotal()))

	// Each piece is dropped from the right when the room runs out, the
	// mascot last: it is the one that says the program is alive.
	parts := [][]string{cat, belt, stack}
	width := func(n int) int {
		total := 0
		for i := 0; i < n; i++ {
			total += cols(parts[i][0]) + 2
		}
		return total - 2
	}
	show := len(parts)
	for show > 0 && width(show) > pw {
		show--
	}
	if show == 0 || rows < len(cat)+1 {
		return
	}

	// The storyboard sits under the composition when there is room for it,
	// so it is the first thing a short window loses.
	tall := len(cat)
	board := rows >= tall+storyboardRows+2 && pw >= storyboardCols
	if board {
		tall += storyboardRows + 1
	}

	x := x0 + (pw-width(show))/2
	y := l.top + (rows-tall)/2
	if board {
		a.drawStoryboard(x0+(pw-storyboardCols)/2, y+len(cat)+1, frame)
	}
	for i := 0; i < show; i++ {
		st := stBase.Foreground(moodWorking.color())
		switch i {
		case 1:
			st = stDim
		case 2:
			st = stOK
		}
		for j, row := range parts[i] {
			a.text(x, y+j, l.w, st, row)
		}
		x += cols(parts[i][0]) + 2
	}
}

// drawBars is the two progress rows: this volume, and the whole run. They are
// separate because they answer different questions — whether this file is
// nearly written, and whether the wait is nearly over.
func (a *App) drawBars(y, w int) {
	p := a.progress
	label := fitLeft(p.VolumeName, 22)
	if label == "" {
		label = "volume"
	}
	total := "total"

	// One column for both labels, so the two bars line up under each other.
	lw := cols(label)
	if c := cols(total); c > lw {
		lw = c
	}
	barX := 2 + lw + 2
	barW := w - barX - 26
	if barW > 48 {
		barW = 48
	}
	if barW < 8 {
		barW = 8
	}

	volFrac := frac(p.Page, p.Pages)
	a.text(2, y, w, stBase, label)
	a.bar(barX, y, barW, volFrac, colAmber)
	x := a.text(barX+barW+2, y, w, stWarn, fmt.Sprintf("%3.0f%%", 100*volFrac))
	a.text(x+2, y, w, stDim, fmt.Sprintf("page %d / %d", p.Page, p.Pages))

	done, all := a.pagesWritten(), a.pagesTotal()
	totalFrac := frac(done, all)
	a.text(2, y+1, w, stDim, total)
	a.bar(barX, y+1, barW, totalFrac, colJade)
	x = a.text(barX+barW+2, y+1, w, stOK, fmt.Sprintf("%3.0f%%", 100*totalFrac))
	a.text(x+2, y+1, w, stDim, fmt.Sprintf("%d / %d pages", done, all))
}

// convertLayout sizes the queue pane from the names and the states it has to
// show, the same way the other screens size theirs.
func convertLayout(w, h int, queue []queueItem) layout {
	l := layout{w: w, h: h, top: 6, bottom: h - 5}

	longest, statusW := 0, 0
	for _, q := range queue {
		if c := cols(q.name); c > longest {
			longest = c
		}
		if c := cols(queueStatus(q)); c > statusW {
			statusW = c
		}
	}
	// The mark, a gap, the longest name, a gap, the status, a margin.
	want := 2 + 2 + longest + 2 + statusW + 1
	if want < minLeftPane {
		want = minLeftPane
	}
	max := w * maxLeftPanePct / 100
	if m := w - rightPaneFloor; m < max {
		max = m
	}
	if want > max {
		want = max
	}
	if want < minLeftPane {
		want = minLeftPane
	}
	l.left = want
	return l
}

func (a *App) keyConverting(ev *tcell.EventKey) {
	if ev.Key() == tcell.KeyEscape && a.cancel != nil {
		a.cancel()
		return
	}
	if ev.Rune() == 'a' {
		a.animate = !a.animate
	}
}

// The storyboard: the frames the belt loops through, with the one on screen
// lit. It is in the approved concept as a sheet for the eye rather than a
// control, and it is drawn here for the same reason — it says at a glance
// that the picture is a loop of six and not a program that has stopped.
const (
	storyboardFrame = 5
	storyboardRows  = 3
	storyboardCols  = beltFrames*(storyboardFrame+1) - 1
)

func (a *App) drawStoryboard(x0, y, frame int) {
	a.text(x0, y, a.w(), stFaint,
		fitRight(fmt.Sprintf("storyboard · %d frames", beltFrames), storyboardCols))
	live := (frame / 2) % beltFrames
	for i := 0; i < beltFrames; i++ {
		st := stFaint
		if i == live {
			st = stAccent
		}
		x := x0 + i*(storyboardFrame+1)
		// One page travelling, which is the whole of what the loop does.
		row := []rune("     ")
		if i < storyboardFrame {
			row[i] = '▤'
		} else {
			row[storyboardFrame-1] = '▰'
		}
		a.text(x, y+1, x+storyboardFrame, st, string(row))
		a.text(x, y+2, x+storyboardFrame, st, "═════")
	}
}

// w is the screen width, for the clip bounds the drawing helpers take.
func (a *App) w() int {
	w, _ := a.screen.Size()
	return w
}
