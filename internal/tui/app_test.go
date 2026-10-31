package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// The interface is driven through a simulation screen, so these run anywhere —
// no terminal, no display. They guard the things a user would notice
// immediately: that it starts, that it reflects the source it was given, and
// that it does not wedge.

func writePage(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, 120, 170))
	for y := 0; y < 170; y++ {
		for x := 0; x < 120; x++ {
			v := uint8(255)
			if (x/6+y/6)%2 == 0 {
				v = 60
			}
			img.SetGray(x, y, color.Gray{Y: v})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// screenText flattens the simulation screen into lines of text.
func screenText(s tcell.SimulationScreen) string {
	drawMu.Lock()
	defer drawMu.Unlock()
	cells, w, h := s.GetContents()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := cells[y*w+x].Runes
			if len(r) == 0 || r[0] == 0 {
				b.WriteByte(' ')
				continue
			}
			b.WriteRune(r[0])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// runUI starts the interface on a simulation screen and returns a function
// that stops it. The caller injects keys and reads the screen in between.
func runUI(t *testing.T, source string, w, h int) (tcell.SimulationScreen, func()) {
	t.Helper()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatal(err)
	}
	sim.SetSize(w, h)

	// Read the screen only after a repaint has completed: tcell's simulation
	// screen is not safe to read while it is being drawn.
	painted := make(chan struct{}, 64)
	drawHook = func() {
		select {
		case painted <- struct{}{}:
		default:
		}
	}
	drawn = painted

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- RunWith(ctx, sim, source) }()

	return sim, func() {
		cancel()
		sim.InjectKey(tcell.KeyRune, 'q', tcell.ModNone)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("the interface did not exit within three seconds")
		}
		drawHook = nil
		sim.Fini()
	}
}

// drawn carries a signal each time the interface finishes a repaint.
var drawn chan struct{}

func waitFor(t *testing.T, sim tcell.SimulationScreen, want string) string {
	t.Helper()
	return waitForAny(t, sim, want)
}

// waitForAny waits until the screen shows one of several things. Work that
// happens off the event loop — describing a folder — settles into more than
// one outcome, and a test that can only wait for the happy one times out on
// the others.
func waitForAny(t *testing.T, sim tcell.SimulationScreen, wants ...string) string {
	t.Helper()
	return waitUntil(t, fmt.Sprintf("any of %q", wants), sim, func(screen string) bool {
		for _, want := range wants {
			if strings.Contains(screen, want) {
				return true
			}
		}
		return false
	})
}

// waitUntil waits for a condition rather than for a word.
//
// A heading appears on the first frame; what it is a heading for arrives when
// the worker behind it has finished. A test that waits for the heading and
// then asserts about the content is a test that races the disk, and it passes
// until the machine is busy.
func waitUntil(t *testing.T, what string, sim tcell.SimulationScreen, ok func(string) bool) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		select {
		case <-drawn:
		case <-time.After(20 * time.Millisecond):
		}
		last = screenText(sim)
		if ok(last) {
			return last
		}
	}
	t.Errorf("screen never showed %s; last state:\n%s", what, last)
	return last
}

// blockGlyphs counts the Block Elements on screen, which is how a test sees
// that a picture was drawn without knowing what the picture is.
func blockGlyphs(screen string) int {
	n := 0
	for _, r := range screen {
		if r >= 0x2580 && r <= 0x259F {
			n++
		}
	}
	return n
}

func TestTUI_ShowsThePlanForTheGivenSource(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	for i := 1; i <= 4; i++ {
		writePage(t, filepath.Join(manga, "00"+string(rune('0'+i))+".jpg"))
	}

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()

	got := waitFor(t, sim, "Kotaro")
	for _, want := range []string{"SOURCE", "VOLUMES", "PAGES", "QUALITY", "OUTPUT", "4 pages"} {
		if !strings.Contains(got, want) {
			t.Errorf("the plan screen is missing %q:\n%s", want, got)
		}
	}
}

func TestTUI_QualityKeysSwitchTheProfile(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "QUALITY")

	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone)
	got := waitFor(t, sim, "◉ Compact")
	if strings.Contains(got, "◉ Original") {
		t.Error("two profiles are marked as selected at once")
	}

	sim.InjectKey(tcell.KeyRune, '1', tcell.ModNone)
	waitFor(t, sim, "◉ Original")
}

func TestTUI_SpaceTogglesAVolume(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Series")
	writePage(t, filepath.Join(manga, "Vol01", "001.jpg"))
	writePage(t, filepath.Join(manga, "Vol02", "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "selected 2 of 2")

	sim.InjectKey(tcell.KeyRune, ' ', tcell.ModNone)
	waitFor(t, sim, "selected 1 of 2")
}

// A window smaller than the layout needs must say so rather than draw nonsense.
func TestTUI_TooSmallWindowSaysSo(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 40, 10)
	defer stop()

	waitFor(t, sim, "too small")
}

// Starting with no source opens the browser rather than failing.
func TestTUI_StartsOnTheBrowserWithoutASource(t *testing.T) {
	sim, stop := runUI(t, "", 120, 32)
	defer stop()
	waitFor(t, sim, "OPEN")
}

// writeBroken leaves a file with the right name and nothing in it, which is
// what a download that stopped half way leaves behind.
func writeBroken(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// stubbornScreen refuses to take an event until it has refused a given number
// of times, which is what a full event queue looks like from the outside.
type stubbornScreen struct {
	tcell.Screen
	mu    sync.Mutex
	fails int
	got   []tcell.Event
}

func (s *stubbornScreen) PostEvent(ev tcell.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fails > 0 {
		s.fails--
		return errors.New("event queue is full")
	}
	s.got = append(s.got, ev)
	return nil
}

func (s *stubbornScreen) delivered() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got)
}

// The event that says a run has finished cannot be dropped: a lost one leaves
// the interface on the converting screen for ever, with the work done and
// nothing moving. Found under the race detector, where the event loop drains
// slowly enough for the queue to fill.
func TestPostKeepsTryingUntilTheEventLands(t *testing.T) {
	s := &stubbornScreen{fails: 20}
	start := time.Now()
	post(s, &doneEvent{})
	if n := s.delivered(); n != 1 {
		t.Fatalf("the event was delivered %d times, want once", n)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("it took %v to get one event through twenty refusals", d)
	}
}

// And it gives up rather than blocking for ever: by then either the queue has
// drained or there is no interface left to tell.
func TestPostGivesUpOnAScreenThatIsGone(t *testing.T) {
	s := &stubbornScreen{fails: 1 << 30}
	done := make(chan struct{})
	go func() { post(s, &doneEvent{}); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("post never returned on a screen that never takes anything")
	}
	if n := s.delivered(); n != 0 {
		t.Errorf("%d events were delivered to a screen that refused them all", n)
	}
}
