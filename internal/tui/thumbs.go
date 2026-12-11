package tui

import (
	"bytes"
	"image"
	"runtime"
	"sync"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/CtrlPy/manga2pdf/internal/tui/termimg"
)

// Page thumbnails for the plan's grid. They are drawn out of character cells
// — the renderer that works in every terminal — rather than with a graphics
// protocol: a grid of fifty small images placed one by one is a great deal of
// traffic down a tty for pictures the size of a postage stamp, and the one
// page worth looking at properly has a screen of its own.
//
// Thumbnails are built lazily on a worker and cached. Decoding a whole volume
// up front would stall the interface for seconds on a long chapter.
type thumbCache struct {
	mu    sync.Mutex
	done  map[string]thumb
	want  chan thumbReq
	ready func() // called when a thumbnail lands, to trigger a redraw
}

// thumb is one finished thumbnail. An empty Art means the page could not be
// read, which is a thing the grid shows rather than retries.
type thumb struct {
	art   termimg.Art
	ready bool
}

type thumbReq struct {
	key  string
	page core.Page
	w, h int
}

// thumbWorkers is how many pages are decoded at once.
//
// Measured on the owner's corpus: decoding a page is 86–254 ms for a JPEG and
// under ten for a palette PNG, while turning it into cells is 14–67 ms. A
// screenful of twelve thumbnails is therefore a second or two of placeholders
// if they are built one at a time, and that second or two is the first
// impression of the plan screen.
//
// The cost of going wider is memory, briefly: a 4045x1800 page is about 11 MB
// decoded and 29 MB again while it is laid out flat, so four at once can be
// holding something over a hundred megabytes for a moment. On this product
// that is the right trade — speed first, and the memory is transient — and
// four is where the conversion core's own measurements put the knee for the
// same kind of work.
func thumbWorkers() int {
	n := runtime.NumCPU()
	if n > 4 {
		n = 4
	}
	if n < 1 {
		n = 1
	}
	return n
}

func newThumbCache(ready func()) *thumbCache {
	c := &thumbCache{
		done:  make(map[string]thumb),
		want:  make(chan thumbReq, 64),
		ready: ready,
	}
	for i := 0; i < thumbWorkers(); i++ {
		go c.worker()
	}
	return c
}

func (c *thumbCache) worker() {
	for req := range c.want {
		art := renderThumb(req.page, req.w, req.h)
		c.mu.Lock()
		c.done[req.key] = thumb{art: art, ready: true}
		c.mu.Unlock()
		if c.ready != nil {
			c.ready()
		}
	}
}

// get returns a thumbnail if it is ready, and otherwise schedules it. The
// caller draws a placeholder in the meantime rather than blocking.
func (c *thumbCache) get(p core.Page, w, h int) (termimg.Art, bool) {
	key := p.Path + "\x00" + p.Rel + "\x00" + string(rune(w)) + string(rune(h))
	c.mu.Lock()
	got, asked := c.done[key]
	if !asked {
		c.done[key] = thumb{} // in flight, so it is only queued once
	}
	c.mu.Unlock()
	if asked {
		return got.art, got.ready
	}
	select {
	case c.want <- thumbReq{key: key, page: p, w: w, h: h}:
	default:
		// The queue is full; the grid will ask again on the next repaint.
		c.mu.Lock()
		delete(c.done, key)
		c.mu.Unlock()
	}
	return termimg.Art{}, false
}

// renderThumb decodes a page and reduces it to character cells. Quadrants
// rather than half blocks: Block Elements have been in Unicode since 1.0, so
// they cost nothing in compatibility, and at the size of a thumbnail the
// extra resolution is the difference between a page and a smudge.
func renderThumb(p core.Page, w, h int) termimg.Art {
	if w < 1 || h < 1 {
		return termimg.Art{}
	}
	raw, err := core.ReadPage(p)
	if err != nil {
		return termimg.Art{}
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return termimg.Art{}
	}
	return termimg.RenderArt(img, termimg.Options{
		Mode: termimg.ModeQuadrant,
		Cols: w,
		Rows: h,
	})
}
