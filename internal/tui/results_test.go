package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// What happened, for every volume that was asked for. A volume missing from
// the list because it failed is the screen telling the reader less than it
// knows, and the reader finds out by opening a folder and counting.

func resultsScreen(t *testing.T, w, h int, setup func(*App)) string {
	t.Helper()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	defer sim.Fini()
	sim.SetSize(w, h)

	a := &App{
		screen:  sim,
		profile: core.ProfileOriginal,
		state:   stateDone,
		elapsed: 72 * time.Second,
		plan:    &core.Plan{Source: "/m/Berserk", Output: "/m/Berserk-PDF"},
		queue: []queueItem{
			{name: "Vol01", pages: 148}, {name: "Vol02", pages: 140},
			{name: "Vol03", pages: 124}, {name: "extras", pages: 12},
		},
		result: &core.Result{
			Volumes: []core.VolumeResult{
				{Name: "Vol01", Path: "/m/Berserk-PDF/Vol01_original.pdf",
					Pages: 148, PagesTotal: 148, SourceBytes: 104 << 20, OutputBytes: 98 << 20},
				{Name: "Vol03", Path: "/m/Berserk-PDF/Vol03_original.pdf",
					Pages: 123, PagesTotal: 124, SourceBytes: 85 << 20, OutputBytes: 88 << 20,
					Skipped: []core.Skipped{{Kind: core.SkipPage, Volume: "Vol03",
						Page: "Ch031/007.jpg", Reason: "not a readable image"}}},
			},
			Skipped: []core.Skipped{
				{Kind: core.SkipVolume, Volume: "Vol02", Reason: "no readable pages"},
				{Kind: core.SkipPage, Volume: "Vol03", Page: "Ch031/007.jpg",
					Reason: "not a readable image"},
				{Kind: core.SkipExists, Volume: "extras",
					Reason: "already there", Path: "/m/Berserk-PDF/extras_original.pdf"},
			},
			SourceBytes: 189 << 20, OutputBytes: 186 << 20,
		},
	}
	setup(a)
	a.draw()
	return screenText(sim)
}

func TestResults_EveryVolumeAppearsWithWhatBecameOfIt(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(*App) {})
	for _, want := range []string{"Vol01", "Vol02", "Vol03", "extras"} {
		if !strings.Contains(screen, want) {
			t.Errorf("%s is missing from the results:\n%s", want, screen)
		}
	}
	// The one that lost a page says how many it has against how many it had.
	if !strings.Contains(screen, "123 / 124 pages") {
		t.Errorf("the partial volume does not say what it lost:\n%s", screen)
	}
	// The one that was written whole says so plainly.
	if !strings.Contains(screen, "148 pages") {
		t.Errorf("a whole volume does not state its pages:\n%s", screen)
	}
	// And the one that failed says why, rather than simply being absent.
	if !strings.Contains(screen, "no readable pages") {
		t.Errorf("the failed volume does not say why:\n%s", screen)
	}
}

// Before and after, per volume and for the run.
func TestResults_SizesAreGivenBothWays(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(*App) {})
	for _, want := range []string{"104.0 MB → 98.0 MB", "85.0 MB → 88.0 MB", "189.0 MB → 186.0 MB"} {
		if !strings.Contains(screen, want) {
			t.Errorf("%q is missing:\n%s", want, screen)
		}
	}
}

// A file that came out larger is as real an outcome as one that came out
// smaller, and a screen that only knows how to report savings says nothing
// at all about the lossless profile.
func TestResults_GrowthIsReportedAsClearlyAsSaving(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(*App) {})
	if !strings.Contains(screen, "+4%") {
		t.Errorf("a volume that grew is not marked as having grown:\n%s", screen)
	}
	if !strings.Contains(screen, "-6%") {
		t.Errorf("a volume that shrank is not marked:\n%s", screen)
	}
}

func TestSizeNote_SaysWhichWayItWent(t *testing.T) {
	cases := []struct {
		src, out int64
		want     string
	}{
		{100, 90, "-10%"},
		{100, 110, "+10%"},
		{100, 100, "same size"},
		{100, 0, ""},
		{0, 100, ""},
	}
	for _, c := range cases {
		if got, _ := sizeNote(c.src, c.out, false); got != c.want {
			t.Errorf("%d → %d gave %q, want %q", c.src, c.out, got, c.want)
		}
	}
	if got, _ := sizeNote(100, 90, true); got != "10% smaller" {
		t.Errorf("the long form is %q", got)
	}
	if got, _ := sizeNote(100, 110, true); got != "10% larger" {
		t.Errorf("the long form is %q", got)
	}
}

// A run that finished in a moment must not report a clock that reads zero.
func TestResults_AShortRunStillSaysHowLongItTook(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(a *App) { a.elapsed = 400 * time.Millisecond })
	if strings.Contains(screen, "00:00") {
		t.Errorf("a run of four tenths of a second reads as a stopped clock:\n%s", screen)
	}
	if !strings.Contains(screen, "0.4 s") {
		t.Errorf("the elapsed time is not stated:\n%s", screen)
	}
	long := resultsScreen(t, 115, 32, func(a *App) { a.elapsed = 72 * time.Second })
	if !strings.Contains(long, "01:12") {
		t.Errorf("a minute-long run is not stated as a clock:\n%s", long)
	}
}

