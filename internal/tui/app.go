// Package tui is manga2pdf's terminal interface. Like the CLI it only drives
// internal/core; no conversion logic lives here.
package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/CtrlPy/manga2pdf/internal/tui/termimg"
	"github.com/gdamore/tcell/v2"
)

type state int

const (
	stateBrowse state = iota
	statePlan
	statePreview
	stateConverting
	stateDone
	stateLog
	stateDiagnostics
)

// App holds everything the interface needs. All mutation happens on the event
// loop goroutine; work done elsewhere reports back through posted events.
type App struct {
	screen tcell.Screen
	state  state

	// browse
	cwd     string
	entries []browseEntry
	browseI int
	// shown is entries after the filter — what the cursor actually moves
	// through. filtering says the keyboard is editing the filter.
	shown     []browseEntry
	filter    string
	filtering bool
	// opening is a source the reader asked for before it had been described.
	opening string

	// plan
	plan    *core.Plan
	source  string // what was scanned, so the plan can be refreshed
	volI    int
	pageI   int
	profile core.Profile
	focus   int // 0 = volumes, 1 = pages

	// The output folder is edited in place on its own row rather than in a
	// dialog, so the plan stays on screen while it is being changed.
	editing bool
	editBuf string

	// conflicts holds the output files already on disk, while the user is
	// being asked what to do about them. Nothing is ever replaced without
	// that answer.
	conflicts []string

	// conversion
	cancel   context.CancelFunc
	progress core.Progress
	result   *core.Result
	convErr  error
	// queue is one entry per volume being converted, in the order the core
	// takes them, and started is when the run began — the clock on the
	// converting screen is measured from it.
	queue   []queueItem
	started time.Time
	// elapsed is how long the finished run took, frozen when it ended so the
	// results screen does not go on counting.
	elapsed time.Duration
	// logI is where the error log is scrolled to, diagI the same for the
	// terminal report, and diagFrom the screen it was opened from.
	logI     int
	diagI    int
	diagFrom state
	// animate is whether the composition moves. It is on by default and the
	// reader can turn it off.
	animate bool

	// preview
	caps termimg.Caps
	// proto is the renderer in use and autoTier whether it is still the one
	// the terminal was judged to deserve.
	proto    termimg.Protocol
	autoTier bool
	zoom     int
	// panX and panY are the middle of the view, as a share of the page, and
	// only mean anything while it is zoomed in.
	panX, panY float64
	// gridCols is how many thumbnails the last frame put across the page
	// pane, which is what up and down have to move by.
	gridCols int
	// placed is the image currently on the terminal, which tcell does not
	// know about and cannot repaint; wantPlace is the one the last frame
	// asked for. lastFallback is why a renderer was not used.
	placed       *placement
	wantPlace    *placement
	lastFallback string

	thumbs *thumbCache
	// scans describes the folder under the cursor in the browser, shapes says
	// what is in each row of the listing, and pages decodes the page the
	// preview is showing. All three work off the event loop.
	scans  *scanner
	shapes *shapeCache
	pages  *pageLoader
	frame  int
	// animating says the last frame had something moving in it, so the tick
	// is worth a repaint. Everything else leaves the screen alone.
	animating bool
	err       string

	needsDraw atomic.Bool
}

// Posted when background work needs the screen redrawn.
type redrawEvent struct{ tcell.EventTime }

// Posted on the animation tick. Driving the frame counter through the event
// loop keeps every piece of App state owned by one goroutine.
type tickEvent struct{ tcell.EventTime }

// Posted as conversion advances.
type progressEvent struct {
	tcell.EventTime
	p core.Progress
}

// Posted when the context is cancelled, so a signal ends the interface even
// while a text field has the keyboard.
type quitEvent struct{ tcell.EventTime }

// Posted as each volume finishes, with what became of it.
type volumeEvent struct {
	tcell.EventTime
	name string
	skip *core.Skipped
}

// Posted when a conversion finishes.
type doneEvent struct {
	tcell.EventTime
	res *core.Result
	err error
}

// Run starts the interface on the real terminal. source may be empty, in which
// case it opens on the file browser.
func Run(ctx context.Context, source string) error {
	// Ask the terminal what it can do while we still own it. Once the screen
	// is up, tcell is reading the tty, and a query would be answered to
	// whichever reader won. It costs a fifth of a second at worst, once.
	caps := termimg.Probe(termimg.ProbeTimeout)

	screen, err := tcell.NewScreen()
	if err != nil {
		return fmt.Errorf("cannot start the terminal interface: %w", err)
	}
	if err := screen.Init(); err != nil {
		return fmt.Errorf("cannot initialise the terminal: %w", err)
	}
	defer screen.Fini()
	screen.EnableMouse()
	return runWith(ctx, screen, source, caps)
}

