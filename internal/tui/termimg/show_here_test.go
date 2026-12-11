package termimg

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	// The page formats a manga is scanned in. core registers these for the
	// product; this harness is outside it.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Drawing a page in whatever terminal this is running in. Like the probe, it
// is a harness and not a test: it needs a real terminal and asserts nothing.
//
//	go test ./internal/tui/termimg -run TestShowHere -probe \
//	    -show /path/to/page.jpg -show-proto sixel -v
//
// Every claim this project makes about kitty, iTerm2 or sixel has until now
// been a claim about bytes reaching the tty. This is how it becomes a claim
// about something appearing on a screen.
var (
	showFlag  = flag.String("show", "", "draw this page in the terminal")
	showProto = flag.String("show-proto", "sixel", "kitty, iterm2, sixel or cells")
	showHold  = flag.Duration("show-hold", 15*time.Second, "how long to leave it up")
)

func TestShowHere(t *testing.T) {
	if !*probeFlag || *showFlag == "" {
		t.Skip("drawing in the real terminal needs -probe and -show")
	}
	raw, err := os.ReadFile(*showFlag)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	caps := Probe(ProbeTimeout)
	proto := Cells
	switch *showProto {
	case "kitty":
		proto = Kitty
	case "iterm2":
		proto = ITerm2
	case "sixel":
		proto = Sixel
	}

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()

	cols, rows := 80, 24
	if ws, err := unix.IoctlGetWinsize(int(tty.Fd()), unix.TIOCGWINSZ); err == nil {
		cols, rows = int(ws.Col), int(ws.Row)-4
	}
	p := Render(img, Request{
		Caps: caps, Proto: proto, Mode: ModeQuadrant,
		MaxCols: cols, MaxRows: rows, ID: 0x6d32,
	})

	fmt.Fprintf(tty, "\x1b[2J\x1b[H%s %v: %dx%d cells, cell %dx%d, %d bytes\r\n",
		*showProto, p.Proto, p.Cols, p.Rows, caps.CellW, caps.CellH, len(p.Escape))
	if p.FellBack != "" {
		fmt.Fprintf(tty, "fell back: %s\r\n", p.FellBack)
	}
	if len(p.Escape) > 0 {
		_, _ = tty.Write(p.Escape)
	} else {
		for row := 0; row < p.Art.Rows; row++ {
			var b strings.Builder
			for col := 0; col < p.Art.Cols; col++ {
				c := p.Art.At(col, row)
				fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm%c",
					c.Fg.R, c.Fg.G, c.Fg.B, c.Bg.R, c.Bg.G, c.Bg.B, c.R)
			}
			fmt.Fprint(tty, b.String()+"\x1b[0m\r\n")
		}
	}
	t.Logf("drawn with %v (%d bytes); holding for %v", p.Proto, len(p.Escape), *showHold)
	time.Sleep(*showHold)
}
