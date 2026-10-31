package tui

import (
	"bytes"
	"image"
	"os"
	"sync"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"golang.org/x/image/draw"
)

// Page thumbnails are drawn with half-block characters: one cell carries two
// vertical pixels through a foreground and a background colour. It needs no
// graphics protocol, so it looks the same over ssh, inside tmux and in a
// terminal that supports nothing at all.
//
// Thumbnails are built lazily on a worker and cached. Decoding a whole volume
// up front would stall the interface for seconds on a long chapter.
type thumbCache struct {
	mu    sync.Mutex
	cells map[string][][]thumbCell // keyed by page path + size
	want  chan thumbReq
	ready func() // called when a thumbnail lands, to trigger a redraw
}

type thumbCell struct {
	top, bottom [3]uint8
	empty       bool
}

type thumbReq struct {
	key  string
	page core.Page
	w, h int
}

func newThumbCache(ready func()) *thumbCache {
	c := &thumbCache{
		cells: make(map[string][][]thumbCell),
		want:  make(chan thumbReq, 64),
		ready: ready,
	}
	go c.worker()
	return c
}

func (c *thumbCache) worker() {
	for req := range c.want {
		cells := renderThumb(req.page, req.w, req.h)
		c.mu.Lock()
		c.cells[req.key] = cells
		c.mu.Unlock()
		if c.ready != nil {
			c.ready()
		}
	}
}

// get returns a thumbnail if it is ready, and otherwise schedules it. The
// caller draws a placeholder in the meantime rather than blocking.
func (c *thumbCache) get(p core.Page, w, h int) ([][]thumbCell, bool) {
	key := p.Path + "\x00" + p.Rel + "\x00" + string(rune(w)) + string(rune(h))
	c.mu.Lock()
	cells, ok := c.cells[key]
	if !ok {
		c.cells[key] = nil // mark as in flight so it is only queued once
	}
	c.mu.Unlock()
	if ok {
		return cells, cells != nil
	}
	select {
	case c.want <- thumbReq{key: key, page: p, w: w, h: h}:
	default: // queue full; it will be asked for again on the next draw
	}
	return nil, false
}

// renderThumb decodes a page and reduces it to a grid of half-block cells.
func renderThumb(p core.Page, w, h int) [][]thumbCell {
	if w < 1 || h < 1 || p.InArchive() {
		// Archive pages would need the zip reopened per thumbnail; the plan
		// screen shows them by name until that is worth doing.
		return nil
	}
	raw, err := os.ReadFile(p.Path)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}

	// Two pixel rows per character cell.
	dst := image.NewRGBA(image.Rect(0, 0, w, h*2))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)

	out := make([][]thumbCell, h)
	for y := 0; y < h; y++ {
		row := make([]thumbCell, w)
		for x := 0; x < w; x++ {
			t := dst.RGBAAt(x, y*2)
			b := dst.RGBAAt(x, y*2+1)
			row[x] = thumbCell{
				top:    [3]uint8{t.R, t.G, t.B},
				bottom: [3]uint8{b.R, b.G, b.B},
			}
		}
		out[y] = row
	}
	return out
}
