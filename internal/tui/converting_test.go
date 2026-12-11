package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
)

// The converting screen is up for as long as the work takes, which on a real
// volume is long enough to be read and on a test fixture is a few
// milliseconds. Racing a conversion to catch it mid-flight would be the same
// mistake three other tests here already made, so the screen is drawn from a
// state built directly: it is a function of that state and nothing else.

func convertingScreen(t *testing.T, w, h int, setup func(*App)) string {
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
		animate: true,
		state:   stateConverting,
		started: time.Now().Add(-42 * time.Second),
		queue: []queueItem{
			{name: "Vol01", pages: 148, state: queueWritten, done: 148},
			{name: "Vol02", pages: 140, state: queueRunning, done: 84},
			{name: "Vol03", pages: 124},
		},
		progress: core.Progress{
			Volume: 2, Volumes: 3, VolumeName: "Vol02", Page: 84, Pages: 140,
		},
	}
	setup(a)
	a.draw()
	return screenText(sim)
}

func TestConverting_SaysWhereTheRunHasGot(t *testing.T) {
	screen := convertingScreen(t, 115, 32, func(*App) {})
	for _, want := range []string{
		"CONVERTING", "QUEUE", "Vol01", "Vol02", "Vol03",
		"done", "84/140", "queued", "elapsed", "left", "total", "esc", "a animation",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the converting screen is missing %q:\n%s", want, screen)
		}
	}
	// Two bars with their own numbers: this file, and the whole run.
	if !strings.Contains(screen, "page 84 / 140") {
		t.Errorf("the volume's progress is not spelled out:\n%s", screen)
	}
	if !strings.Contains(screen, "232 / 412 pages") {
		t.Errorf("the run's progress is not spelled out:\n%s", screen)
	}
}

// A volume that could not be written says so while the run is still going.
// Showing it as done is the screen telling the reader they have a book they
// do not have.
func TestConverting_AFailedVolumeIsNotShownAsDone(t *testing.T) {
	screen := convertingScreen(t, 115, 32, func(a *App) {
		a.queue[0].state = queueFailed
	})
	if !strings.Contains(screen, "failed") {
		t.Errorf("a volume that could not be written is not marked:\n%s", screen)
	}
	if strings.Count(screen, "done") > 0 {
		t.Errorf("the failed volume is still described as done:\n%s", screen)
	}
}

// One left alone because its file was already there is not a failure.
func TestConverting_AnExistingFileIsNotAFailure(t *testing.T) {
	screen := convertingScreen(t, 115, 32, func(a *App) {
		a.queue[0].state = queueExists
	})
	if !strings.Contains(screen, "there") {
		t.Errorf("a volume left alone is not described:\n%s", screen)
	}
	if strings.Contains(screen, "failed") {
		t.Errorf("a volume left alone was called a failure:\n%s", screen)
	}
}

// The estimate is the rate so far, and it has to be marked as an estimate.
func TestConverting_TheTimeLeftIsOfferedAsAnEstimate(t *testing.T) {
	screen := convertingScreen(t, 115, 32, func(*App) {})
	if !strings.Contains(screen, "~") {
		t.Errorf("the time left is stated as a fact:\n%s", screen)
	}
	if !strings.Contains(screen, "elapsed 00:42") {
		t.Errorf("the elapsed time is wrong:\n%s", screen)
	}
}

// Nothing is known yet at the very start, and the screen must not divide by
// it or invent a figure.
func TestConverting_TheFirstMomentHasNoEstimate(t *testing.T) {
	screen := convertingScreen(t, 115, 32, func(a *App) {
		a.started = time.Now()
		a.queue = []queueItem{{name: "Vol01", pages: 148, state: queueRunning}}
		a.progress = core.Progress{Volume: 1, Volumes: 1, VolumeName: "Vol01", Pages: 148}
	})
	if strings.Contains(screen, "Inf") || strings.Contains(screen, "NaN") {
		t.Errorf("the screen divided by nothing:\n%s", screen)
	}
	if !strings.Contains(screen, "QUEUE") {
		t.Errorf("the screen did not draw:\n%s", screen)
	}
}

