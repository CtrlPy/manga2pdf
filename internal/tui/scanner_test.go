package tui

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
)

// The browser shows what is inside the folder under the cursor. Working that
// out means walking the folder, and the one thing that must never happen is
// the cursor waiting for it: a list that stutters while it thinks is a list
// nobody can use.

func planFor(path string) *core.Plan {
	return &core.Plan{Source: path, Volumes: []core.Volume{{Name: path}}}
}

// waitState polls until the scanner reaches a state, the way a repaint would.
func waitState(t *testing.T, s *scanner, path string, want scanState) scanned {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var got scanned
	for time.Now().Before(deadline) {
		got = s.look(path)
		if got.state == want {
			return got
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s stayed in state %v, want %v", path, got.state, want)
	return got
}

// Moving the cursor must return at once, however long the folder takes to
// walk.
func TestScanner_LookingNeverWaitsForTheScan(t *testing.T) {
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
		return planFor(path), nil
	}
	defer s.close()

	start := time.Now()
	for i := 0; i < 200; i++ {
		s.look(fmt.Sprintf("/m/%d", i))
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("200 cursor moves took %v — the list waits on the scan", d)
	}
}

// Holding an arrow key walks a whole folder. Scanning every row it passes
// through would spend the machine on answers nobody stopped to read.
func TestScanner_PassingThroughAFolderStartsNoScan(t *testing.T) {
	var started atomic.Int64
	s := newScanner(context.Background(), func() {})
	s.delay = 80 * time.Millisecond
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		started.Add(1)
		return planFor(path), nil
	}
	defer s.close()

	for i := 0; i < 40; i++ {
		s.look(fmt.Sprintf("/m/%d", i))
		time.Sleep(time.Millisecond)
	}
	if n := started.Load(); n != 0 {
		t.Errorf("%d scans started while the cursor was moving, want none", n)
	}
	waitState(t, s, "/m/39", scanReady)
	if n := started.Load(); n != 1 {
		t.Errorf("%d scans ran in total, want 1 — only the row rested on", n)
	}
}

// A result that arrives after the cursor has moved describes somewhere else.
// Showing it would caption one folder with another folder's contents.
func TestScanner_AResultForSomewhereElseIsNeverShown(t *testing.T) {
	release := make(chan struct{})
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		if path == "/slow" {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return planFor(path), nil
	}
	defer s.close()

	s.look("/slow")
	time.Sleep(20 * time.Millisecond)
	s.look("/quick")
	close(release)

	got := waitState(t, s, "/quick", scanReady)
	if got.plan.Source != "/quick" {
		t.Errorf("the pane shows %q while the cursor is on /quick", got.plan.Source)
	}
	// And the abandoned answer was not quietly filed away either.
	if st := s.look("/slow"); st.state == scanReady {
		t.Error("the abandoned scan's result was remembered as if it had been wanted")
	}
}

// The walk itself has to stop when nobody is waiting for it, or a wrong turn
// into a large folder keeps a core busy for as long as it takes.
func TestScanner_AbandonedScansAreCancelled(t *testing.T) {
	cancelled := make(chan struct{}, 1)
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		if path == "/huge" {
			<-ctx.Done()
			cancelled <- struct{}{}
			return nil, ctx.Err()
		}
		return planFor(path), nil
	}
	defer s.close()

	s.look("/huge")
	waitState(t, s, "/huge", scanRunning)
	s.look("/elsewhere")

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Error("the walk kept going after the cursor left the folder")
	}
}

// Only ever one at a time: a browse session must not turn into a fan-out of
// walks over the disk.
func TestScanner_OnlyOneScanRunsAtATime(t *testing.T) {
	var live, peak atomic.Int64
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		n := live.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		live.Add(-1)
		return planFor(path), nil
	}
	defer s.close()

	for i := 0; i < 60; i++ {
		s.look(fmt.Sprintf("/m/%d", i))
		time.Sleep(time.Millisecond)
	}
	waitState(t, s, "/m/59", scanReady)
	if p := peak.Load(); p > 1 {
		t.Errorf("%d scans ran at once, want at most 1", p)
	}
}

// Moving down a list and back up again is the commonest thing a reader does.
// It must not walk the same folders twice.
func TestScanner_AFolderAlreadySeenIsNotWalkedAgain(t *testing.T) {
	var runs atomic.Int64
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		runs.Add(1)
		return planFor(path), nil
	}
	defer s.close()

	for _, p := range []string{"/a", "/b", "/a", "/b", "/a"} {
		waitState(t, s, p, scanReady)
	}
	if n := runs.Load(); n != 2 {
		t.Errorf("walked %d times over two folders, want 2", n)
	}
}

