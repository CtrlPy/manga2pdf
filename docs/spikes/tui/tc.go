// Prototype: raw tcell/v2 — manga2pdf-style two-pane animated TUI.
//
// Exercises: custom two-pane layout + reflow, frame animation on a timer with
// non-blocking input, custom-drawn progress bar, per-cell truecolor,
// raw escape passthrough (APC/DCS) via Screen.Tty() + LockRegion.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
)

// ---------- shared art / palette (duplicated per prototype module) ----------

const (
	spriteW = 20 // pixels wide
	spriteH = 10 // pixels tall (rendered as 5 cell rows of half-blocks)
	frames  = 8
)

// palette: original "manga ink + neon" ramp, truecolor.
var palette = [8]tcell.Color{
	tcell.NewRGBColor(0x0b, 0x0d, 0x17), // 0 void
	tcell.NewRGBColor(0x1b, 0x1f, 0x33), // 1 shadow
	tcell.NewRGBColor(0x3a, 0x2f, 0x5c), // 2 plum
	tcell.NewRGBColor(0x7b, 0x3f, 0x9e), // 3 violet
	tcell.NewRGBColor(0xd9, 0x4f, 0x8a), // 4 magenta
	tcell.NewRGBColor(0xff, 0x8c, 0x42), // 5 orange
	tcell.NewRGBColor(0xf7, 0xe3, 0x9a), // 6 cream
	tcell.NewRGBColor(0xff, 0xff, 0xff), // 7 ink-white
}

// sprite returns palette index for pixel (x,y) of animation frame f.
// A procedural "page-turn mascot": a blob with an orbiting highlight.
func spritePix(f, x, y int) int {
	cx, cy := 9.5, 4.5
	dx := (float64(x) - cx) / 9.5
	dy := (float64(y) - cy) / 4.5
	// breathing radius
	r := 0.72 + 0.14*sin(float64(f)/frames*6.2831853)
	d := dx*dx + dy*dy
	if d > r*r {
		return 0
	}
	// orbiting highlight
	ang := float64(f) / frames * 6.2831853
	hx := cx + 5.5*cos(ang)
	hy := cy + 2.4*sin(ang)
	hd := ((float64(x)-hx)*(float64(x)-hx))/9 + ((float64(y)-hy)*(float64(y)-hy))/2.5
	if hd < 1 {
		return 7
	}
	if hd < 2.2 {
		return 6
	}
	v := 5 - int(d/(r*r)*4.0)
	if v < 1 {
		v = 1
	}
	if v > 5 {
		v = 5
	}
	return v
}

func sin(x float64) float64 { return mathSin(x) }
func cos(x float64) float64 { return mathSin(x + 1.5707963267948966) }

// tiny sin so all three prototypes do identical float work
func mathSin(x float64) float64 {
	const twoPi = 6.283185307179586
	for x > twoPi {
		x -= twoPi
	}
	for x < 0 {
		x += twoPi
	}
	// Bhaskara-ish via Taylor, 5 terms
	x2 := x - 3.141592653589793
	sign := -1.0
	t := x2
	res := t
	for i := 1; i < 6; i++ {
		t *= x2 * x2 / float64((2*i)*(2*i+1))
		res += sign * t
		sign = -sign
	}
	return res
}

var volumes = []string{
	"Omoide Emanon v01", "Omoide Emanon v02", "Omoide Emanon v03",
	"Blame! Master Ed. 01", "Blame! Master Ed. 02", "Blame! Master Ed. 03",
	"Vinland Saga v12", "Vinland Saga v13", "Vinland Saga v14",
	"Berserk Deluxe 07", "Berserk Deluxe 08", "20th Century Boys 11",
	"Pluto v05", "Monster Perfect 03", "Dorohedoro v15",
	"Houseki no Kuni 09", "Girls' Last Tour 04", "Yokohama Kaidashi 07",
	"Akira v03", "Nausicaa v04", "Oyasumi Punpun 09", "Goodnight Punpun 10",
	"Solanin", "A Silent Voice v03",
}

// ---------- counting tty wrapper (byte accounting, identical for tview) ----------

type countTty struct {
	tcell.Tty
	n *int64
}

func (c countTty) Write(p []byte) (int, error) {
	n, err := c.Tty.Write(p)
	atomic.AddInt64(c.n, int64(n))
	return n, err
}

// ---------- main ----------

