package tui

import (
	"strings"
	"testing"

	"github.com/CtrlPy/manga2pdf/internal/tui/termimg"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// A preview that silently picks the wrong renderer is a bug report nobody can
// write: the reader can see that it looks wrong and has no way to say
// anything more. This screen is how they say more.

func diagnosticsScreen(t *testing.T, w, h int, setup func(*App)) string {
	t.Helper()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	defer sim.Fini()
	sim.SetSize(w, h)

	a := &App{
		screen:   sim,
		state:    stateDiagnostics,
		autoTier: true,
		caps: termimg.Caps{
			Kitty: true, Sixel: true, TrueColor: true,
			Name: "Konsole 26.08.1", CellW: 9, CellH: 20, CellSource: "CSI 16 t",
			Best: termimg.Kitty,
			Raw:  `\e_Gi=31;OK\e\\e[?62;4c`,
			Why: []string{
				"the kitty graphics query was answered OK",
				"XTVERSION: Konsole 26.08.1",
				"DA1 attribute 4 means sixel",
			},
		},
		proto: termimg.Kitty,
	}
	setup(a)
	a.draw()
	return screenText(sim)
}

func TestDiagnostics_SaysWhatWasChosenAndWhy(t *testing.T) {
	screen := diagnosticsScreen(t, 115, 40, func(*App) {})
	for _, want := range []string{
		"TERMINAL", "RENDERER", "kitty graphics", "chosen automatically",
		"Konsole 26.08.1", "9×20 px", "CSI 16 t", "truecolor",
		"WHAT THE TERMINAL ANSWERED", "HOW THAT WAS DECIDED",
		"DA1 attribute 4 means sixel",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the report is missing %q:\n%s", want, screen)
		}
	}
}

// What else could be used, so a reader who dislikes the choice knows there
// is one and how to make it.
func TestDiagnostics_ListsTheAlternatives(t *testing.T) {
	screen := diagnosticsScreen(t, 115, 40, func(*App) {})
	for _, want := range []string{"sixel", "quadrant blocks", "t cycles"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the report does not offer %q:\n%s", want, screen)
		}
	}
}

// A choice made by hand says so, or the report describes a decision nobody
// made.
func TestDiagnostics_AChoiceByHandIsMarked(t *testing.T) {
	screen := diagnosticsScreen(t, 115, 40, func(a *App) {
		a.proto, a.autoTier = termimg.Cells, false
	})
	if !strings.Contains(screen, "chosen by hand") {
		t.Errorf("a manual choice is reported as automatic:\n%s", screen)
	}
}

// Inside tmux the reasoning is different, and the report has to show it.
func TestDiagnostics_TmuxIsReportedWithItsOwnReasons(t *testing.T) {
	screen := diagnosticsScreen(t, 115, 44, func(a *App) {
		a.caps.InTmux = true
		a.caps.TmuxOuter = "Konsole 26.08.1"
		a.caps.TmuxFeatures = "RGB,sixel,title"
		a.caps.TmuxSixel = true
		a.caps.Best, a.proto = termimg.Sixel, termimg.Sixel
	})
	for _, want := range []string{"TMUX", "outer terminal", "RGB,sixel,title", "passthrough"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the tmux section is missing %q:\n%s", want, screen)
		}
	}
}

// A terminal that was never asked must not be described as if it had
// answered.
func TestDiagnostics_NoTerminalSaysSoRatherThanInventing(t *testing.T) {
	screen := diagnosticsScreen(t, 115, 40, func(a *App) {
		a.caps = termimg.Caps{}
		a.proto, a.autoTier = termimg.Cells, true
	})
	if !strings.Contains(screen, "nothing") {
		t.Errorf("a terminal that said nothing is not described as such:\n%s", screen)
	}
	if strings.Contains(screen, "Konsole") {
		t.Errorf("the report invented a terminal:\n%s", screen)
	}
	// And the assumed cell size has to be marked as assumed.
	if !strings.Contains(screen, "assumed") {
		t.Errorf("a guessed cell size is stated as a fact:\n%s", screen)
	}
}

// What the machine will do with the conversion, because "why is this slow" is
// a question about these numbers.
func TestDiagnostics_SaysWhatTheConversionWillDo(t *testing.T) {
	screen := diagnosticsScreen(t, 115, 40, func(*App) {})
	for _, want := range []string{"CONVERSION", "cpus", "workers", "encoded at once"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the report is missing %q:\n%s", want, screen)
		}
	}
}

// A short window scrolls rather than hiding the rest without saying so.
func TestDiagnostics_AShortWindowScrolls(t *testing.T) {
	short := diagnosticsScreen(t, 115, 18, func(*App) {})
	if !strings.Contains(short, "of") || !strings.Contains(short, "lines") {
		t.Errorf("a short window does not say there is more:\n%s", short)
	}
	scrolled := diagnosticsScreen(t, 115, 18, func(a *App) { a.diagI = 12 })
	if short == scrolled {
		t.Errorf("scrolling changed nothing:\n%s", scrolled)
	}
	// Scrolling past the end stops at it rather than emptying the screen.
	far := diagnosticsScreen(t, 115, 18, func(a *App) { a.diagI = 9999 })
	if strings.TrimSpace(lines(far)[8]) == "" && strings.TrimSpace(lines(far)[10]) == "" {
		t.Errorf("scrolling past the end left the screen blank:\n%s", far)
	}
}

func TestDiagnostics_StaysInsideTheTerminal(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"60x18", 60, 18}, {"80x24", 80, 24}, {"115x32", 115, 32}, {"200x50", 200, 50}} {
		t.Run(size.name, func(t *testing.T) {
			screen := diagnosticsScreen(t, size.w, size.h, func(*App) {})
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
			if !strings.Contains(rows[size.h-1], "esc back") {
				t.Errorf("there is no way back on the key bar: %q", rows[size.h-1])
			}
		})
	}
}

// Opening it from a screen and leaving goes back to that screen, not to
// somewhere arbitrary.
func TestDiagnostics_EscapeGoesBackWhereItCameFrom(t *testing.T) {
	root := t.TempDir()
	writePage(t, root+"/Vol01/001.jpg")
	sim, stop := runUI(t, root+"/Vol01", 115, 32)
	defer stop()
	waitFor(t, sim, "QUALITY")

	sim.InjectKey(tcell.KeyRune, '?', tcell.ModNone)
	waitFor(t, sim, "HOW THAT WAS DECIDED")
	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitFor(t, sim, "QUALITY")

	// And from the browser it goes back to the browser.
	sim.InjectKey(tcell.KeyLeft, 0, tcell.ModNone)
	waitFor(t, sim, "BROWSE")
	sim.InjectKey(tcell.KeyRune, '?', tcell.ModNone)
	waitFor(t, sim, "RENDERER")
	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	waitFor(t, sim, "BROWSE")
}
