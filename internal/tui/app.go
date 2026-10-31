// Package tui is manga2pdf's terminal interface. Like the CLI it only drives
// internal/core; no conversion logic lives here.
package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
)

type state int

const (
	stateBrowse state = iota
	statePlan
	stateConverting
	stateDone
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

	thumbs *thumbCache
	frame  int
	err    string

	needsDraw atomic.Bool
}

type browseEntry struct {
	name  string
	path  string
	isDir bool
	isCBZ bool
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

// Posted when a conversion finishes.
type doneEvent struct {
	tcell.EventTime
	res *core.Result
	err error
}

// Run starts the interface on the real terminal. source may be empty, in which
// case it opens on the file browser.
func Run(ctx context.Context, source string) error {
	screen, err := tcell.NewScreen()
	if err != nil {
		return fmt.Errorf("cannot start the terminal interface: %w", err)
	}
	if err := screen.Init(); err != nil {
		return fmt.Errorf("cannot initialise the terminal: %w", err)
	}
	defer screen.Fini()
	screen.EnableMouse()
	return RunWith(ctx, screen, source)
}

// RunWith drives the interface on a screen the caller supplies, which is how
// the tests exercise it without a terminal.
func RunWith(ctx context.Context, screen tcell.Screen, source string) error {
	screen.SetStyle(stBase)

	a := &App{screen: screen, profile: core.ProfileOriginal}
	a.thumbs = newThumbCache(func() { a.requestDraw() })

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
		_ = screen.PostEvent(&quitEvent{})
	}()

	a.draw()
	for {
		ev := screen.PollEvent()
		if ev == nil {
			return nil
		}
		switch ev := ev.(type) {
		case *tcell.EventResize:
			screen.Sync()
		case *quitEvent:
			return nil
		case *redrawEvent:
			// fall through to draw
		case *tickEvent:
			a.frame++
			if a.state != stateConverting && a.state != stateDone {
				continue // nothing is animating; skip the repaint
			}
		case *progressEvent:
			a.progress = ev.p
		case *doneEvent:
			a.result, a.convErr = ev.res, ev.err
			a.state = stateDone
		case *tcell.EventKey:
			a.err = ""
			if quit := a.onKey(ctx, ev); quit {
				return nil
			}
		}
		a.draw()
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
		return true
	}

	switch a.state {
	case stateBrowse:
		return a.keyBrowse(ctx, ev)
	case statePlan:
		return a.keyPlan(ctx, ev)
	case stateConverting:
		if ev.Key() == tcell.KeyEscape && a.cancel != nil {
			a.cancel()
		}
	case stateDone:
		switch ev.Rune() {
		case 'q':
			return true
		case 'n':
			a.result, a.convErr = nil, nil
			a.reloadPlan(ctx)
		case 'o':
			a.openOutputFolder()
		}
		if ev.Key() == tcell.KeyEscape {
			a.result, a.convErr = nil, nil
			a.reloadPlan(ctx)
		}
	}
	return false
}

func (a *App) keyBrowse(ctx context.Context, ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyUp:
		a.browseI = clamp(a.browseI-1, 0, len(a.entries)-1)
	case tcell.KeyDown:
		a.browseI = clamp(a.browseI+1, 0, len(a.entries)-1)
	case tcell.KeyLeft:
		a.openDir(filepath.Dir(a.cwd))
	case tcell.KeyRight, tcell.KeyEnter:
		if a.browseI < len(a.entries) {
			e := a.entries[a.browseI]
			if e.isDir && ev.Key() == tcell.KeyRight {
				a.openDir(e.path)
			} else {
				a.loadPlan(ctx, e.path)
			}
		}
	case tcell.KeyEscape:
		return true
	}
	switch ev.Rune() {
	case 'q':
		return true
	case '~':
		home, _ := os.UserHomeDir()
		a.openDir(home)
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
	switch ev.Key() {
	case tcell.KeyUp:
		if a.focus == 0 {
			a.volI = clamp(a.volI-1, 0, len(a.plan.Volumes)-1)
			a.pageI = 0
		}
	case tcell.KeyDown:
		if a.focus == 0 {
			a.volI = clamp(a.volI+1, 0, len(a.plan.Volumes)-1)
			a.pageI = 0
		}
	case tcell.KeyRight:
		a.focus = 1
	case tcell.KeyLeft:
		if a.focus == 1 {
			a.focus = 0
		} else {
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

func (a *App) openDir(dir string) {
	if dir == "" {
		dir = "."
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		a.err = err.Error()
		return
	}
	a.cwd, a.err, a.browseI = dir, "", 0
	a.entries = a.entries[:0]
	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(it.Name()))
		isCBZ := ext == ".cbz" || ext == ".zip"
		if !it.IsDir() && !isCBZ {
			continue
		}
		a.entries = append(a.entries, browseEntry{
			name: it.Name(), path: filepath.Join(dir, it.Name()),
			isDir: it.IsDir(), isCBZ: isCBZ,
		})
	}
	sort.Slice(a.entries, func(i, j int) bool {
		if a.entries[i].isDir != a.entries[j].isDir {
			return a.entries[i].isDir
		}
		return core.NaturalLess(a.entries[i].name, a.entries[j].name)
	})
	a.state = stateBrowse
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
		})
		cancel()
		_ = a.screen.PostEvent(&doneEvent{res: res, err: err})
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