type stats struct {
	Framework   string  `json:"framework"`
	Frames      int64   `json:"frames_painted"`
	DurationSec float64 `json:"duration_sec"`
	FPS         float64 `json:"fps"`
	BytesOut    int64   `json:"bytes_out"`
	BytesFrame  float64 `json:"bytes_per_frame"`
	ComposeNs   float64 `json:"mean_compose_ns"`
	PaintNs     float64 `json:"mean_paint_ns"`
	KeyLatNs    []int64 `json:"key_recv_unixnano"`
	Resizes     int     `json:"resizes"`
	LastSize    string  `json:"last_size"`
	MaxRSSKB    int64   `json:"max_rss_kb"`
	CPUSec      float64 `json:"cpu_sec"`
}

func main() {
	var (
		dur     = flag.Duration("dur", 0, "auto-exit after this duration (0 = interactive)")
		fps     = flag.Int("fps", 60, "target animation fps; 0 = uncapped")
		statsTo = flag.String("stats", "", "write JSON stats here on exit")
		rawOn   = flag.Bool("raw", false, "emit raw APC/DCS passthrough into a locked region")
		snapTo  = flag.String("snap", "", "write a text snapshot of the final screen here")
	)
	flag.Parse()

	var bytesOut int64
	devTty, err := tcell.NewDevTty()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tty:", err)
		os.Exit(1)
	}
	scr, err := tcell.NewTerminfoScreenFromTty(countTty{devTty, &bytesOut})
	if err != nil {
		fmt.Fprintln(os.Stderr, "screen:", err)
		os.Exit(1)
	}
	if err := scr.Init(); err != nil {
		fmt.Fprintln(os.Stderr, "init:", err)
		os.Exit(1)
	}

	st := stats{Framework: "tcell"}
	m := &model{scr: scr, rawOn: *rawOn}
	m.w, m.h = scr.Size()

	// Event pump on its own goroutine: input never blocks the animation loop.
	evCh := make(chan tcell.Event, 128)
	quitCh := make(chan struct{})
	go scr.ChannelEvents(evCh, quitCh)

	var tick <-chan time.Time
	if *fps > 0 {
		t := time.NewTicker(time.Second / time.Duration(*fps))
		defer t.Stop()
		tick = t.C
	} else {
		c := make(chan time.Time, 1)
		c <- time.Now()
		tick = c
		go func() {
			for {
				select {
				case c <- time.Now():
				case <-quitCh:
					return
				}
			}
		}()
	}

	var deadline <-chan time.Time
	if *dur > 0 {
		deadline = time.After(*dur)
	}

	start := time.Now()
	var composeNs, paintNs int64
	running := true
	for running {
		select {
		case ev := <-evCh:
			switch e := ev.(type) {
			case *tcell.EventKey:
				st.KeyLatNs = append(st.KeyLatNs, time.Now().UnixNano())
				switch {
				case e.Key() == tcell.KeyCtrlC, e.Rune() == 'q':
					running = false
				case e.Rune() == 'j':
					m.sel = (m.sel + 1) % len(volumes)
				case e.Rune() == 'k':
					m.sel = (m.sel - 1 + len(volumes)) % len(volumes)
				case e.Rune() == ' ':
					m.converting = !m.converting
				case e.Rune() == 'g':
					m.rawOn = !m.rawOn
					m.rawDrawn = false
				}
			case *tcell.EventResize:
				st.Resizes++
				m.w, m.h = e.Size()
				if m.rawDrawn {
					r := m.rawRect
					scr.LockRegion(r[0], r[1], r[2], r[3], false)
				}
				m.rawDrawn = false
				scr.Sync() // full repaint on resize
			}
		case <-tick:
			t0 := time.Now()
			m.frame++
			if m.converting {
				m.progress += 0.004
				if m.progress > 1 {
					m.progress = 0
				}
			}
			m.compose()
			t1 := time.Now()
			scr.Show()
			t2 := time.Now()
			composeNs += t1.Sub(t0).Nanoseconds()
			paintNs += t2.Sub(t1).Nanoseconds()
			st.Frames++
		case <-deadline:
			running = false
		}
	}
	elapsed := time.Since(start)

	if *snapTo != "" {
		writeSnapshot(scr, *snapTo)
	}
	close(quitCh)
	scr.Fini()

	st.DurationSec = elapsed.Seconds()
	if st.Frames > 0 {
		st.FPS = float64(st.Frames) / elapsed.Seconds()
		st.ComposeNs = float64(composeNs) / float64(st.Frames)
		st.PaintNs = float64(paintNs) / float64(st.Frames)
		st.BytesFrame = float64(atomic.LoadInt64(&bytesOut)) / float64(st.Frames)
	}
	st.BytesOut = atomic.LoadInt64(&bytesOut)
	st.LastSize = fmt.Sprintf("%dx%d", m.w, m.h)
	fillRusage(&st)
	if *statsTo != "" {
		b, _ := json.MarshalIndent(st, "", "  ")
		_ = os.WriteFile(*statsTo, b, 0o644)
	}
}

