package tui

import (
	"os"
	"sync"

	"github.com/CtrlPy/manga2pdf/internal/core"
)

// Every row in the listing says what is inside it before anything is walked:
// how many folders or pages lie directly in a directory, or how big an archive
// is. That is one directory read per row, not a walk — the walk belongs to the
// row under the cursor and lives in the scanner.
//
// Like thumbnails, these are worked out on a single worker and cached, and
// only for the rows actually on screen. A listing of a thousand entries costs
// what the few dozen visible ones cost.
type shapeCache struct {
	mu      sync.Mutex
	known   map[string]shape
	order   []string // oldest first, for eviction
	pending map[string]bool
	want    chan string
	ready   func()
	closed  bool
}

// shape is the cheap description of one row.
type shape struct {
	// folders is how many sub-folders are directly inside, each of which Scan
	// would offer as a volume.
	folders int
	// pages is how many images lie directly inside.
	pages int
	// bytes is the size of an archive; a directory's size is not asked for,
	// because that would mean walking it.
	bytes int64
}

// maxShapes bounds what the listing remembers. A row costs a handful of words,
// so this is small in memory and large compared with any listing a reader
// moves through in one session.
const maxShapes = 4096

func newShapeCache(ready func()) *shapeCache {
	c := &shapeCache{
		known:   map[string]shape{},
		pending: map[string]bool{},
		want:    make(chan string, 64),
		ready:   ready,
	}
	go c.worker()
	return c
}

// get returns a row's shape if it is known, and otherwise asks for it. The
// caller draws the row without it in the meantime rather than waiting.
func (c *shapeCache) get(path string) (shape, bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return shape{}, false
	}
	s, ok := c.known[path]
	if ok || c.pending[path] {
		c.mu.Unlock()
		return s, ok
	}
	c.pending[path] = true
	c.mu.Unlock()

	select {
	case c.want <- path:
	default:
		// The queue is full; the row will ask again on the next repaint.
		c.mu.Lock()
		delete(c.pending, path)
		c.mu.Unlock()
	}
	return shape{}, false
}

func (c *shapeCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	close(c.want)
}

func (c *shapeCache) worker() {
	for path := range c.want {
		s := readShape(path)
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		delete(c.pending, path)
		if _, ok := c.known[path]; !ok {
			c.order = append(c.order, path)
		}
		c.known[path] = s
		for len(c.order) > maxShapes {
			delete(c.known, c.order[0])
			c.order = c.order[1:]
		}
		c.mu.Unlock()
		if c.ready != nil {
			c.ready()
		}
	}
}

// readShape looks one level into a path. An unreadable one comes back empty,
// which the listing draws as nothing: a row that cannot be described is not a
// row that is wrong.
func readShape(path string) shape {
	info, err := os.Stat(path)
	if err != nil {
		return shape{}
	}
	if !info.IsDir() {
		return shape{bytes: info.Size()}
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return shape{}
	}
	var s shape
	for _, e := range entries {
		name := e.Name()
		if name == "" || name[0] == '.' {
			continue
		}
		switch {
		case e.IsDir():
			s.folders++
		case core.IsPage(name):
			s.pages++
		}
	}
	return s
}

// describe is what the listing prints in the metadata column. Folders win over
// loose pages because a folder of folders is a series and a folder of pages is
// a volume, and that is the distinction a reader is looking for.
func (s shape) describe(isArchive bool) string {
	switch {
	case isArchive:
		if s.bytes == 0 {
			return ""
		}
		return humanBytes(s.bytes)
	case s.folders > 0:
		return plural(s.folders, "folder")
	case s.pages > 0:
		return plural(s.pages, "page")
	}
	return "—"
}
