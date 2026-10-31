package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// The interface has to be the same screen in a small terminal and a large
// one, not a design that only works at the size it was written on.

// realisticSource builds two volumes named the way a scanlation release names
// them: long, and differing in one character in the middle.
func realisticSource(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, vol := range []string{
		"omoide_emanon_part1_[kumo]",
		"omoide_emanon_part2_[kumo]",
	} {
		for i := 1; i <= 6; i++ {
			writePage(t, filepath.Join(root, "src", vol, string(rune('0'+i))+".jpg"))
		}
	}
	return filepath.Join(root, "src")
}

// openPlan waits for the plan screen, which a source argument opens straight
// away. It must not press Enter: on this screen that starts the conversion.
func openPlan(t *testing.T, sim tcell.SimulationScreen) string {
	t.Helper()
	return waitFor(t, sim, "VOLUMES")
}

// lines returns the screen as lines with trailing blanks removed.
func lines(screen string) []string {
	out := strings.Split(screen, "\n")
	for i := range out {
		out[i] = strings.TrimRight(out[i], " ")
	}
	return out
}

var frameSizes = []struct {
	name string
	w, h int
}{
	{"80x24", 80, 24},
	{"115x32", 115, 32},
	{"200x50", 200, 50},
}

// Nothing may be drawn past the right edge, at any size. A line longer than
// the terminal is text the user never sees, and in a real terminal it wraps
// and breaks the frame below it.
func TestNothingIsDrawnPastTheEdge(t *testing.T) {
	for _, size := range frameSizes {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := runUI(t, realisticSource(t), size.w, size.h)
			defer stop()
			screen := openPlan(t, sim)
			check := func(what, screen string) {
				for i, line := range lines(screen) {
					if w := runewidth.StringWidth(line); w > size.w {
						t.Errorf("%s: line %d is %d columns wide in a %d-column terminal: %q",
							what, i+1, w, size.w, line)
					}
				}
			}
			check("the plan", screen)

			// The browser is the other screen a user sees before converting,
			// and the one that has to cope with whatever a folder is called.
			sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
			check("the browser", waitFor(t, sim, "OPEN"))
		})
	}
}

// The frame itself — the rules, the divider, the key bar — has to be there at
// every size, or the screen stops reading as one layout.
func TestTheFrameIsIntactAtEverySize(t *testing.T) {
	for _, size := range frameSizes {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := runUI(t, realisticSource(t), size.w, size.h)
			defer stop()
			screen := openPlan(t, sim)

			for _, want := range []string{"SOURCE", "VOLUMES", "PAGES", "QUALITY", "OUTPUT"} {
				if !strings.Contains(screen, want) {
					t.Errorf("%s is missing at %dx%d", want, size.w, size.h)
				}
			}
			if !strings.Contains(screen, "│") {
				t.Errorf("the divider between the panes is missing at %dx%d", size.w, size.h)
			}
			if n := strings.Count(screen, "─────"); n < 3 {
				t.Errorf("only %d horizontal rules at %dx%d, want the full frame", n, size.w, size.h)
			}
		})
	}
}

// A user who cannot see how to leave is stuck. Whatever else the key bar has
// to drop on a narrow terminal, the way out stays.
func TestTheWayOutIsAlwaysOnScreen(t *testing.T) {
	for _, size := range frameSizes {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := runUI(t, realisticSource(t), size.w, size.h)
			defer stop()
			screen := openPlan(t, sim)
			if !strings.Contains(screen, "q quit") {
				t.Errorf("the quit hint is not on screen at %dx%d", size.w, size.h)
			}
		})
	}
}

// Two volumes of the same release differ by one character in the middle of a
// long name. Whatever the width, the list may not show them as the same
// volume: choosing the wrong one converts the wrong book.
func TestVolumesStayDistinguishableAtEverySize(t *testing.T) {
	for _, size := range frameSizes {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := runUI(t, realisticSource(t), size.w, size.h)
			defer stop()
			screen := openPlan(t, sim)

			var rows []string
			for _, line := range lines(screen) {
				if strings.Contains(line, "◉") || strings.Contains(line, "◯") {
					// The volume rows, before the quality row's markers.
					if strings.Contains(line, "emanon") || strings.Contains(line, "…") {
						rows = append(rows, strings.TrimSpace(line))
					}
				}
			}
			if len(rows) < 2 {
				t.Fatalf("expected two volume rows at %dx%d, found %d: %q",
					size.w, size.h, len(rows), rows)
			}
			if rows[0] == rows[1] {
				t.Errorf("both volumes read %q at %dx%d", rows[0], size.w, size.h)
			}
		})
	}
}

// The grid should use the room it is given rather than staying at the size a
// narrow terminal needed.
func TestAWiderTerminalDrawsMorePages(t *testing.T) {
	count := func(w, h int) int {
		sim, stop := runUI(t, realisticSource(t), w, h)
		defer stop()
		screen := openPlan(t, sim)
		// Each thumbnail is a run of half-block cells.
		n := 0
		for _, line := range lines(screen) {
			n += strings.Count(line, "▀▀") + strings.Count(line, "░░")
		}
		return n
	}
	narrow, wide := count(80, 24), count(200, 50)
	if wide <= narrow {
		t.Errorf("a 200x50 terminal drew %d thumbnail cells, an 80x24 one %d", wide, narrow)
	}
}

// A resize must be survivable: the interface redraws into the new size rather
// than keeping the frame it started with.
func TestTheFrameFollowsAResize(t *testing.T) {
	sim, stop := runUI(t, realisticSource(t), 80, 24)
	defer stop()
	openPlan(t, sim)

	sim.SetSize(140, 40)
	// Two toggles leave the selection as it was and guarantee a repaint.
	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	screen := waitFor(t, sim, "VOLUMES")

	for i, line := range lines(screen) {
		if w := runewidth.StringWidth(line); w > 140 {
			t.Errorf("after the resize line %d is %d columns: %q", i+1, w, line)
		}
	}
	if !strings.Contains(screen, "q quit") {
		t.Error("the key bar did not survive the resize")
	}
}

// The smallest terminal the interface claims to support still has to show a
// usable plan rather than the too-small notice.
func TestTheSmallestSupportedTerminalStillWorks(t *testing.T) {
	sim, stop := runUI(t, realisticSource(t), 60, 18)
	defer stop()
	screen := openPlan(t, sim)

	if strings.Contains(screen, "too small") {
		t.Error("60x18 is documented as supported but reports the window as too small")
	}
	for _, want := range []string{"VOLUMES", "PAGES", "q quit"} {
		if !strings.Contains(screen, want) {
			t.Errorf("%s is missing at 60x18", want)
		}
	}
	for i, line := range lines(screen) {
		if w := runewidth.StringWidth(line); w > 60 {
			t.Errorf("line %d is %d columns at 60x18: %q", i+1, w, line)
		}
	}
}