func writeSnapshot(scr tcell.Screen, path string) {
	w, h := scr.Size()
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pr, comb, _, _ := scr.GetContent(x, y)
			io.WriteString(f, string(pr))
			for _, c := range comb {
				io.WriteString(f, string(c))
			}
		}
		io.WriteString(f, "\n")
	}
}

// ---------- model / rendering ----------

type model struct {
	scr        tcell.Screen
	w, h       int
	frame      int
	sel        int
	progress   float64
	converting bool
	rawOn      bool
	rawDrawn   bool
	rawRect    [4]int
}

func (m *model) compose() {
	scr := m.scr
	w, h := m.w, m.h
	if w < 20 || h < 10 {
		return
	}
	bg := tcell.StyleDefault.Background(palette[0]).Foreground(palette[6])
	// clear only what we own (avoids touching locked raw region)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			scr.SetContent(x, y, ' ', nil, bg)
		}
	}
	m.drawHeader(0)
	leftW := 34
	if leftW > w/2 {
		leftW = w / 2
	}
	bodyY, bodyH := 4, h-5
	m.drawList(0, bodyY, leftW, bodyH)
	m.drawPreview(leftW, bodyY, w-leftW, bodyH)
	m.drawFooter(h - 1)
}

func (m *model) drawHeader(y int) {
	// pixel-art wordmark: per-cell truecolor gradient over half-blocks
	title := "M A N G A 2 P D F"
	for row := 0; row < 3; row++ {
		for x := 0; x < m.w; x++ {
			t := float64(x)/float64(m.w) + float64(m.frame)*0.01
			idx := int((sin(t*6.283)*0.5+0.5)*3) + 1
			c := palette[idx]
			ch := ' '
			if row == 1 {
				tx := (m.w - len(title)) / 2
				if x >= tx && x-tx < len(title) {
					ch = rune(title[x-tx])
				}
			}
			stl := tcell.StyleDefault.Background(c).Foreground(palette[7]).Bold(true)
			m.scr.SetContent(x, y+row, ch, nil, stl)
		}
	}
	for x := 0; x < m.w; x++ {
		g := uint8(40 + 160*float64(x)/float64(m.w))
		stl := tcell.StyleDefault.Foreground(tcell.NewRGBColor(int32(g), 40, int32(200-g)))
		m.scr.SetContent(x, y+3, '▀', nil, stl)
	}
}

func (m *model) drawList(x0, y0, w, h int) {
	box(m.scr, x0, y0, w, h, palette[3], "VOLUMES")
	rows := h - 2
	top := 0
	if m.sel >= rows {
		top = m.sel - rows + 1
	}
	for i := 0; i < rows && top+i < len(volumes); i++ {
		name := volumes[top+i]
		y := y0 + 1 + i
		selected := top+i == m.sel
		stl := tcell.StyleDefault.Background(palette[0]).Foreground(palette[6])
		if selected {
			stl = tcell.StyleDefault.Background(palette[4]).Foreground(palette[0]).Bold(true)
		}
		line := fmt.Sprintf(" %-*s", w-3, trunc(name, w-3))
		for j, r := range line {
			if x0+1+j >= x0+w-1 {
				break
			}
			m.scr.SetContent(x0+1+j, y, r, nil, stl)
		}
	}
}

func (m *model) drawPreview(x0, y0, w, h int) {
	box(m.scr, x0, y0, w, h, palette[5], "PREVIEW")
	if w < 24 || h < 10 {
		return
	}
	// mascot: 20x10 pixels as 20x5 half-block cells, per-cell fg+bg truecolor
	sx := x0 + (w-spriteW)/2
	sy := y0 + 2
	f := m.frame % frames
	for cy := 0; cy < spriteH/2; cy++ {
		for cx := 0; cx < spriteW; cx++ {
			top := palette[spritePix(f, cx, cy*2)]
			bot := palette[spritePix(f, cx, cy*2+1)]
			stl := tcell.StyleDefault.Foreground(top).Background(bot)
			m.scr.SetContent(sx+cx, sy+cy, '▀', nil, stl)
		}
	}
	// custom progress bar: fractional eighth-blocks + per-cell gradient
	by := sy + spriteH/2 + 2
	bw := w - 8
	if bw > 0 && by < y0+h-3 {
		m.drawProgress(x0+4, by, bw, m.progress)
	}
	// sparkline of synthetic throughput
	sy2 := by + 2
	if sy2 < y0+h-1 {
		ramp := []rune("▁▂▃▄▅▆▇█")
		for i := 0; i < bw && i < w-8; i++ {
			v := (sin(float64(m.frame)*0.07+float64(i)*0.3)*0.5 + 0.5)
			r := ramp[int(v*7.99)]
			c := tcell.NewRGBColor(int32(100+120*v), int32(60+150*(1-v)), 220)
			m.scr.SetContent(x0+4+i, sy2, r, nil, tcell.StyleDefault.Foreground(c).Background(palette[0]))
		}
	}
	// raw graphics passthrough region
	if m.rawOn {
		m.punchRaw(x0+4, sy2+2, 16, 4)
	}
}

