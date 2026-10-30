// Prototype: Bubble Tea v2 + lipgloss v2 — manga2pdf-style two-pane animated TUI.
//
// Three render modes, selected with -mode:
//
//	lipgloss  per-cell lipgloss Style.Render (the idiomatic path)
//	sgr       hand-written SGR escape strings (the fast path)
//	canvas    lipgloss.Canvas + uv.Cell SetCell (the cell-addressed path)
//
// Raw escape passthrough is embedded straight into the View content and relies
// on ultraviolet's APC/DCS cell passthrough.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image/color"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/progress"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

const (
	spriteW = 20
	spriteH = 10
	frames  = 8
)

type rgb struct{ r, g, b uint8 }

func (c rgb) RGBA() (uint32, uint32, uint32, uint32) {
	return uint32(c.r) * 257, uint32(c.g) * 257, uint32(c.b) * 257, 0xffff
}

var palette = [8]rgb{
	{0x0b, 0x0d, 0x17}, {0x1b, 0x1f, 0x33}, {0x3a, 0x2f, 0x5c}, {0x7b, 0x3f, 0x9e},
	{0xd9, 0x4f, 0x8a}, {0xff, 0x8c, 0x42}, {0xf7, 0xe3, 0x9a}, {0xff, 0xff, 0xff},
}

