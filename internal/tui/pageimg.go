package tui

import (
	"bytes"
	"image"
	"sync"

	"github.com/CtrlPy/manga2pdf/internal/core"
)

// The preview needs the page itself, not a thumbnail of it. Reading a scan
// and decoding it is tens of milliseconds, and reading one out of an archive
// is more, so it happens on a worker and the screen draws what it has.
//
// One page at a time: the reader is looking at one, and a request for another
// replaces the one waiting rather than queueing behind it. Holding the last
// one decoded is what makes zooming and switching renderer instant, since
// both redraw from the same decoded image.
type pageLoader struct {
	mu     sync.Mutex
	key    string // the page currently held
	img    image.Image
	err    error
	asked  string // the page being worked on
	want   chan core.Page
	ready  func()
	closed bool
}

func newPageLoader(ready func()) *pageLoader {
	l := &pageLoader{want: make(chan core.Page, 1), ready: ready}
	go l.worker()
	return l
}

func pageKey(p core.Page) string { return p.Path + "\x00" + p.Rel }

// get returns the decoded page if it is to hand, and otherwise asks for it.
// The third result says whether there is an answer yet; until there is, the
// screen says so rather than waiting.
func (l *pageLoader) get(p core.Page) (image.Image, error, bool) {
	key := pageKey(p)
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, nil, false
	}
	if l.key == key {
		img, err := l.img, l.err
		l.mu.Unlock()
		return img, err, true
	}
	if l.asked == key {
		l.mu.Unlock()
		return nil, nil, false
	}
	l.asked = key
	l.mu.Unlock()

	// Replace whatever was waiting: it is a page nobody is looking at now.
	select {
	case <-l.want:
	default:
	}
	select {
	case l.want <- p:
	default:
	}
	return nil, nil, false
}

func (l *pageLoader) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	close(l.want)
}

func (l *pageLoader) worker() {
	for p := range l.want {
		img, err := decodePage(p)
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return
		}
		l.key, l.img, l.err = pageKey(p), img, err
		if l.asked == l.key {
			l.asked = ""
		}
		l.mu.Unlock()
		if l.ready != nil {
			l.ready()
		}
	}
}

func decodePage(p core.Page) (image.Image, error) {
	raw, err := core.ReadPage(p)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return img, nil
}
