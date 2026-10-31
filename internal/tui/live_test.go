package tui

import (
	"context"
	"flag"
	"testing"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/tui/termimg"
	"github.com/gdamore/tcell/v2"
)

// Running the interface on the terminal this is actually in, so that what it
// does there can be looked at rather than assumed. Like the other harnesses
// it asserts nothing and is skipped unless asked for:
//
//	go test ./internal/tui -run TestLiveHere \
//	    -live /path/to/volume -live-keys p+ -live-hold 20s
//
// Every key is a rune pressed in order, a second apart. It exists because the
// one thing a simulation screen cannot show is whether a picture appeared.
var (
	liveFlag = flag.String("live", "", "open the interface on this source, in this terminal")
	liveKeys = flag.String("live-keys", "", "runes to press, one at a time")
	liveHold = flag.Duration("live-hold", 20*time.Second, "how long to stay up")
	liveTier = flag.String("live-tier", "", "force a renderer: kitty, iterm2, sixel or cells")
)

func TestLiveHere(t *testing.T) {
	if *liveFlag == "" {
		t.Skip("running on the real terminal needs -live")
	}
	caps := termimg.Probe(termimg.ProbeTimeout)
	switch *liveTier {
	case "kitty":
		caps.Kitty, caps.Best = true, termimg.Kitty
	case "iterm2":
		caps.ITerm2, caps.Best = true, termimg.ITerm2
	case "sixel":
		caps.Sixel, caps.Best = true, termimg.Sixel
	case "cells":
		caps.Best = termimg.Cells
	}

	screen, err := tcell.NewScreen()
	if err != nil {
		t.Fatal(err)
	}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()

	ctx, cancel := context.WithTimeout(context.Background(), *liveHold)
	defer cancel()

	go func() {
		time.Sleep(900 * time.Millisecond)
		for _, r := range *liveKeys {
			_ = screen.PostEvent(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
			time.Sleep(900 * time.Millisecond)
		}
	}()

	t.Logf("best %v, cell %dx%d from %q", caps.Best, caps.CellW, caps.CellH, caps.CellSource)
	if err := runWith(ctx, screen, *liveFlag, caps); err != nil {
		t.Error(err)
	}
}