func spritePix(f, x, y int) int {
	cx, cy := 9.5, 4.5
	dx := (float64(x) - cx) / 9.5
	dy := (float64(y) - cy) / 4.5
	r := 0.72 + 0.14*sin(float64(f)/frames*6.2831853)
	d := dx*dx + dy*dy
	if d > r*r {
		return 0
	}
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

func mathSin(x float64) float64 {
	const twoPi = 6.283185307179586
	for x > twoPi {
		x -= twoPi
	}
	for x < 0 {
		x += twoPi
	}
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

// ---------- counting writer ----------

type countWriter struct {
	w *os.File
	n *int64
}

func (c countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	atomic.AddInt64(c.n, int64(n))
	return n, err
}

// satisfy charmbracelet/x/term.File so Bubble Tea still sees a real TTY
func (c countWriter) Read(p []byte) (int, error) { return c.w.Read(p) }
func (c countWriter) Close() error               { return nil }
func (c countWriter) Fd() uintptr                { return c.w.Fd() }

type stats struct {
	Framework   string  `json:"framework"`
	Mode        string  `json:"mode"`
	Frames      int64   `json:"views_composed"`
	DurationSec float64 `json:"duration_sec"`
	FPS         float64 `json:"fps"`
	BytesOut    int64   `json:"bytes_out"`
	BytesFrame  float64 `json:"bytes_per_frame"`
	ComposeNs   float64 `json:"mean_compose_ns"`
	KeyLatNs    []int64 `json:"key_recv_unixnano"`
	Resizes     int     `json:"resizes"`
	LastSize    string  `json:"last_size"`
	MaxRSSKB    int64   `json:"max_rss_kb"`
	CPUSec      float64 `json:"cpu_sec"`
	StockBar    string  `json:"stock_bubbles_progress_sample"`
}

type tickMsg time.Time

type model struct {
	w, h       int
	frame      int
	sel        int
	progress   float64
	converting bool
	rawOn      bool
	mode       string
	interval   time.Duration
	composeNs  *int64
	nviews     *int64
	keys       *[]int64
	resizes    *int
	bar        progress.Model
	lastSnap   string
	snapPath   string
}

func (m model) Init() tea.Cmd {
	return tea.Tick(m.interval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		*m.resizes++
		return m, nil
	case tea.KeyPressMsg:
		*m.keys = append(*m.keys, time.Now().UnixNano())
		switch msg.String() {
		case "q", "ctrl+c":
			if m.snapPath != "" {
				_ = os.WriteFile(m.snapPath, []byte(m.lastSnap), 0o644)
			}
			return m, tea.Quit
		case "j":
			m.sel = (m.sel + 1) % len(volumes)
		case "k":
			m.sel = (m.sel - 1 + len(volumes)) % len(volumes)
		case " ":
			m.converting = !m.converting
		case "g":
			m.rawOn = !m.rawOn
		}
		return m, nil
	case tickMsg:
		m.frame++
		if m.converting {
			m.progress += 0.004
			if m.progress > 1 {
				m.progress = 0
			}
		}
		return m, tea.Tick(m.interval, func(t time.Time) tea.Msg { return tickMsg(t) })
	}
	return m, nil
}

func (m model) View() tea.View {
	t0 := time.Now()
	s := m.render()
	atomic.AddInt64(m.composeNs, time.Since(t0).Nanoseconds())
	atomic.AddInt64(m.nviews, 1)
	v := tea.NewView(s)
	v.AltScreen = true
	return v
}

func (m model) render() string {
	w, h := m.w, m.h
	if w < 20 || h < 10 {
		return ""
	}
	if m.mode == "canvas" {
		return m.renderCanvas()
	}
	leftW := 34
	if leftW > w/2 {
		leftW = w / 2
	}
	bodyH := h - 5

	header := m.header(w)
	left := m.list(leftW, bodyH)
	right := m.preview(w-leftW, bodyH)
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, right)
	footer := lipgloss.NewStyle().
		Background(palette[2]).Foreground(palette[6]).Width(w).
		Render(fmt.Sprintf(" j/k move · space convert · g graphics · q quit   frame %d   %dx%d ",
			m.frame, w, h))
	return lipgloss.JoinVertical(lipgloss.Left, header, body, footer)
}

// ---------- header: full-width animated truecolor gradient ----------

func (m model) header(w int) string {
	title := "M A N G A 2 P D F"
	var sb strings.Builder
	for row := 0; row < 3; row++ {
		for x := 0; x < w; x++ {
			t := float64(x)/float64(w) + float64(m.frame)*0.01
			idx := int((sin(t*6.283)*0.5+0.5)*3) + 1
			ch := " "
			if row == 1 {
				tx := (w - len(title)) / 2
				if x >= tx && x-tx < len(title) {
					ch = string(title[x-tx])
				}
			}
			sb.WriteString(m.cell(ch, palette[7], palette[idx], true))
		}
		sb.WriteByte('\n')
	}
	for x := 0; x < w; x++ {
		g := uint8(40 + 160*float64(x)/float64(w))
		sb.WriteString(m.cellFg("▀", rgb{g, 40, uint8(200 - int(g))}))
	}
	return sb.String()
}

// cell renders one styled cell in the selected mode.
func (m model) cell(s string, fg, bg rgb, bold bool) string {
	if m.mode == "sgr" {
		b := ""
		if bold {
			b = "\x1b[1m"
		}
		return fmt.Sprintf("%s\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm%s\x1b[0m",
			b, fg.r, fg.g, fg.b, bg.r, bg.g, bg.b, s)
	}
	st := lipgloss.NewStyle().Foreground(fg).Background(bg)
	if bold {
		st = st.Bold(true)
	}
	return st.Render(s)
}

func (m model) cellFg(s string, fg rgb) string {
	if m.mode == "sgr" {
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", fg.r, fg.g, fg.b, s)
	}
	return lipgloss.NewStyle().Foreground(fg).Render(s)
}

// ---------- panes ----------

func (m model) list(w, h int) string {
	rows := h - 2
	top := 0
	if m.sel >= rows {
		top = m.sel - rows + 1
	}
	var lines []string
	for i := 0; i < rows; i++ {
		if top+i >= len(volumes) {
			lines = append(lines, strings.Repeat(" ", w-2))
			continue
		}
		name := volumes[top+i]
		txt := fmt.Sprintf(" %-*s", w-3, trunc(name, w-3))
		if top+i == m.sel {
			lines = append(lines, m.cell(txt, palette[0], palette[4], true))
		} else {
			lines = append(lines, m.cell(txt, palette[6], palette[0], false))
		}
	}
	inner := strings.Join(lines, "\n")
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(palette[3]).
		Background(palette[0]).
		Width(w - 2).Height(h - 2).
		Render(inner)
}

func (m model) preview(w, h int) string {
	inner := w - 2
	var lines []string
	lines = append(lines, strings.Repeat(" ", inner))
	// mascot
	f := m.frame % frames
	pad := (inner - spriteW) / 2
	if pad < 0 {
		pad = 0
	}
	for cy := 0; cy < spriteH/2; cy++ {
		var sb strings.Builder
		sb.WriteString(strings.Repeat(" ", pad))
		for cx := 0; cx < spriteW; cx++ {
			sb.WriteString(m.cell("▀", palette[spritePix(f, cx, cy*2)], palette[spritePix(f, cx, cy*2+1)], false))
		}
		lines = append(lines, sb.String())
	}
	lines = append(lines, "")
	bw := inner - 8
	if bw < 4 {
		bw = 4
	}
	lines = append(lines, "  "+m.progressBar(bw, m.progress))
	lines = append(lines, "")
	// sparkline
	ramp := []rune("▁▂▃▄▅▆▇█")
	var sb strings.Builder
	sb.WriteString("  ")
	for i := 0; i < bw; i++ {
		v := sin(float64(m.frame)*0.07+float64(i)*0.3)*0.5 + 0.5
		sb.WriteString(m.cellFg(string(ramp[int(v*7.99)]),
			rgb{uint8(100 + 120*v), uint8(60 + 150*(1-v)), 220}))
	}
	lines = append(lines, sb.String())
	// raw graphics passthrough, embedded straight into the view string
	if m.rawOn {
		lines = append(lines,
			"  \x1b_Ga=T,f=24,s=1,v=1,c=16,r=4;////\x1b\\"+
				"\x1bPq#0;2;100;20;60#0~~@@vv@@~~$-\x1b\\"+"[graphics]")
	}
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	lines = lines[:h-2]
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(palette[5]).
		Background(palette[0]).
		Width(inner).Height(h - 2).
		Render(strings.Join(lines, "\n"))
}

// progressBar is the custom-drawn indicator (not bubbles/progress).
func (m model) progressBar(w int, p float64) string {
	eighths := []rune(" ▏▎▍▌▋▊▉█")
	filled := p * float64(w)
	label := fmt.Sprintf(" %3.0f%% ", p*100)
	lx := w/2 - len(label)/2
	var sb strings.Builder
	for i := 0; i < w; i++ {
		if i >= lx && i-lx < len(label) {
			sb.WriteString(m.cell(string(label[i-lx]), palette[7], palette[2], true))
			continue
		}
		frac := filled - float64(i)
		r := " "
		switch {
		case frac >= 1:
			r = "█"
		case frac > 0:
			r = string(eighths[int(frac*8)])
		}
		t := float64(i) / float64(w)
		c := rgb{uint8(0xd9 + int(0x26*t)), uint8(0x4f + int(0x3d*t)), uint8(0x8a - int(0x48*t))}
		sb.WriteString(m.cell(r, c, palette[1], false))
	}
	return sb.String()
}

// ---------- canvas mode: direct cell addressing via lipgloss.Canvas ----------

func (m model) renderCanvas() string {
	c := lipgloss.NewCanvas(m.w, m.h)
	set := func(x, y int, s string, fg, bg color.Color) {
		if x < 0 || y < 0 || x >= m.w || y >= m.h {
			return
		}
		cell := uv.NewCell(c.WidthMethod(), s)
		cell.Style = uv.Style{Fg: fg, Bg: bg}
		c.SetCell(x, y, cell)
	}
	title := "M A N G A 2 P D F"
	for row := 0; row < 3; row++ {
		for x := 0; x < m.w; x++ {
			t := float64(x)/float64(m.w) + float64(m.frame)*0.01
			idx := int((sin(t*6.283)*0.5+0.5)*3) + 1
			ch := " "
			if row == 1 {
				tx := (m.w - len(title)) / 2
				if x >= tx && x-tx < len(title) {
					ch = string(title[x-tx])
				}
			}
			set(x, row, ch, palette[7], palette[idx])
		}
	}
	for x := 0; x < m.w; x++ {
		g := uint8(40 + 160*float64(x)/float64(m.w))
		set(x, 3, "▀", rgb{g, 40, uint8(200 - int(g))}, palette[0])
	}
	leftW := 34
	if leftW > m.w/2 {
		leftW = m.w / 2
	}
	bodyY, bodyH := 4, m.h-5
	for y := bodyY; y < bodyY+bodyH; y++ {
		for x := 0; x < m.w; x++ {
			set(x, y, " ", palette[6], palette[0])
		}
	}
	rows := bodyH - 2
	top := 0
	if m.sel >= rows {
		top = m.sel - rows + 1
	}
	for i := 0; i < rows && top+i < len(volumes); i++ {
		txt := fmt.Sprintf(" %-*s", leftW-3, trunc(volumes[top+i], leftW-3))
		fg, bg := palette[6], palette[0]
		if top+i == m.sel {
			fg, bg = palette[0], palette[4]
		}
		for j, r := range txt {
			set(1+j, bodyY+1+i, string(r), fg, bg)
		}
	}
	f := m.frame % frames
	sx := leftW + (m.w-leftW-spriteW)/2
	for cy := 0; cy < spriteH/2; cy++ {
		for cx := 0; cx < spriteW; cx++ {
			set(sx+cx, bodyY+2+cy, "▀",
				palette[spritePix(f, cx, cy*2)], palette[spritePix(f, cx, cy*2+1)])
		}
	}
	by := bodyY + 2 + spriteH/2 + 2
	bw := m.w - leftW - 8
	eighths := []rune(" ▏▎▍▌▋▊▉█")
	filled := m.progress * float64(bw)
	for i := 0; i < bw; i++ {
		frac := filled - float64(i)
		r := " "
		switch {
		case frac >= 1:
			r = "█"
		case frac > 0:
			r = string(eighths[int(frac*8)])
		}
		t := float64(i) / float64(bw)
		set(leftW+4+i, by, r,
			rgb{uint8(0xd9 + int(0x26*t)), uint8(0x4f + int(0x3d*t)), uint8(0x8a - int(0x48*t))},
			palette[1])
	}
	ramp := []rune("▁▂▃▄▅▆▇█")
	for i := 0; i < bw; i++ {
		v := sin(float64(m.frame)*0.07+float64(i)*0.3)*0.5 + 0.5
		set(leftW+4+i, by+2, string(ramp[int(v*7.99)]),
			rgb{uint8(100 + 120*v), uint8(60 + 150*(1-v)), 220}, palette[0])
	}
	foot := fmt.Sprintf(" j/k move · space convert · g graphics · q quit   frame %d   %dx%d ",
		m.frame, m.w, m.h)
	for x := 0; x < m.w; x++ {
		ch := " "
		if x < len(foot) {
			ch = string(foot[x])
		}
		set(x, m.h-1, ch, palette[6], palette[2])
	}
	return c.Render()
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

func main() {
	var (
		dur     = flag.Duration("dur", 0, "auto-exit after this duration")
		fps     = flag.Int("fps", 60, "animation tick rate")
		mode    = flag.String("mode", "lipgloss", "lipgloss | sgr | canvas")
		statsTo = flag.String("stats", "", "write JSON stats here")
		rawFlag = flag.Bool("raw", false, "embed APC/DCS passthrough in the view")
	)
	flag.Parse()

	var bytesOut, composeNs, nviews int64
	var keys []int64
	var resizes int

	m := model{
		mode: *mode, interval: time.Second / time.Duration(max(*fps, 1)),
		composeNs: &composeNs, nviews: &nviews, keys: &keys, resizes: &resizes,
		rawOn: *rawFlag, w: 80, h: 24, bar: progress.New(),
	}

	opts := []tea.ProgramOption{
		tea.WithOutput(countWriter{os.Stdout, &bytesOut}),
		tea.WithFPS(min(max(*fps, 1), 120)),
	}
	p := tea.NewProgram(m, opts...)
	if *dur > 0 {
		go func() { time.Sleep(*dur); p.Quit() }()
	}
	start := time.Now()
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	elapsed := time.Since(start)

	st := stats{Framework: "bubbletea-v2", Mode: *mode}
	st.Frames = atomic.LoadInt64(&nviews)
	st.DurationSec = elapsed.Seconds()
	if st.Frames > 0 {
		st.FPS = float64(st.Frames) / elapsed.Seconds()
		st.ComposeNs = float64(atomic.LoadInt64(&composeNs)) / float64(st.Frames)
		st.BytesFrame = float64(atomic.LoadInt64(&bytesOut)) / float64(st.Frames)
	}
	st.BytesOut = atomic.LoadInt64(&bytesOut)
	st.KeyLatNs = keys
	st.Resizes = resizes
	st.LastSize = fmt.Sprintf("%dx%d", m.w, m.h)
	pb := progress.New(progress.WithWidth(20))
	st.StockBar = fmt.Sprintf("%q", pb.ViewAs(0.42))
	fillRusage(&st)
	if *statsTo != "" {
		b, _ := json.MarshalIndent(st, "", "  ")
		_ = os.WriteFile(*statsTo, b, 0o644)
	}
}