// RunWith drives the interface on a screen the caller supplies, which is how
// the tests exercise it without a terminal. Such a screen has no terminal to
// ask, so it gets the renderer that needs no asking.
func RunWith(ctx context.Context, screen tcell.Screen, source string) error {
	return runWith(ctx, screen, source, termimg.Caps{})
}

func runWith(ctx context.Context, screen tcell.Screen, source string, caps termimg.Caps) error {
	screen.SetStyle(stBase)

	a := &App{
		screen:   screen,
		profile:  core.ProfileOriginal,
		caps:     caps,
		proto:    caps.Best,
		autoTier: true,
		panX:     0.5,
		panY:     0.5,
		animate:  true,
	}
	a.thumbs = newThumbCache(func() { a.requestDraw() })
	a.scans = newScanner(ctx, func() { a.requestDraw() })
	a.shapes = newShapeCache(func() { a.requestDraw() })
	a.pages = newPageLoader(func() { a.requestDraw() })
	defer a.scans.close()
	defer a.shapes.close()
	defer a.pages.close()
	defer a.unplace()

	if source != "" {
		a.loadPlan(ctx, source)
	} else {
		// A terminal tool should open where the terminal is.
		wd, err := os.Getwd()
		if err != nil {
			wd, _ = os.UserHomeDir()
		}
		a.openDir(wd)
	}

	// A slow tick drives the mascot and the spinner. Twelve frames a second is
	// enough to read as motion and cheap enough to leave the CPU alone.
	ticker := time.NewTicker(time.Second / 12)
	defer ticker.Stop()
	go func() {
		for range ticker.C {
			if err := screen.PostEvent(&tickEvent{}); err != nil {
				return
			}
		}
	}()

	go func() {
		<-ctx.Done()
		post(screen, &quitEvent{})
	}()

	a.draw()
	for {
		ev := screen.PollEvent()
		if ev == nil {
			return nil
		}
		switch ev := ev.(type) {
		case *tcell.EventResize:
			// The image on the terminal belongs to the old geometry, and the
			// cell it was sized against may have changed with the font.
			a.unplace()
			a.refreshCellSize()
			screen.Sync()
		case *quitEvent:
			return nil
		case *redrawEvent:
			// fall through to draw
		case *tickEvent:
			a.frame++
			if !a.animating {
				continue // nothing is moving; skip the repaint
			}
		case *progressEvent:
			a.onProgress(ev.p)
		case *volumeEvent:
			a.onVolumeDone(ev.name, ev.skip)
		case *doneEvent:
			a.result, a.convErr = ev.res, ev.err
			a.elapsed = time.Since(a.started)
			a.state = stateDone
		case *tcell.EventKey:
			a.err = ""
			if quit := a.onKey(ctx, ev); quit {
				return nil
			}
		}
		a.settle()
		a.draw()
	}
}

