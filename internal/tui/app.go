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
	volI    int
	pageI   int
	profile core.Profile
	focus   int // 0 = volumes, 1 = pages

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

	a.draw()
	for {
		ev := screen.PollEvent()
		if ev == nil {
			return nil
		}
		switch ev := ev.(type) {
		case *tcell.EventResize:
			screen.Sync()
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
			a.state = statePlan
		case 'o':
			a.openOutputFolder()
		}
		if ev.Key() == tcell.KeyEscape {
			a.state = statePlan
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
		a.startConversion(ctx)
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
	}
	return false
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
	a.plan, a.err = plan, ""
	a.volI, a.pageI, a.focus = 0, 0, 0
	a.state = statePlan
}

func (a *App) startConversion(ctx context.Context) {
	if a.plan == nil || len(a.plan.Selected()) == 0 {
		a.err = "no volumes selected"
		return
	}
	cctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.state = stateConverting
	a.progress = core.Progress{}
	a.err = ""

	plan, profile := a.plan, a.profile
	go func() {
		res, err := core.Convert(cctx, plan, core.Options{
			Profile: profile,
			Force:   false,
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
