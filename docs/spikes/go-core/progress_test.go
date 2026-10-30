package main

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// notifyReader reports the first read of each image, giving per-page progress
// without page-by-page assembly.
type notifyReader struct {
	r    io.Reader
	idx  int
	once bool
	cb   func(int)
}

func (n *notifyReader) Read(p []byte) (int, error) {
	if !n.once {
		n.once = true
		n.cb(n.idx)
	}
	return n.r.Read(p)
}

func TestPerPageProgress(t *testing.T) {
	files, err := collect("../big/Vol01", false)
	if err != nil || len(files) == 0 {
		t.Skip("fixture missing")
	}
	var seen []int
	var times []time.Duration
	start := time.Now()
	readers := make([]io.Reader, 0, len(files))
	handles := make([]*os.File, 0, len(files))
	for i, f := range files {
		fh, err := os.Open(f)
		if err != nil { t.Fatal(err) }
		handles = append(handles, fh)
		readers = append(readers, &notifyReader{r: fh, idx: i + 1, cb: func(n int) {
			seen = append(seen, n)
			times = append(times, time.Since(start))
		}})
	}
	defer func() { for _, h := range handles { h.Close() } }()

	out, _ := os.Create("prog_out.pdf")
	defer func() { out.Close(); os.Remove("prog_out.pdf") }()
	err = api.ImportImages(context.Background(), nil, out, readers,
		pdfcpu.DefaultImportConfig(), model.NewDefaultConfiguration())
	t.Logf("err=%v", err)
	t.Logf("progress callbacks fired: %d of %d pages", len(seen), len(files))
	if len(seen) > 3 {
		t.Logf("first callbacks at pages %v (t=%v, %v, %v)", seen[:3], times[0], times[1], times[2])
		t.Logf("last callback  at page %d (t=%v)", seen[len(seen)-1], times[len(times)-1])
		monotonic := true
		for i := 1; i < len(seen); i++ { if seen[i] <= seen[i-1] { monotonic = false } }
		t.Logf("callbacks strictly in page order: %v", monotonic)
	}
}
