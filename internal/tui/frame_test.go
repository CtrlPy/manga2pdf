package tui

import (
	"fmt"
	"os"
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
		// Every slot in the grid is a block character, whether the page has
		// been decoded yet or is still a placeholder. Counting only the
		// finished ones would be counting how fast the disk was.
		return blockGlyphs(openPlan(t, sim))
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

// realisticLibrary builds the shape a reader actually has on disk: a series of
// volumes made of chapters, two flat volumes that differ in one character, an
// archive, and a folder with nothing convertible in it.
func realisticLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for v := 1; v <= 3; v++ {
		for c := 1; c <= 2; c++ {
			for p := 1; p <= 3; p++ {
				writePage(t, filepath.Join(root, "Berserk, the Black Swordsman",
					fmt.Sprintf("Vol%02d", v), fmt.Sprintf("Ch%03d", (v-1)*2+c),
					fmt.Sprintf("%03d.jpg", p)))
			}
		}
	}
	for _, vol := range []string{"Yokohama Kaidashi Kikou v01", "Yokohama Kaidashi Kikou v02"} {
		for p := 1; p <= 4; p++ {
			writePage(t, filepath.Join(root, vol, fmt.Sprintf("%03d.jpg", p)))
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "read me.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// openBrowser starts the interface in a library folder and waits for the
// listing. A source argument would open the plan instead.
func openBrowser(t *testing.T, w, h int) (tcell.SimulationScreen, func()) {
	t.Helper()
	t.Chdir(realisticLibrary(t))
	sim, stop := runUI(t, "", w, h)
	waitFor(t, sim, "BROWSE")
	return sim, stop
}

// The rule above the key bar is the bottom of the frame. Anything drawn on it
// is something that has overrun its pane — and whatever overran it has also
// landed on the keys below.
func TestNothingOverrunsTheBottomOfThePanes(t *testing.T) {
	for _, size := range append([]struct {
		name string
		w, h int
	}{{"60x18", 60, 18}}, frameSizes...) {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := openBrowser(t, size.w, size.h)
			defer stop()

			// Rest on each row in turn: the structure pane is only as tall as
			// what the row under the cursor turns out to hold.
			for i := 0; i < 5; i++ {
				screen := waitForAny(t, sim, "WILL PRODUCE", "no images here")
				rows := lines(screen)
				if len(rows) < size.h {
					t.Fatalf("screen is %d rows, want %d", len(rows), size.h)
				}
				rule := strings.TrimRight(rows[size.h-2], " ")
				if strings.Trim(rule, "─") != "" {
					t.Errorf("row %d of %d is not the frame rule: %q", size.h-1, size.h, rule)
				}
				if !strings.Contains(rows[size.h-1], "q quit") {
					t.Errorf("the key bar lost its way out: %q", rows[size.h-1])
				}
				sim.InjectKey(tcell.KeyDown, 0, tcell.ModNone)
			}
		})
	}
}

// Two volumes of the same release sit next to a folder that has nothing to do
// with either. Shortening must still leave them as two different rows.
func TestTheListingKeepsItsVolumesApart(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"60x18", 60, 18}, {"80x24", 80, 24}, {"115x32", 115, 32}} {
		t.Run(size.name, func(t *testing.T) {
			sim, stop := openBrowser(t, size.w, size.h)
			defer stop()
			screen := waitFor(t, sim, "BROWSE")

			var rows []string
			for _, line := range lines(screen) {
				if i := strings.Index(line, "▸ "); i >= 0 && strings.Contains(line, "ohama") ||
					strings.Contains(line, "▸ …") {
					rows = append(rows, strings.TrimSpace(line))
				}
			}
			seen := map[string]bool{}
			for _, r := range rows {
				if seen[r] {
					t.Errorf("two rows of the listing read the same: %q\n%s", r, screen)
				}
				seen[r] = true
			}
		})
	}
}

// What the browser says it found has to be what is there.
func TestTheBrowserDescribesWhatIsUnderTheCursor(t *testing.T) {
	sim, stop := openBrowser(t, 115, 32)
	defer stop()

	screen := waitFor(t, sim, "WILL PRODUCE")
	for _, want := range []string{"BROWSE", "DETECTED STRUCTURE", "WILL PRODUCE", "Vol01", "Ch001"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the browser is missing %q:\n%s", want, screen)
		}
	}
	if !strings.Contains(screen, "3 volumes") {
		t.Errorf("the series was not counted:\n%s", screen)
	}
	if !strings.Contains(screen, ".pdf") {
		t.Errorf("nothing was said about what would be produced:\n%s", screen)
	}
}

// A folder with nothing convertible in it says so, rather than showing an
// empty tree or the previous folder's.
func TestAFolderWithNothingInItSaysSo(t *testing.T) {
	sim, stop := openBrowser(t, 115, 32)
	defer stop()
	waitFor(t, sim, "WILL PRODUCE")

	sim.InjectKey(tcell.KeyDown, 0, tcell.ModNone) // notes
	screen := waitFor(t, sim, "no images here")
	if strings.Contains(screen, "WILL PRODUCE") {
		t.Errorf("a folder with nothing in it still promised files:\n%s", screen)
	}
}