// Turning the animation off says so, because a still picture otherwise looks
// like a program that has stopped.
func TestConverting_TurningTheAnimationOffSaysSo(t *testing.T) {
	on := convertingScreen(t, 115, 32, func(*App) {})
	off := convertingScreen(t, 115, 32, func(a *App) { a.animate = false })
	if !strings.Contains(off, "(off)") {
		t.Errorf("the key bar does not say the animation is off:\n%s", off)
	}
	if strings.Contains(on, "(off)") {
		t.Errorf("the key bar says off while it is on:\n%s", on)
	}
}

// The same rule as every other screen.
func TestConverting_StaysInsideTheTerminal(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h int
	}{{"60x18", 60, 18}, {"80x24", 80, 24}, {"115x32", 115, 32}, {"200x50", 200, 50}} {
		t.Run(size.name, func(t *testing.T) {
			screen := convertingScreen(t, size.w, size.h, func(*App) {})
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
				t.Errorf("there is no way to cancel on the key bar: %q", rows[size.h-1])
			}
			for _, want := range []string{"QUEUE", "total"} {
				if !strings.Contains(screen, want) {
					t.Errorf("%s is missing at %dx%d:\n%s", want, size.w, size.h, screen)
				}
			}
		})
	}
}

// A long queue scrolls to keep the volume being written on screen, or a run
// of thirty volumes shows the first few for ever.
func TestConverting_TheQueueFollowsTheVolumeBeingWritten(t *testing.T) {
	screen := convertingScreen(t, 115, 24, func(a *App) {
		a.queue = nil
		for i := 1; i <= 30; i++ {
			q := queueItem{name: "Volume " + string(rune('A'+i%26)) + string(rune('0'+i%10)), pages: 20}
			switch {
			case i < 25:
				q.state, q.done = queueWritten, 20
			case i == 25:
				q.state, q.done = queueRunning, 7
			}
			a.queue = append(a.queue, q)
		}
		a.progress = core.Progress{Volume: 25, Volumes: 30, VolumeName: a.queue[24].name, Page: 7, Pages: 20}
	})
	if !strings.Contains(screen, "7/20") {
		t.Errorf("the volume being written is not on screen:\n%s", screen)
	}
}

// The state the core reports has to land in the queue, including what became
// of a volume after it stopped being the current one.
func TestConverting_TheQueueTakesWhatTheCoreReports(t *testing.T) {
	a := &App{
		queue: []queueItem{
			{name: "Vol01", pages: 10},
			{name: "Vol02", pages: 20},
		},
	}
	a.onProgress(core.Progress{Volume: 1, Volumes: 2, VolumeName: "Vol01", Page: 4, Pages: 10})
	if a.queue[0].state != queueRunning || a.queue[0].done != 4 {
		t.Errorf("progress did not reach the queue: %+v", a.queue[0])
	}
	if got := a.pagesWritten(); got != 4 {
		t.Errorf("pages written = %d, want 4", got)
	}

	a.onVolumeDone("Vol01", nil)
	if a.queue[0].state != queueWritten {
		t.Errorf("the finished volume is %v", a.queue[0].state)
	}
	if got := a.pagesWritten(); got != 10 {
		t.Errorf("a finished volume counts %d of its 10 pages", got)
	}

	a.onVolumeDone("Vol02", &core.Skipped{Kind: core.SkipVolume, Volume: "Vol02"})
	if a.queue[1].state != queueFailed {
		t.Errorf("the failed volume is %v", a.queue[1].state)
	}
	if got, want := a.pagesWritten(), 30; got != want {
		t.Errorf("pages accounted for = %d, want %d — a volume that failed is "+
			"still behind us", got, want)
	}
}