// Where the files are, once, because the names in the list are relative to it.
func TestResults_TheOutputFolderIsSpelledOut(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(*App) {})
	if !strings.Contains(screen, "Berserk-PDF/") {
		t.Errorf("the output folder is missing:\n%s", screen)
	}
}

// The log is where the detail lives, and it has to be reachable and complete.
func TestResults_TheErrorLogListsEverythingLeftOut(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(a *App) { a.state = stateLog })
	for _, want := range []string{
		"ERROR LOG", "3 entries", "Vol02", "no readable pages",
		"Ch031/007.jpg", "not a readable image", "extras",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the log is missing %q:\n%s", want, screen)
		}
	}
	// The file that is in the way is named in full, or it cannot be looked at.
	if !strings.Contains(screen, "extras_original.pdf") {
		t.Errorf("the conflicting file is not named:\n%s", screen)
	}
}

func TestResults_AnEmptyLogSaysSoRatherThanShowingNothing(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(a *App) {
		a.state = stateLog
		a.result.Skipped = nil
	})
	if !strings.Contains(screen, "nothing was left out") {
		t.Errorf("an empty log is blank:\n%s", screen)
	}
}

// Retrying is for what did not come out whole, and only that: a volume that
// was written completely must not be touched again.
func TestResults_RetryPicksOnlyWhatWasLeftOut(t *testing.T) {
	var got []string
	resultsScreen(t, 115, 32, func(a *App) { got = a.retryable() })

	want := map[string]bool{"Vol02": true, "Vol03": true, "extras": true}
	if len(got) != len(want) {
		t.Fatalf("retry would take %v, want %v", got, want)
	}
	for _, name := range got {
		if !want[name] {
			t.Errorf("retry would take %q, which came out whole", name)
		}
	}
}

func TestResults_NothingToRetryOffersNoRetry(t *testing.T) {
	screen := resultsScreen(t, 115, 32, func(a *App) {
		a.result = &core.Result{
			Volumes: []core.VolumeResult{{Name: "Vol01", Path: "/m/x/Vol01.pdf",
				Pages: 10, PagesTotal: 10, SourceBytes: 100, OutputBytes: 90}},
			SourceBytes: 100, OutputBytes: 90,
		}
		a.queue = []queueItem{{name: "Vol01", pages: 10}}
	})
	if strings.Contains(screen, "retry") {
		t.Errorf("a clean run offers a retry:\n%s", screen)
	}
}

func TestResults_StaysInsideTheTerminal(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"60x18", 60, 18}, {"80x24", 80, 24}, {"115x32", 115, 32}, {"200x50", 200, 50}} {
		for _, st := range []struct {
			name  string
			state state
		}{{"results", stateDone}, {"log", stateLog}} {
			t.Run(size.name+"/"+st.name, func(t *testing.T) {
				screen := resultsScreen(t, size.w, size.h, func(a *App) { a.state = st.state })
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
				if !strings.Contains(rows[size.h-1], "q quit") {
					t.Errorf("there is no way out on the key bar: %q", rows[size.h-1])
				}
			})
		}
	}
}

// And the whole way through, on a real conversion: a torn page, the results,
// the log, and a retry that asks before it replaces anything.
func TestResults_TheWholeWayThroughWithATornPage(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Series")
	for _, v := range []string{"Vol01", "Vol02"} {
		for i := 1; i <= 3; i++ {
			writePage(t, filepath.Join(src, v, fmt.Sprintf("%03d.jpg", i)))
		}
	}
	writeBroken(t, filepath.Join(src, "Vol02", "002.jpg"))

	sim, stop := runUI(t, src, 115, 32)
	defer stop()
	waitFor(t, sim, "QUALITY")
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)

	screen := waitFor(t, sim, "RESULTS")
	if !strings.Contains(screen, "2 / 3 pages") {
		t.Errorf("the volume that lost a page does not say so:\n%s", screen)
	}
	if !strings.Contains(screen, "retry") {
		t.Errorf("there is no way to retry what was left out:\n%s", screen)
	}

	sim.InjectKey(tcell.KeyRune, 'e', tcell.ModNone)
	screen = waitFor(t, sim, "ERROR LOG")
	if !strings.Contains(screen, "002.jpg") {
		t.Errorf("the log does not name the page:\n%s", screen)
	}

	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitFor(t, sim, "RESULTS")
	sim.InjectKey(tcell.KeyRune, 'r', tcell.ModNone)

	// Vol02's PDF is already there, so the retry asks before replacing it.
	screen = waitFor(t, sim, "ALREADY THERE")
	if !strings.Contains(screen, "replace") || !strings.Contains(screen, "cancel") {
		t.Errorf("the retry did not offer the usual answers:\n%s", screen)
	}
}
