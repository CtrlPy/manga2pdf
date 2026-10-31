package tui

import (
	"context"
	"sync"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
)

// The browser describes the folder under the cursor: what volumes are in it
// and what PDFs it would produce. Working that out means walking the folder,
// which takes anything from no time at all to seconds on a library kept on a
// network share — so it never happens on the event loop.
//
// The rules this exists to keep:
//
//   - moving the cursor returns immediately, always;
//   - a folder is only walked once the cursor has rested on it, so running
//     down a listing costs nothing;
//   - one walk at a time, and it stops the moment the cursor leaves, so a
//     wrong turn into a huge folder does not keep a core busy;
//   - an answer that arrives after the cursor has moved is thrown away rather
//     than shown, because it describes somewhere else;
//   - an answer stops being trusted once it is old, and never at all once the
//     source has changed under it, because what the browser shows is also what
//     gets converted;
//   - what is remembered is bounded.
//
// One walk at a time is a property of the shape rather than of the timing:
// a single worker owns the walking, so there is nowhere for a second one to
// come from. Cancelling an abandoned walk only ends it sooner — core.Scan
// notices between directories, not inside one.
type scanner struct {
	// scan is the walk itself, replaced in tests.
	scan func(context.Context, string) (*core.Plan, error)
	// notify asks for a repaint when an answer lands.
	notify func()
	// delay is how long the cursor rests before a walk starts.
	delay time.Duration
	// fresh is how long an answer is trusted for.
	fresh time.Duration
	// base is the interface's own context: every walk hangs off it, so
	// quitting ends them.
	base context.Context

	// wake carries "the cursor moved" to the worker. It holds one signal: a
	// second one before the first is read says nothing new.
	wake chan struct{}
	quit chan struct{}

	mu      sync.Mutex
	done    map[string]scanned // answers, the good and the bad alike
	order   []string           // oldest first, for eviction
	want    string             // the path the cursor is on
	seq     uint64             // which question is current
	since   time.Time          // when the current attempt started
	running bool
	cancel  context.CancelFunc
	closed  bool
}

// scanState is what the browser knows about a folder right now. The pane draws
// a different thing for each, so these are what it switches on rather than a
// nil check on the plan.
type scanState int

const (
	scanNone    scanState = iota // nothing is being asked about
	scanWaiting                  // the cursor has not rested long enough yet
	scanRunning                  // being walked
	scanReady                    // described
	scanFailed                   // there is nothing here to convert
)

// scanned is one answer.
type scanned struct {
	state scanState
	plan  *core.Plan
	err   error
	// since is when the attempt started, so a folder that is taking a while
	// can say so instead of looking stuck.
	since time.Time
	// taken is when the answer landed, which is what its age is measured from.
	taken time.Time
}

// maxRemembered bounds the plans held at once. A folder of volumes runs to
// tens of entries, so this covers walking a listing and stepping back out,
// while never growing with the length of the session.
const maxRemembered = 64

// scanRest is how long the cursor rests before its folder is walked. Key
// auto-repeat delivers rows every thirty milliseconds or so, so at this length
// holding an arrow key through a listing starts nothing at all, while a
// deliberate stop is answered straight away.
const scanRest = 120 * time.Millisecond

// scanFresh is how long an answer is shown for. The cache is there so that
// moving down a listing and back up again does not walk the same folders
// twice, and that happens in seconds — half a minute covers it completely.
// Past that the folder is walked again so the pane is describing the disk
// rather than a memory of it.
//
// This is about what is on screen. What is converted is guarded by the plan
// itself: adopt refuses one whose source has changed, however recently it was
// made. A lifetime alone would only have bounded the mistake.
const scanFresh = 30 * time.Second

func newScanner(base context.Context, notify func()) *scanner {
	if base == nil {
		base = context.Background()
	}
	s := &scanner{
		scan:   core.Scan,
		notify: notify,
		delay:  scanRest,
		fresh:  scanFresh,
		base:   base,
		wake:   make(chan struct{}, 1),
		quit:   make(chan struct{}),
		done:   map[string]scanned{},
	}
	go s.worker()
	return s
}

// look reports what is known about path and, if that is nothing, arranges for
// it to be found out. The event loop calls it on every repaint, and it returns
// without waiting for anything.
func (s *scanner) look(path string) scanned {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return scanned{}
	}
	if s.stale(path) {
		// An answer that has aged out is no answer: ask again from scratch.
		s.forget(path)
		if s.want == path {
			s.want = ""
		}
	}
	if s.want != path {
		// The cursor has moved: whatever is being walked has stopped being the
		// question being asked.
		s.want, s.since = path, time.Now()
		s.stop()
		if path != "" {
			s.nudge()
		}
	}
	if path == "" {
		return scanned{}
	}
	if got, ok := s.done[path]; ok {
		return got
	}
	st := scanWaiting
	if s.running {
		st = scanRunning
	}
	return scanned{state: st, since: s.since}
}

