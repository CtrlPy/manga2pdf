// Prototype: rivo/tview — manga2pdf-style two-pane animated TUI.
//
// Idiomatic tview: Flex layout + List primitive, with custom SetDrawFunc for
// the pixel-art header, mascot and progress bar. Animation is driven from a
// goroutine through Application.QueueUpdateDraw.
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
	"github.com/rivo/tview"
)

const (
	spriteW = 20
	spriteH = 10
	frames  = 8
)

var palette = [8]tcell.Color{
	tcell.NewRGBColor(0x0b, 0x0d, 0x17),
	tcell.NewRGBColor(0x1b, 0x1f, 0x33),
	tcell.NewRGBColor(0x3a, 0x2f, 0x5c),
	tcell.NewRGBColor(0x7b, 0x3f, 0x9e),
	tcell.NewRGBColor(0xd9, 0x4f, 0x8a),
	tcell.NewRGBColor(0xff, 0x8c, 0x42),
	tcell.NewRGBColor(0xf7, 0xe3, 0x9a),
	tcell.NewRGBColor(0xff, 0xff, 0xff),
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

type countTty struct {
	tcell.Tty
	n *int64
}

func (c countTty) Write(p []byte) (int, error) {
	n, err := c.Tty.Write(p)
	atomic.AddInt64(c.n, int64(n))
	return n, err
}

type stats struct {
	Framework   string  `json:"framework"`
	Frames      int64   `json:"frames_painted"`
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
}

var (
	frame      int64
	progress   float64
	converting bool
	rawOn      bool
	rawDrawn   bool
	st         stats
	composeNs  int64
)

func main() {
	var (
		dur     = flag.Duration("dur", 0, "auto-exit after this duration")
		fps     = flag.Int("fps", 60, "target animation fps")
		statsTo = flag.String("stats", "", "write JSON stats here")
		rawFlag = flag.Bool("raw", false, "raw APC/DCS passthrough")
		snapTo  = flag.String("snap", "", "final screen snapshot path")
	)
	flag.Parse()
	rawOn = *rawFlag
	st.Framework = "tview"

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

	app := tview.NewApplication().SetScreen(scr)

	list := tview.NewList().ShowSecondaryText(false)
	for _, v := range volumes {
		list.AddItem(v, "", 0, nil)
	}
	list.SetBorder(true).SetTitle(" VOLUMES ").
		SetBorderColor(palette[3]).SetBackgroundColor(palette[0])
	list.SetMainTextColor(palette[6]).
		SetSelectedTextColor(palette[0]).
		SetSelectedBackgroundColor(palette[4])

	header := tview.NewBox().SetDrawFunc(drawHeader)
	preview := tview.NewBox().SetDrawFunc(drawPreview)
	footer := tview.NewBox().SetDrawFunc(drawFooter)

	body := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(list, 34, 0, true).
		AddItem(preview, 0, 1, false)

	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(header, 4, 0, false).
		AddItem(body, 0, 1, true).
		AddItem(footer, 1, 0, false)

	app.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		st.KeyLatNs = append(st.KeyLatNs, time.Now().UnixNano())
		switch ev.Rune() {
		case 'q':
			app.Stop()
			return nil
		case ' ':
			converting = !converting
			return nil
		case 'g':
			rawOn = !rawOn
			rawDrawn = false
			return nil
		}
		return ev
	})

	start := time.Now()
	stop := make(chan struct{})

	// Animation driver: a goroutine that must go through QueueUpdateDraw.
	go func() {
		interval := time.Second / time.Duration(max(*fps, 1))
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				app.QueueUpdateDraw(func() {
					atomic.AddInt64(&frame, 1)
					if converting {
						progress += 0.004
						if progress > 1 {
							progress = 0
						}
					}
					atomic.AddInt64(&st.Frames, 1)
				})
			case <-stop:
				return
			}
		}
	}()

	if *dur > 0 {
		go func() {
			time.Sleep(*dur)
			app.Stop()
		}()
	}

	if err := app.SetRoot(root, true).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	close(stop)
	elapsed := time.Since(start)

	if *snapTo != "" {
		writeSnapshot(scr, *snapTo)
	}

	st.DurationSec = elapsed.Seconds()
	if st.Frames > 0 {
		st.FPS = float64(st.Frames) / elapsed.Seconds()
		st.ComposeNs = float64(atomic.LoadInt64(&composeNs)) / float64(st.Frames)
		st.BytesFrame = float64(atomic.LoadInt64(&bytesOut)) / float64(st.Frames)
	}
	st.BytesOut = atomic.LoadInt64(&bytesOut)
	w, h := scr.Size()
	st.LastSize = fmt.Sprintf("%dx%d", w, h)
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

func drawHeader(screen tcell.Screen, x, y, w, h int) (int, int, int, int) {
	t0 := time.Now()
	f := int(atomic.LoadInt64(&frame))
	title := "M A N G A 2 P D F"
	for row := 0; row < 3 && row < h; row++ {
		for i := 0; i < w; i++ {
			t := float64(i)/float64(w) + float64(f)*0.01
			idx := int((sin(t*6.283)*0.5+0.5)*3) + 1
			ch := ' '
			if row == 1 {
				tx := (w - len(title)) / 2
				if i >= tx && i-tx < len(title) {
					ch = rune(title[i-tx])
				}
			}
			stl := tcell.StyleDefault.Background(palette[idx]).Foreground(palette[7]).Bold(true)
			screen.SetContent(x+i, y+row, ch, nil, stl)
		}
	}
	if h > 3 {
		for i := 0; i < w; i++ {
			g := uint8(40 + 160*float64(i)/float64(w))
			stl := tcell.StyleDefault.Foreground(tcell.NewRGBColor(int32(g), 40, int32(200-g)))
			screen.SetContent(x+i, y+3, '▀', nil, stl)
		}
	}
	atomic.AddInt64(&composeNs, time.Since(t0).Nanoseconds())
	return x, y, 0, 0
}

