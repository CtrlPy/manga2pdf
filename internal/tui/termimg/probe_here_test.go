package termimg

import (
	"flag"
	"testing"
	"time"
)

// A probe of whatever terminal this is actually running in. It is not part of
// the ordinary suite — it needs a real tty, and it asserts nothing, because
// what it reports depends entirely on where it is run:
//
//	go test ./internal/tui/termimg -run TestProbeHere -probe -v
//
// It is how a claim about a terminal gets made at all. Reading the capability
// table is not the same as having asked the terminal.
var probeFlag = flag.Bool("probe", false, "probe the terminal this is running in")

func TestProbeHere(t *testing.T) {
	if !*probeFlag {
		t.Skip("probing the real terminal needs -probe")
	}
	start := time.Now()
	c := Probe(ProbeTimeout)
	took := time.Since(start)

	t.Logf("best %v, taking %v", c.Best, took.Round(time.Millisecond))
	t.Logf("kitty=%v iterm2=%v sixel=%v truecolor=%v", c.Kitty, c.ITerm2, c.Sixel, c.TrueColor)
	t.Logf("cell %dx%d from %q", c.CellW, c.CellH, c.CellSource)
	t.Logf("tmux=%v outer=%q features=%q sixel=%v passthrough=%v",
		c.InTmux, c.TmuxOuter, c.TmuxFeatures, c.TmuxSixel, c.TmuxPassthrough)
	t.Logf("available %v", c.Available())
	t.Logf("raw %s", c.Raw)
	for _, w := range c.Why {
		t.Logf("  · %s", w)
	}
}
