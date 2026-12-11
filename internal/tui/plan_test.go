package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// The plan screen is the last thing a reader sees before pages are written,
// so what it says has to be what will happen.

// seriesWithATornPage builds a series whose one volume is made of chapters,
// and one of whose pages is the empty file a stopped download leaves behind.
// The source is the series: scanning a volume folder would make each of its
// chapters a volume of its own, which is what the structure says.
func seriesWithATornPage(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	series := filepath.Join(root, "Yokohama Kaidashi Kikou")
	for c := 1; c <= 3; c++ {
		for p := 1; p <= 4; p++ {
			writePage(t, filepath.Join(series, "v01", fmt.Sprintf("Ch%03d", c),
				fmt.Sprintf("%03d.jpg", p)))
		}
	}
	writeBroken(t, filepath.Join(series, "v01", "Ch002", "003.jpg"))
	return series
}

// A volume that will lose a page says so twice: once in the list, where the
// choice is made, and once in the pages pane, where it can be named.
func TestPlan_AVolumeThatWillLoseAPageIsMarked(t *testing.T) {
	sim, stop := runUI(t, seriesWithATornPage(t), 115, 32)
	defer stop()

	screen := waitFor(t, sim, "VOLUMES")
	if !strings.Contains(screen, "⚠") {
		t.Errorf("nothing warns that a page will be skipped:\n%s", screen)
	}
	if !strings.Contains(screen, "unreadable") || !strings.Contains(screen, "skipped") {
		t.Errorf("the pages pane does not say what will happen:\n%s", screen)
	}
	// And it names the page, because "a page" is not something you can go
	// and look at.
	if !strings.Contains(screen, "003.jpg") {
		t.Errorf("the page that will be skipped is not named:\n%s", screen)
	}
}

// A whole volume says nothing of the kind.
func TestPlan_AWholeVolumeIsNotMarked(t *testing.T) {
	root := t.TempDir()
	vol := filepath.Join(root, "Whole")
	for p := 1; p <= 6; p++ {
		writePage(t, filepath.Join(vol, fmt.Sprintf("%03d.jpg", p)))
	}
	sim, stop := runUI(t, vol, 115, 32)
	defer stop()

	screen := waitFor(t, sim, "VOLUMES")
	if strings.Contains(screen, "unreadable") {
		t.Errorf("a whole volume was warned about:\n%s", screen)
	}
}

// What the volume is made of belongs where the pages are shown.
func TestPlan_ThePagesPaneSaysWhatTheVolumeIsMadeOf(t *testing.T) {
	sim, stop := runUI(t, seriesWithATornPage(t), 115, 32)
	defer stop()

	screen := waitFor(t, sim, "PAGES")
	if !strings.Contains(screen, "Ch001") || !strings.Contains(screen, "Ch003") {
		t.Errorf("the chapter range is missing:\n%s", screen)
	}
	if !strings.Contains(screen, "12 pages") {
		t.Errorf("the page count is missing:\n%s", screen)
	}
}

// The two questions a reader has about their selection are "did I tick the
// right ones" and "will this fit on the tablet".
func TestPlan_TheSummarySaysWhatWillBeProduced(t *testing.T) {
	root := t.TempDir()
	for _, v := range []string{"Vol01", "Vol02"} {
		for p := 1; p <= 5; p++ {
			writePage(t, filepath.Join(root, "Series", v, fmt.Sprintf("%03d.jpg", p)))
		}
	}
	sim, stop := runUI(t, filepath.Join(root, "Series"), 115, 32)
	defer stop()

	screen := waitFor(t, sim, "selected 2 of 2")
	if !strings.Contains(screen, "output") || !strings.Contains(screen, "10 pages") {
		t.Errorf("the summary does not say what will be produced:\n%s", screen)
	}

	// Untick one and both numbers follow.
	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	screen = waitFor(t, sim, "selected 1 of 2")
	if !strings.Contains(screen, "5 pages") {
		t.Errorf("the output summary did not follow the selection:\n%s", screen)
	}
	// And the source row still describes the source, which has not changed.
	if !strings.Contains(screen, "2 volumes · 10 pages") {
		t.Errorf("the source row changed when a volume was unticked:\n%s", screen)
	}
}

// The grid has to be reachable past its first screenful, or a volume of
// seventy-seven pages has sixty-five that cannot be looked at.
func TestPlan_ThePageCursorReachesTheEndOfTheVolume(t *testing.T) {
	root := t.TempDir()
	vol := filepath.Join(root, "Long")
	for p := 1; p <= 40; p++ {
		writePage(t, filepath.Join(vol, fmt.Sprintf("%03d.jpg", p)))
	}
	sim, stop := runUI(t, vol, 115, 32)
	defer stop()
	waitFor(t, sim, "PAGES")

	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone) // into the grid
	for i := 0; i < 60; i++ {
		sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone)
	}
	// The last page is on screen, and the preview opens on it.
	sim.InjectKey(tcell.KeyRune, 'p', tcell.ModNone)
	screen := waitFor(t, sim, "40 of 40")
	if !strings.Contains(screen, "040.jpg") {
		t.Errorf("the cursor did not reach the last page:\n%s", screen)
	}
}

// Moving left at the edge of the grid goes back to the volumes rather than
// wrapping to the previous row, which is the only way out with one hand.
func TestPlan_LeftAtTheEdgeOfTheGridReturnsToTheVolumes(t *testing.T) {
	root := t.TempDir()
	vol := filepath.Join(root, "Vol01")
	for p := 1; p <= 8; p++ {
		writePage(t, filepath.Join(vol, fmt.Sprintf("%03d.jpg", p)))
	}
	sim, stop := runUI(t, vol, 115, 32)
	defer stop()
	waitFor(t, sim, "PAGES")

	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone) // focus the grid
	sim.InjectKey(tcell.KeyRight, 0, tcell.ModNone) // page 2
	sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)  // page 1
	sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)  // back to the volumes
	sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)  // and out to the browser
	waitFor(t, sim, "BROWSE")
}