// adopt hands a finished plan over and forgets it. Ownership moves rather than
// being shared: the plan screen edits what it is given — which volumes are
// ticked, where the PDFs go — and the browser must not be left holding the
// same structure.
//
// It refuses a plan whose source has changed since it was made. That is the
// guarantee that matters here: what the browser hands over is what gets
// converted, so a volume that grew while it was being looked at must be
// described again rather than converted as it was. Forgetting it makes the
// next look walk the folder, and the open completes on the new answer.
func (s *scanner) adopt(path string) *core.Plan {
	s.mu.Lock()
	defer s.mu.Unlock()
	got, ok := s.done[path]
	fresh := ok && got.state == scanReady && got.plan != nil &&
		!s.stale(path) && !got.plan.Stale()
	if !fresh {
		if ok {
			s.forget(path)
			if s.want == path {
				s.want = ""
			}
		}
		return nil
	}
	s.forget(path)
	if s.want == path {
		s.want = ""
	}
	return got.plan
}

// close stops the scanner. It returns without waiting for a walk to finish:
// cancelling is enough, and quitting must never wait on the disk.
func (s *scanner) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.stop()
	close(s.quit)
	s.done = map[string]scanned{}
	s.order = nil
}

// worker is the one goroutine that walks folders.
func (s *scanner) worker() {
	for {
		select {
		case <-s.quit:
			return
		case <-s.wake:
		}
		if !s.rest() {
			return
		}
		s.describe()
	}
}

// rest waits out the debounce, starting it over each time the cursor moves
// again. It reports whether to carry on.
func (s *scanner) rest() bool {
	if s.delay <= 0 {
		return true
	}
	t := time.NewTimer(s.delay)
	defer t.Stop()
	for {
		select {
		case <-s.quit:
			return false
		case <-s.wake:
			t.Reset(s.delay)
		case <-t.C:
			return true
		}
	}
}

// describe walks whatever the cursor is on and files the answer, unless the
// cursor moved while it was working.
func (s *scanner) describe() {
	s.mu.Lock()
	path, seq := s.want, s.seq
	_, known := s.done[path]
	if s.closed || path == "" || known {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(s.base)
	s.cancel, s.running, s.since = cancel, true, time.Now()
	s.mu.Unlock()

	plan, err := s.scan(ctx, path)
	cancel()

	s.mu.Lock()
	s.running, s.cancel = false, nil
	if s.closed || s.seq != seq {
		// The cursor moved while this was running, so the walk was cut short
		// and its answer describes a folder nobody is looking at. Filing it
		// would caption the wrong one.
		s.mu.Unlock()
		return
	}
	got := scanned{state: scanReady, plan: plan, taken: time.Now()}
	if err != nil {
		got = scanned{state: scanFailed, err: err, taken: got.taken}
	}
	s.remember(path, got)
	s.mu.Unlock()

	if s.notify != nil {
		s.notify()
	}
}

// nudge tells the worker the cursor moved. The caller holds the lock.
func (s *scanner) nudge() {
	select {
	case s.wake <- struct{}{}:
	default: // a signal is already waiting; it says the same thing
	}
}

// stop ends the walk in flight and retires its answer. The caller holds the
// lock.
func (s *scanner) stop() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.seq++ // whatever is still running now answers a question nobody asked
}

// stale reports whether what is remembered about a path has aged out. The
// caller holds the lock.
func (s *scanner) stale(path string) bool {
	if s.fresh <= 0 {
		return false
	}
	got, ok := s.done[path]
	return ok && time.Since(got.taken) > s.fresh
}

// remember files an answer, dropping the oldest once the bound is reached. The
// caller holds the lock.
func (s *scanner) remember(path string, got scanned) {
	if _, ok := s.done[path]; !ok {
		s.order = append(s.order, path)
	}
	s.done[path] = got
	for len(s.order) > maxRemembered {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.done, oldest)
	}
}

// forget drops one answer. The caller holds the lock.
func (s *scanner) forget(path string) {
	delete(s.done, path)
	for i, p := range s.order {
		if p == path {
			s.order = append(s.order[:i], s.order[i+1:]...)
			return
		}
	}
}
