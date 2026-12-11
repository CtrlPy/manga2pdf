package tui

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/CtrlPy/manga2pdf/internal/tui/termimg"
	"github.com/gdamore/tcell/v2"
)

// What this terminal turned out to be, and what was decided from it.
//
// The preview says in one line how it is drawing a page. This says why — what
// was asked, what came back, and which rule turned that into a choice. A
// preview that silently picks the wrong renderer is otherwise a bug report
// nobody can write: the reader can see that it looks wrong and has no way to
// say anything more than that.

// diagLine is one row of the report.
type diagLine struct {
	// label is the left-hand column; indented lines leave it empty.
	label string
	text  string
	st    tcell.Style
	// heading marks a section break, which is drawn and never scrolled past
	// silently.
	heading bool
}

func (a *App) diagnostics() []diagLine {
	c := a.caps
	var out []diagLine
	add := func(label, text string, st tcell.Style) {
		out = append(out, diagLine{label: label, text: text, st: st})
	}
	head := func(s string) { out = append(out, diagLine{text: s, heading: true}) }

	head("RENDERER")
	mark, mst := "✓ ", stOK
	if a.proto == termimg.Cells {
		mark, mst = "· ", stDim
	}
	chosen := mark + rendererName(a.proto)
	if a.autoTier {
		chosen += "   (chosen automatically)"
	} else {
		chosen += "   (chosen by hand)"
	}
	add("in use", chosen, mst)

	names := make([]string, 0, 4)
	for _, p := range c.Available() {
		names = append(names, rendererName(p))
	}
	add("available", strings.Join(names, " · "), stBase)
	add("", "t cycles through them on the preview screen", stFaint)
	if a.lastFallback != "" {
		add("fell back", a.lastFallback, stWarn)
	}

	head("TERMINAL")
	// What it calls itself, which is better evidence than TERM: that names
	// the terminfo entry, not the program.
	term := c.Name
	if term == "" {
		term = os.Getenv("TERM") + "   (from TERM — it would not say its name)"
	}
	if strings.TrimSpace(term) == "" {
		term = "not saying"
	}
	add("is", term, stBase)
	cw, ch := c.Cell()
	from := c.CellSource
	if from == "" {
		from = "assumed — the terminal would not say"
	}
	add("cell", fmt.Sprintf("%d×%d px   from %s", cw, ch, from), stBase)
	colour := "truecolor"
	if !c.TrueColor {
		colour = "not declared — COLORTERM is unset"
	}
	add("colour", colour, stBase)
	add("window", a.windowNote(), stBase)

	add("kitty graphics", yesNo(c.Kitty), markStyle(c.Kitty))
	add("iTerm2 images", yesNo(c.ITerm2), markStyle(c.ITerm2))
	add("sixel", yesNo(c.Sixel), markStyle(c.Sixel))

	if c.InTmux {
		head("TMUX")
		add("outer terminal", orUnknown(c.TmuxOuter), stBase)
		add("its features", orUnknown(c.TmuxFeatures), stBase)
		add("tmux sixel", yesNo(c.TmuxSixel), markStyle(c.TmuxSixel))
		add("passthrough", yesNo(c.TmuxPassthrough), markStyle(c.TmuxPassthrough))
		add("", "inside tmux the pixel protocols smear on redraw, so only sixel is used", stFaint)
	}

	head("CONVERSION")
	add("cpus", fmt.Sprintf("%d", runtime.NumCPU()), stBase)
	add("workers", fmt.Sprintf("%d pages encoded at once", core.Workers()), stBase)
	if room := core.Headroom(); room > 0 {
		add("headroom", humanBytes(room)+" the machine says it can spare", stBase)
	} else {
		add("headroom", "not reported on this system — nothing is constrained", stDim)
	}
	if limit := core.MemoryLimit(); limit > 0 {
		add("soft limit", humanBytes(limit)+" — the collector works harder past this", stBase)
	} else {
		add("soft limit", "none — GOMEMLIMIT is set, or the system does not say", stDim)
	}

	head("WHAT THE TERMINAL ANSWERED")
	if c.Raw == "" {
		add("", "nothing — no tty, or it was not asked", stDim)
	} else {
		add("", c.Raw, stDim)
	}

	head("HOW THAT WAS DECIDED")
	if len(c.Why) == 0 {
		add("", "nothing was asked: there is no terminal to ask", stDim)
	}
	for _, why := range c.Why {
		add("", "· "+why, stDim)
	}
	return out
}

func (a *App) windowNote() string {
	w, h := a.screen.Size()
	note := fmt.Sprintf("%d × %d cells", w, h)
	if tty, ok := a.screen.Tty(); ok {
		if ws, err := tty.WindowSize(); err == nil && ws.PixelWidth > 0 {
			note += fmt.Sprintf("   %d × %d px", ws.PixelWidth, ws.PixelHeight)
		}
	}
	return note
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func markStyle(b bool) tcell.Style {
	if b {
		return stOK
	}
	return stFaint
}

func orUnknown(s string) string {
	if s == "" {
		return "not reported"
	}
	return s
}

func (a *App) drawDiagnostics(w, h int) {
	lines := a.diagnostics()

	x := a.tag(1, 4, w, colViolet, "TERMINAL")
	a.text(x, 4, w-cols(version)-4, stBase,
		fitRight("what this one can do, and what was decided from it", w-cols(version)-6-x))
	a.text(w-cols(version)-2, 4, w, stDim, version)
	a.hline(5, w)

	top, bottom := 6, h-2
	rows := bottom - top
	if rows < 1 {
		return
	}
	a.diagI = clamp(a.diagI, 0, max(len(lines)-rows, 0))

	// The label column is as wide as the labels, so the values line up and
	// the longest of them still has room.
	labelW := 0
	for _, l := range lines {
		if c := cols(l.label); c > labelW {
			labelW = c
		}
	}
	if labelW > w/3 {
		labelW = w / 3
	}

	y := top
	for i := a.diagI; i < len(lines) && y < bottom; i++ {
		l := lines[i]
		if l.heading {
			if y > top {
				y++ // a blank line before a section, when there is one to have
				if y >= bottom {
					break
				}
			}
			a.text(2, y, w, stHeading, fitRight(l.text, w-4))
			y++
			continue
		}
		if l.label != "" {
			a.text(2, y, 2+labelW, stFaint, fitRight(l.label, labelW))
		}
		a.text(2+labelW+2, y, w, l.st, fitRight(l.text, w-labelW-6))
		y++
	}

	if len(lines) > rows {
		note := fmt.Sprintf("%d of %d lines", min(a.diagI+rows, len(lines)), len(lines))
		a.text(w-cols(note)-2, bottom-1, w, stFaint, note)
	}
	a.keybar(h-1, w, []string{"↑↓ scroll", "esc back", "q quit"})
}

func (a *App) keyDiagnostics(ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyUp:
		a.diagI--
	case tcell.KeyDown:
		a.diagI++
	case tcell.KeyPgUp:
		a.diagI -= 10
	case tcell.KeyPgDn:
		a.diagI += 10
	case tcell.KeyEscape:
		a.state = a.diagFrom
	}
	switch ev.Rune() {
	case 'q':
		return true
	case '?':
		a.state = a.diagFrom
	}
	if a.diagI < 0 {
		a.diagI = 0
	}
	return false
}

// openDiagnostics remembers where it was opened from, so escape goes back
// there rather than somewhere arbitrary.
func (a *App) openDiagnostics() {
	a.diagFrom, a.diagI = a.state, 0
	a.state = stateDiagnostics
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