func drawPreview(screen tcell.Screen, x, y, w, h int) (int, int, int, int) {
	t0 := time.Now()
	f := int(atomic.LoadInt64(&frame))
	box(screen, x, y, w, h, palette[5], "PREVIEW")
	if w < 24 || h < 10 {
		return x, y, w, h
	}
	sx := x + (w-spriteW)/2
	sy := y + 2
	fr := f % frames
	for cy := 0; cy < spriteH/2; cy++ {
		for cx := 0; cx < spriteW; cx++ {
			top := palette[spritePix(fr, cx, cy*2)]
			bot := palette[spritePix(fr, cx, cy*2+1)]
			screen.SetContent(sx+cx, sy+cy, '▀', nil,
				tcell.StyleDefault.Foreground(top).Background(bot))
		}
	}
	by := sy + spriteH/2 + 2
	bw := w - 8
	if bw > 0 && by < y+h-3 {
		drawProgress(screen, x+4, by, bw, progress)
	}
	sy2 := by + 2
	if sy2 < y+h-1 {
		ramp := []rune("▁▂▃▄▅▆▇█")
		for i := 0; i < bw; i++ {
			v := sin(float64(f)*0.07+float64(i)*0.3)*0.5 + 0.5
			c := tcell.NewRGBColor(int32(100+120*v), int32(60+150*(1-v)), 220)
			screen.SetContent(x+4+i, sy2, ramp[int(v*7.99)], nil,
				tcell.StyleDefault.Foreground(c).Background(palette[0]))
		}
	}
	if rawOn && !rawDrawn {
		punchRaw(screen, x+4, sy2+2, 16, 4)
	}
	atomic.AddInt64(&composeNs, time.Since(t0).Nanoseconds())
	return x, y, w, h
}

func punchRaw(screen tcell.Screen, x, y, w, h int) {
	tty, ok := screen.Tty()
	if !ok {
		return
	}
	fmt.Fprintf(tty, "\x1b[%d;%dH", y+1, x+1)
	io.WriteString(tty, "\x1b_Ga=T,f=24,s=1,v=1,c=16,r=4;////\x1b\\")
	io.WriteString(tty, "\x1bPq#0;2;100;20;60#0~~@@vv@@~~$-\x1b\\")
	screen.LockRegion(x, y, w, h, true)
	rawDrawn = true
}

func drawProgress(screen tcell.Screen, x, y, w int, p float64) {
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
		screen.SetContent(x+i, y, r, nil, tcell.StyleDefault.Foreground(c).Background(palette[1]))
	}
	label := fmt.Sprintf(" %3.0f%% ", p*100)
	lx := x + w/2 - len(label)/2
	for i, r := range label {
		screen.SetContent(lx+i, y, r, nil,
			tcell.StyleDefault.Foreground(palette[7]).Background(palette[2]).Bold(true))
	}
}

func box(screen tcell.Screen, x, y, w, h int, col tcell.Color, title string) {
	if w < 2 || h < 2 {
		return
	}
	stl := tcell.StyleDefault.Foreground(col).Background(palette[0])
	for i := 0; i < w; i++ {
		for j := 0; j < h; j++ {
			screen.SetContent(x+i, y+j, ' ', nil, tcell.StyleDefault.Background(palette[0]))
		}
	}
	for i := 1; i < w-1; i++ {
		screen.SetContent(x+i, y, '─', nil, stl)
		screen.SetContent(x+i, y+h-1, '─', nil, stl)
	}
	for j := 1; j < h-1; j++ {
		screen.SetContent(x, y+j, '│', nil, stl)
		screen.SetContent(x+w-1, y+j, '│', nil, stl)
	}
	screen.SetContent(x, y, '╭', nil, stl)
	screen.SetContent(x+w-1, y, '╮', nil, stl)
	screen.SetContent(x, y+h-1, '╰', nil, stl)
	screen.SetContent(x+w-1, y+h-1, '╯', nil, stl)
	ts := tcell.StyleDefault.Foreground(palette[7]).Background(palette[0]).Bold(true)
	for i, r := range " " + title + " " {
		if 2+i < w-1 {
			screen.SetContent(x+2+i, y, r, nil, ts)
		}
	}
}

func drawFooter(screen tcell.Screen, x, y, w, h int) (int, int, int, int) {
	s := fmt.Sprintf(" j/k move · space convert · g graphics · q quit   frame %d   %dx%d ",
		atomic.LoadInt64(&frame), w, h)
	stl := tcell.StyleDefault.Background(palette[2]).Foreground(palette[6])
	for i := 0; i < w; i++ {
		r := ' '
		if i < len(s) {
			r = rune(s[i])
		}
		screen.SetContent(x+i, y, r, nil, stl)
	}
	return x, y, w, h
}