// A folder with nothing in it is an answer too, and remembering it stops the
// pane from asking again every time the cursor passes.
func TestScanner_FailuresAreRememberedToo(t *testing.T) {
	var runs atomic.Int64
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		runs.Add(1)
		return nil, errors.New("no images found")
	}
	defer s.close()

	got := waitState(t, s, "/empty", scanFailed)
	if got.err == nil {
		t.Error("the failure came back without a reason to show")
	}
	s.look("/empty")
	if n := runs.Load(); n != 1 {
		t.Errorf("the empty folder was walked %d times, want 1", n)
	}
}

// What the browser remembers has to stay bounded: a long session through a
// large library may not accumulate every plan it has ever built.
func TestScanner_WhatIsRememberedStaysBounded(t *testing.T) {
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		return planFor(path), nil
	}
	defer s.close()

	for i := 0; i < maxRemembered*2; i++ {
		waitState(t, s, fmt.Sprintf("/m/%d", i), scanReady)
	}
	s.mu.Lock()
	n := len(s.done)
	s.mu.Unlock()
	if n > maxRemembered {
		t.Errorf("the scanner is holding %d plans, more than its bound of %d", n, maxRemembered)
	}
}

// Taking a plan hands it over: the browser must not keep a pointer to
// something the plan screen then edits underneath it.
func TestScanner_AnAdoptedPlanIsNoLongerHeld(t *testing.T) {
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		return planFor(path), nil
	}
	defer s.close()

	waitState(t, s, "/a", scanReady)
	plan := s.adopt("/a")
	if plan == nil {
		t.Fatal("adopt returned nothing for a folder that had been scanned")
	}
	if s.adopt("/a") != nil {
		t.Error("the same plan was handed over twice")
	}
	if st := s.look("/a"); st.state == scanReady {
		t.Error("the scanner still holds a plan it handed over")
	}
}

// Closing has to stop the worker even while a scan is running, so quitting
// the interface does not wait on a folder walk.
func TestScanner_CloseStopsAScanInFlight(t *testing.T) {
	stopped := make(chan struct{}, 1)
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		<-ctx.Done()
		stopped <- struct{}{}
		return nil, ctx.Err()
	}
	s.look("/huge")
	waitState(t, s, "/huge", scanRunning)

	done := make(chan struct{})
	go func() { s.close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("close did not return while a scan was in flight")
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Error("the scan kept going after the scanner was closed")
	}
}

// The notification is what gets the pane repainted; without it a finished scan
// sits unseen until the next keystroke.
func TestScanner_AFinishedScanAsksForARepaint(t *testing.T) {
	var mu sync.Mutex
	n := 0
	s := newScanner(context.Background(), func() { mu.Lock(); n++; mu.Unlock() })
	s.delay = 0
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		return planFor(path), nil
	}
	defer s.close()

	waitState(t, s, "/a", scanReady)
	mu.Lock()
	got := n
	mu.Unlock()
	if got == 0 {
		t.Error("the scan finished without asking for a repaint")
	}
}

// What the pane shows is what the next screen converts. An answer kept long
// enough for a download to have finished behind it would convert the volume as
// it was, missing the pages that arrived since — so answers go out of date.
func TestScanner_AnswersGoOutOfDate(t *testing.T) {
	var runs atomic.Int64
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.fresh = 40 * time.Millisecond
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		runs.Add(1)
		return planFor(path), nil
	}
	defer s.close()

	waitState(t, s, "/a", scanReady)
	if n := runs.Load(); n != 1 {
		t.Fatalf("walked %d times, want 1", n)
	}
	time.Sleep(80 * time.Millisecond)
	waitState(t, s, "/a", scanReady)
	if n := runs.Load(); n != 2 {
		t.Errorf("an answer older than its lifetime was shown again: %d walks", n)
	}
}

// And an answer that has aged out is not handed over to be converted either.
func TestScanner_AnOldPlanIsNotAdopted(t *testing.T) {
	s := newScanner(context.Background(), func() {})
	s.delay = 0
	s.fresh = 30 * time.Millisecond
	s.scan = func(ctx context.Context, path string) (*core.Plan, error) {
		return planFor(path), nil
	}
	defer s.close()

	waitState(t, s, "/a", scanReady)
	time.Sleep(60 * time.Millisecond)
	if s.adopt("/a") != nil {
		t.Error("a description old enough to be wrong was converted from")
	}
}