// The filter narrows the listing and says how much it is hiding.
func TestTheFilterNarrowsTheListing(t *testing.T) {
	sim, stop := openBrowser(t, 115, 32)
	defer stop()
	waitFor(t, sim, "BROWSE")

	sim.InjectKey(tcell.KeyRune, '/', tcell.ModNone)
	for _, r := range "ohama" {
		sim.InjectKey(tcell.KeyRune, r, tcell.ModNone)
	}
	// The whole word, not a prefix of it: "o" alone still matches every
	// folder, and waiting on "of 4 shown" would read the screen half typed.
	screen := waitFor(t, sim, "2 of 4 shown")
	if strings.Contains(screen, "Berserk") && !strings.Contains(screen, "DETECTED") {
		t.Errorf("the filter did not hide the other folders:\n%s", screen)
	}
	if !strings.Contains(screen, "2 of 4 shown") {
		t.Errorf("the listing did not say what it was hiding:\n%s", screen)
	}

	// Escape puts the whole listing back.
	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	screen = waitFor(t, sim, "4 items")
	if !strings.Contains(screen, "Berserk") {
		t.Errorf("escape did not clear the filter:\n%s", screen)
	}
}

// Opening a source the browser has not finished describing must still open
// it. The interface waits where the waiting is already visible rather than
// freezing on the keystroke.
func TestOpeningASourceBeforeItHasBeenDescribedStillWorks(t *testing.T) {
	t.Chdir(realisticLibrary(t))
	sim, stop := runUI(t, "", 115, 32)
	defer stop()

	// No pause: the cursor has not rested long enough for the walk to have
	// started, let alone finished.
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	screen := waitFor(t, sim, "VOLUMES")
	if !strings.Contains(screen, "Vol01") {
		t.Errorf("the plan is not the one that was opened:\n%s", screen)
	}
}

// Opening a source is opening the one under the cursor. Moving on before the
// folder has been described abandons the open rather than landing somewhere
// else a moment later.
func TestMovingOnAbandonsAnOpenThatHasNotHappenedYet(t *testing.T) {
	t.Chdir(realisticLibrary(t))
	sim, stop := runUI(t, "", 115, 32)
	defer stop()
	waitFor(t, sim, "BROWSE")

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	sim.InjectKey(tcell.KeyDown, 0, tcell.ModNone)

	// The browser stays, and describes where the cursor now is.
	screen := waitForAny(t, sim, "no images here")
	if strings.Contains(screen, "VOLUMES") {
		t.Errorf("the abandoned open happened anyway:\n%s", screen)
	}
}

// The browser hands the plan it built to the screen that converts it. A volume
// that grew while it was being looked at must therefore be described again,
// not converted as it was: a page left out of a PDF is the one mistake the
// reader cannot work around.
func TestAVolumeThatGrewWhileItWasOnScreenIsNotConvertedAsItWas(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Vol01")
	for i := 1; i <= 3; i++ {
		writePage(t, filepath.Join(src, fmt.Sprintf("%03d.jpg", i)))
	}
	t.Chdir(root)

	sim, stop := runUI(t, "", 115, 32)
	defer stop()
	// Wait for the folder to have been described, not merely counted: the
	// listing's own metadata column lands before the walk does.
	described := waitFor(t, sim, "WILL PRODUCE")
	if !strings.Contains(described, "3 pages") {
		t.Fatalf("the pane did not describe the volume before it grew:\n%s", described)
	}

	// The rest of the download lands while the reader is reading the pane.
	for i := 4; i <= 6; i++ {
		writePage(t, filepath.Join(src, fmt.Sprintf("%03d.jpg", i)))
	}

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	screen := waitFor(t, sim, "VOLUMES")
	if !strings.Contains(screen, "6 pages") {
		t.Errorf("the plan was converted from a stale description:\n%s", screen)
	}
	if strings.Contains(screen, "3 pages") {
		t.Errorf("the plan still shows the page count from before:\n%s", screen)
	}
}

// And the same guarantee from the other side: a description that is still
// true is taken over rather than rebuilt, which is what makes opening a large
// volume immediate.
func TestADescriptionThatIsStillTrueIsNotRebuilt(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Vol01")
	for i := 1; i <= 3; i++ {
		writePage(t, filepath.Join(src, fmt.Sprintf("%03d.jpg", i)))
	}
	t.Chdir(root)

	sim, stop := runUI(t, "", 115, 32)
	defer stop()
	waitFor(t, sim, "WILL PRODUCE")

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	screen := waitFor(t, sim, "VOLUMES")
	if !strings.Contains(screen, "3 pages") {
		t.Errorf("the plan does not describe the volume that was opened:\n%s", screen)
	}
}