// post delivers an event that must not be lost.
//
// tcell's PostEvent drops the event when the queue is full and says so in its
// error, which the interface used to discard. Most events can be dropped —
// another tick comes in a twelfth of a second, and the next progress report
// supersedes the last — but the ones that say a run has finished cannot be:
// a lost one leaves the interface on the converting screen for ever, with the
// work done and nothing moving. Seen under the race detector, where the event
// loop drains slowly enough for the queue to fill.
//
// It gives up after a couple of seconds rather than blocking for ever: by then
// either the queue has drained or there is no interface left to tell.
func post(screen tcell.Screen, ev tcell.Event) {
	for i := 0; i < 400; i++ {
		if err := screen.PostEvent(ev); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (a *App) requestDraw() {
	if a.needsDraw.Swap(true) {
		return // one pending redraw is enough
	}
	go func() {
		a.needsDraw.Store(false)
		_ = a.screen.PostEvent(&redrawEvent{})
	}()
}

func (a *App) onKey(ctx context.Context, ev *tcell.EventKey) bool {
	if ev.Key() == tcell.KeyCtrlC {
		if a.state == stateConverting && a.cancel != nil {
			a.cancel()
			return false
		}
		a.unplace()
		return true
	}

	switch a.state {
	case stateBrowse:
		return a.keyBrowse(ev)
	case statePlan:
		return a.keyPlan(ctx, ev)
	case statePreview:
		return a.keyPreview(ev)
	case stateConverting:
		a.keyConverting(ev)
	case stateDone:
		return a.keyDone(ctx, ev)
	case stateLog:
		return a.keyLog(ev)
	case stateDiagnostics:
		return a.keyDiagnostics(ev)
	}
	return false
}

func (a *App) keyPlan(ctx context.Context, ev *tcell.EventKey) bool {
	if a.plan == nil {
		if ev.Rune() == 'q' || ev.Key() == tcell.KeyEscape {
			return true
		}
		return false
	}
	if a.editing {
		a.keyEditOutput(ev)
		return false
	}
	if a.conflicts != nil {
		a.keyConflict(ctx, ev)
		return false
	}
	pages := 0
	if a.volI < len(a.plan.Volumes) {
		pages = len(a.plan.Volumes[a.volI].Pages)
	}
	switch ev.Key() {
	case tcell.KeyUp:
		if a.focus == 0 {
			a.volI = clamp(a.volI-1, 0, len(a.plan.Volumes)-1)
			a.pageI = 0
		} else {
			a.pageI = clamp(a.pageI-a.gridCols, 0, pages-1)
		}
	case tcell.KeyDown:
		if a.focus == 0 {
			a.volI = clamp(a.volI+1, 0, len(a.plan.Volumes)-1)
			a.pageI = 0
		} else {
			a.pageI = clamp(a.pageI+a.gridCols, 0, pages-1)
		}
	case tcell.KeyRight:
		if a.focus == 1 {
			a.pageI = clamp(a.pageI+1, 0, pages-1)
		} else {
			a.focus = 1
		}
	case tcell.KeyLeft:
		switch {
		case a.focus == 1 && a.pageI%max(a.gridCols, 1) != 0:
			a.pageI = clamp(a.pageI-1, 0, pages-1)
		case a.focus == 1:
			// At the left edge of the grid, the way out is back to the
			// volumes rather than to the previous row.
			a.focus = 0
		default:
			a.state = stateBrowse
		}
	case tcell.KeyTab:
		a.focus = 1 - a.focus
	case tcell.KeyEnter:
		a.convertOrAsk(ctx)
	case tcell.KeyEscape:
		a.state = stateBrowse
	}

	switch ev.Rune() {
	case 'q':
		return true
	case ' ':
		if a.volI < len(a.plan.Volumes) {
			v := &a.plan.Volumes[a.volI]
			v.Selected = !v.Selected
		}
	case 'a':
		all := true
		for _, v := range a.plan.Volumes {
			if !v.Selected {
				all = false
			}
		}
		for i := range a.plan.Volumes {
			a.plan.Volumes[i].Selected = !all
		}
	case '1':
		a.profile = core.ProfileOriginal
	case '2':
		a.profile = core.ProfileBalanced
	case '3':
		a.profile = core.ProfileCompact
	case 'o':
		a.editing, a.editBuf, a.err = true, a.plan.Output, ""
	case 'p':
		a.openPreview()
	case '?':
		a.openDiagnostics()
	}
	return false
}

// keyEditOutput runs the inline editor on the OUTPUT row. The path is only
// checked, never created, until the conversion starts.
func (a *App) keyEditOutput(ev *tcell.EventKey) {
	switch ev.Key() {
	case tcell.KeyEnter:
		dir := expandHome(strings.TrimSpace(a.editBuf))
		if st := core.CheckOutput(dir); !st.OK() {
			a.err = st.Err.Error()
			return
		}
		a.plan.Output, a.editing, a.err = dir, false, ""
	case tcell.KeyEscape:
		a.editing, a.err = false, ""
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if r := []rune(a.editBuf); len(r) > 0 {
			a.editBuf = string(r[:len(r)-1])
		}
	case tcell.KeyCtrlU:
		a.editBuf = ""
	case tcell.KeyCtrlW:
		a.editBuf = dropLastSegment(a.editBuf)
	case tcell.KeyTab:
		a.editBuf = completePath(a.editBuf)
	case tcell.KeyRune:
		a.editBuf += string(ev.Rune())
	}
}

// keyConflict answers the "these files are already there" question. The four
// answers are the whole decision: nothing is overwritten by default, and
// cancelling leaves everything as it was.
func (a *App) keyConflict(ctx context.Context, ev *tcell.EventKey) {
	if ev.Key() == tcell.KeyEscape {
		a.conflicts = nil
		return
	}
	switch ev.Rune() {
	case 'r':
		a.conflicts = nil
		a.startConversion(ctx, core.ConflictReplace)
	case 'k':
		a.conflicts = nil
		a.startConversion(ctx, core.ConflictRename)
	case 's':
		a.conflicts = nil
		a.startConversion(ctx, core.ConflictSkip)
	case 'q':
		a.conflicts = nil
	}
}

func (a *App) loadPlan(ctx context.Context, src string) {
	plan, err := core.Scan(ctx, src)
	if err != nil {
		a.err = err.Error()
		a.state = stateBrowse
		return
	}
	a.plan, a.source, a.err = plan, src, ""
	a.volI, a.pageI, a.focus = 0, 0, 0
	a.editing, a.conflicts = false, nil
	a.state = statePlan
}

// reloadPlan rescans the source, so a second conversion sees the folder as it
// is now — pages added, PDFs deleted — rather than as it was when it was first
// opened.
func (a *App) reloadPlan(ctx context.Context) {
	if a.source == "" {
		a.state = statePlan
		return
	}
	output, selected := a.plan.Output, map[string]bool{}
	for _, v := range a.plan.Volumes {
		selected[v.Name] = v.Selected
	}
	volI := a.volI

	a.loadPlan(ctx, a.source)
	if a.plan == nil {
		return
	}
	// A rescan must not quietly undo the choices already made on this screen.
	a.plan.Output = output
	for i := range a.plan.Volumes {
		if was, ok := selected[a.plan.Volumes[i].Name]; ok {
			a.plan.Volumes[i].Selected = was
		}
	}
	a.volI = clamp(volI, 0, len(a.plan.Volumes)-1)
}

// convertOrAsk starts the conversion, first asking about any output files that
// are already there.
func (a *App) convertOrAsk(ctx context.Context) {
	if a.plan == nil || len(a.plan.Selected()) == 0 {
		a.err = "no volumes selected — press space to pick one"
		return
	}
	if st := core.CheckOutput(a.plan.Output); !st.OK() {
		a.err = st.Err.Error() + " — press o to choose another folder"
		return
	}
	if existing := a.plan.Conflicts(a.profile); len(existing) > 0 {
		a.conflicts = existing
		return
	}
	a.startConversion(ctx, core.ConflictSkip)
}

func (a *App) startConversion(ctx context.Context, onConflict core.Conflict) {
	cctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.state = stateConverting
	a.progress = core.Progress{}
	a.err = ""

	a.startQueue()
	plan, profile := a.plan, a.profile
	go func() {
		res, err := core.Convert(cctx, plan, core.Options{
			Profile:    profile,
			OnConflict: onConflict,
			Progress: func(p core.Progress) {
				// Handing the value to the event loop rather than writing
				// the field keeps App single-threaded.
				_ = a.screen.PostEvent(&progressEvent{p: p})
			},
			OnVolume: func(name string, skip *core.Skipped) {
				// Not lossy: a dropped one leaves a volume shown as still
				// being written long after it has been.
				post(a.screen, &volumeEvent{name: name, skip: skip})
			},
		})
		cancel()
		post(a.screen, &doneEvent{res: res, err: err})
	}()
}

// expandHome turns a leading ~ into the home directory, which is how a path
// gets typed in a terminal.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

func dropLastSegment(path string) string {
	trimmed := strings.TrimRight(path, string(filepath.Separator))
	if i := strings.LastIndexByte(trimmed, filepath.Separator); i >= 0 {
		return trimmed[:i+1]
	}
	return ""
}

// completePath extends a typed path as far as the existing folders allow,
// which is how an existing output folder gets chosen without leaving the
// screen or typing it out in full.
func completePath(path string) string {
	expanded := expandHome(path)
	dir, prefix := filepath.Dir(expanded), filepath.Base(expanded)
	if expanded == "" || strings.HasSuffix(expanded, string(filepath.Separator)) {
		dir, prefix = strings.TrimSuffix(expanded, string(filepath.Separator)), ""
		if dir == "" {
			dir = "."
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return path
	}
	var matches []string
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if prefix == "" && strings.HasPrefix(e.Name(), ".") {
			continue // hidden folders only show up once they are asked for
		}
		matches = append(matches, e.Name())
	}
	if len(matches) == 0 {
		return path
	}
	common := matches[0]
	for _, m := range matches[1:] {
		for !strings.HasPrefix(m, common) {
			common = common[:len(common)-1]
		}
	}
	out := filepath.Join(dir, common)
	if len(matches) == 1 {
		out += string(filepath.Separator)
	}
	return out
}

// openOutputFolder asks the desktop to show the result. It is best-effort:
// there is no portable way to do this and failing is not worth an error.
func (a *App) openOutputFolder() {
	if a.plan == nil {
		return
	}
	_ = execCmd("xdg-open", a.plan.Output)
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