func (m *model) drawProgress(x, y, w int, p float64) {
	eighths := []rune(" ▏▎▍▌▋▊▉█")
	filled := p * float64(w)
	for i := 0; i < w; i++ {
		frac := filled - float64(i)
		var r rune
		switch {
		case frac >= 1:
			r = '█'
		case frac <= 0:
			r = ' '
		default:
			r = eighths[int(frac*8)]
		}
		t := float64(i) / float64(w)
		c := tcell.NewRGBColor(int32(0xd9+int(0x26*t)), int32(0x4f+int(0x3d*t)), int32(0x8a-int(0x48*t)))
		m.scr.SetContent(x+i, y, r, nil,
			tcell.StyleDefault.Foreground(c).Background(palette[1]))
	}
	label := fmt.Sprintf(" %3.0f%% ", p*100)
	lx := x + w/2 - len(label)/2
	for i, r := range label {
		m.scr.SetContent(lx+i, y, r, nil,
			tcell.StyleDefault.Foreground(palette[7]).Background(palette[2]).Bold(true))
	}
}

// punchRaw writes a real escape sequence straight at the tty and locks the
// cells so tcell will not repaint over it.
func (m *model) punchRaw(x, y, w, h int) {
	if m.rawDrawn {
		return
	}
	tty, ok := m.scr.Tty()
	if !ok {
		return
	}
	// move cursor to region, emit APC (kitty graphics) + DCS (sixel) markers
	fmt.Fprintf(tty, "\x1b[%d;%dH", y+1, x+1)
	// kitty graphics: 1x1 RGB pixel, direct transmission
	io.WriteString(tty, "\x1b_Ga=T,f=24,s=1,v=1,c=16,r=4;////\x1b\\")
	// sixel marker (DCS), harmless if unsupported
	io.WriteString(tty, "\x1bPq#0;2;100;20;60#0~~@@vv@@~~$-\x1b\\")
	m.scr.LockRegion(x, y, w, h, true)
	m.rawRect = [4]int{x, y, w, h}
	m.rawDrawn = true
}

func box(scr tcell.Screen, x, y, w, h int, col tcell.Color, title string) {
	if w < 2 || h < 2 {
		return
	}
	stl := tcell.StyleDefault.Foreground(col).Background(palette[0])
	for i := 1; i < w-1; i++ {
		scr.SetContent(x+i, y, '─', nil, stl)
		scr.SetContent(x+i, y+h-1, '─', nil, stl)
	}
	for j := 1; j < h-1; j++ {
		scr.SetContent(x, y+j, '│', nil, stl)
		scr.SetContent(x+w-1, y+j, '│', nil, stl)
	}
	scr.SetContent(x, y, '╭', nil, stl)
	scr.SetContent(x+w-1, y, '╮', nil, stl)
	scr.SetContent(x, y+h-1, '╰', nil, stl)
	scr.SetContent(x+w-1, y+h-1, '╯', nil, stl)
	ts := tcell.StyleDefault.Foreground(palette[7]).Background(palette[0]).Bold(true)
	for i, r := range " " + title + " " {
		if 2+i < w-1 {
			scr.SetContent(x+2+i, y, r, nil, ts)
		}
	}
}

func (m *model) drawFooter(y int) {
	s := fmt.Sprintf(" j/k move · space convert · g graphics · q quit   frame %d   %dx%d ",
		m.frame, m.w, m.h)
	stl := tcell.StyleDefault.Background(palette[2]).Foreground(palette[6])
	for x := 0; x < m.w; x++ {
		r := ' '
		if x < len(s) {
			r = rune(s[x])
		}
		m.scr.SetContent(x, y, r, nil, stl)
	}
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n < 1 {
		return ""
	}
	return s[:n-1] + "…"
}
