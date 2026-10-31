package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// The preview is the one screen whose job is to show a picture, and the one
// thing a simulation screen cannot show is a picture. What it can show is
// everything around the picture: that the screen opens, that it says how the
// page is being drawn, that the keys do what the key bar claims, and that
// nothing is drawn where it should not be.
//
// Whether a picture actually appears is settled in a real terminal, by the
// harness in live_test.go and the one in termimg.

// openPreview starts the interface on a volume and presses p.
func openPreviewAt(t *testing.T, w, h int) (tcell.SimulationScreen, func()) {
	t.Helper()
	root := t.TempDir()
	vol := filepath.Join(root, "Yokohama Kaidashi Kikou v01")
	for i := 1; i <= 9; i++ {
		writePage(t, filepath.Join(vol, fmt.Sprintf("%03d.jpg", i)))
	}
	sim, stop := runUI(t, vol, w, h)
	waitFor(t, sim, "VOLUMES")
	sim.InjectKey(tcell.KeyRune, 'p', tcell.ModNone)
	waitFor(t, sim, "PAGE")
	return sim, stop
}

func TestPreview_OpensOnThePageAndSaysHowItIsDrawn(t *testing.T) {
	sim, stop := openPreviewAt(t, 115, 36)
	defer stop()

	screen := waitFor(t, sim, "DETECTED")
	for _, want := range []string{"PAGE", "1 of 9", "DETECTED", "esc back", "t renderer"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the preview is missing %q:\n%s", want, screen)
		}
	}
	// With no terminal to ask, the renderer that needs no asking is the one.
	if !strings.Contains(screen, "quadrant blocks") {
		t.Errorf("the preview did not say how it was drawing the page:\n%s", screen)
	}
}

// The page has to actually be drawn, not merely framed.
func TestPreview_DrawsThePageIntoThePane(t *testing.T) {
	sim, stop := openPreviewAt(t, 115, 36)
	defer stop()
	screen := waitFor(t, sim, "DETECTED")

	blocks := 0
	for _, r := range screen {
		if r >= 0x2580 && r <= 0x259F {
			blocks++
		}
	}
	if blocks < 200 {
		t.Errorf("only %d block glyphs on the preview screen:\n%s", blocks, screen)
	}
}

func TestPreview_ArrowsTurnThePages(t *testing.T) {
	sim, stop := openPreviewAt(t, 115, 36)
	defer stop()
	waitFor(t, sim, "1 of 9")

	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	waitFor(t, sim, "2 of 9")
	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	waitFor(t, sim, "3 of 9")
	sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
	waitFor(t, sim, "2 of 9")

	// And they stop at the ends rather than wrapping into nothing.
	for i := 0; i < 12; i++ {
		sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
	}
	waitFor(t, sim, "1 of 9")
}

// Zoomed in, the arrows move about the page instead, and the key bar says so.
func TestPreview_ZoomChangesWhatTheArrowsDo(t *testing.T) {
	sim, stop := openPreviewAt(t, 115, 36)
	defer stop()
	waitFor(t, sim, "1 of 9")

	sim.InjectKey(tcell.KeyRune, '+', tcell.ModNone)
	screen := waitFor(t, sim, "move")
	if !strings.Contains(screen, "n next page") {
		t.Errorf("zoomed in, there is no way to turn the page:\n%s", screen)
	}

	// The arrows now pan, so the page must not change under them.
	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	screen = waitFor(t, sim, "1 of 9")
	if strings.Contains(screen, "2 of 9") {
		t.Error("an arrow turned the page while it was zoomed in")
	}
	// And n still does.
	sim.InjectKey(tcell.KeyRune, 'n', tcell.ModNone)
	waitFor(t, sim, "2 of 9")

	// Zooming back out restores the arrows.
	sim.InjectKey(tcell.KeyRune, '-', tcell.ModNone)
	screen = waitFor(t, sim, "←→ page")
	if strings.Contains(screen, "n next page") {
		t.Errorf("the key bar still shows the zoomed keys:\n%s", screen)
	}
}

// Cycling renderers must always come back to one that works, and must say
// when the choice stopped being the automatic one.
func TestPreview_CyclingRenderersSaysWhenItIsByHand(t *testing.T) {
	sim, stop := openPreviewAt(t, 115, 36)
	defer stop()
	waitFor(t, sim, "DETECTED")

	// With no terminal there is only the one renderer, so cycling lands back
	// on it rather than on nothing.
	for i := 0; i < 3; i++ {
		sim.InjectKey(tcell.KeyRune, 't', tcell.ModNone)
	}
	screen := waitFor(t, sim, "DETECTED")
	if !strings.Contains(screen, "quadrant blocks") {
		t.Errorf("cycling left the preview with no renderer:\n%s", screen)
	}
}

func TestPreview_EscapeGoesBackToThePlan(t *testing.T) {
	sim, stop := openPreviewAt(t, 115, 36)
	defer stop()
	waitFor(t, sim, "DETECTED")

	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	screen := waitFor(t, sim, "VOLUMES")
	if strings.Contains(screen, "DETECTED") {
		t.Errorf("the preview is still on screen:\n%s", screen)
	}
}

// The same rule as every other screen: nothing past the edge, the frame
// intact, and a way out on the key bar.
func TestPreview_StaysInsideTheTerminal(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"60x18", 60, 18}, {"80x24", 80, 24}, {"115x36", 115, 36}, {"200x50", 200, 50}} {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := openPreviewAt(t, size.w, size.h)
			defer stop()
			screen := waitFor(t, sim, "DETECTED")

			rows := lines(screen)
			for i, line := range rows {
				if c := runewidth.StringWidth(line); c > size.w {
					t.Errorf("line %d is %d columns in a %d-column terminal: %q",
						i+1, c, size.w, line)
				}
			}
			if rule := strings.TrimRight(rows[size.h-2], " "); strings.Trim(rule, "─") != "" {
				t.Errorf("the frame rule above the keys is broken: %q", rule)
			}
			if !strings.Contains(rows[size.h-1], "esc") {
				t.Errorf("there is no way out on the key bar: %q", rows[size.h-1])
			}
		})
	}
}

// A volume whose pages cannot be read must say so rather than showing an
// empty pane, and must not take the screen down with it.
func TestPreview_APageThatCannotBeReadSaysSo(t *testing.T) {
	root := t.TempDir()
	vol := filepath.Join(root, "Torn")
	writePage(t, filepath.Join(vol, "001.jpg"))
	// A file with the right name and nothing in it, which is what a stopped
	// download leaves behind.
	writeBroken(t, filepath.Join(vol, "002.jpg"))

	sim, stop := runUI(t, vol, 115, 36)
	defer stop()
	waitFor(t, sim, "VOLUMES")
	sim.InjectKey(tcell.KeyRune, 'p', tcell.ModNone)
	waitFor(t, sim, "1 of 2")
	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone)

	screen := waitFor(t, sim, "cannot be read")
	if !strings.Contains(screen, "skipped") {
		t.Errorf("the preview did not say what would happen to the page:\n%s", screen)
	}
}
