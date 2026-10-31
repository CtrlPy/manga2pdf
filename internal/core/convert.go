package core

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Progress reports where a conversion has got to. It is called from the
// conversion goroutine, so a UI must hand the value to its own loop rather
// than touching widgets directly.
type Progress struct {
	Volume     int // 1-based index among the volumes being converted
	Volumes    int
	VolumeName string
	Page       int // 1-based index within the current volume
	Pages      int
}

// Skipped records a page or volume that was left out, and why. Every skip is
// surfaced to the user: a quietly incomplete PDF is worse than a loud failure.
type Skipped struct {
	Volume string
	Page   string // empty when the whole volume was skipped
	Reason string
}

// VolumeResult describes one written PDF.
type VolumeResult struct {
	Name        string
	Path        string
	Pages       int // pages actually written
	PagesTotal  int // pages the volume started with
	SourceBytes int64
	OutputBytes int64
	Skipped     []Skipped
}

// Result is the outcome of a conversion.
type Result struct {
	Volumes     []VolumeResult
	Skipped     []Skipped
	SourceBytes int64
	OutputBytes int64
}

// Saved is the number of bytes the output is smaller than the source.
func (r *Result) Saved() int64 { return r.SourceBytes - r.OutputBytes }

// Options configures a conversion.
type Options struct {
	Profile Profile
	// Force replaces existing PDFs instead of reporting them.
	Force bool
	// Progress, if set, is called as pages are processed.
	Progress func(Progress)
}

// maxEncodeWorkers bounds how many pages are held in memory at once.
const maxEncodeWorkers = 4

// ErrNoOutput means nothing could be converted at all.
var ErrNoOutput = errors.New("no volumes could be converted")

// Convert writes one PDF per selected volume.
//
// A page that cannot be decoded costs only that page: it is skipped, named in
// the result, and the rest of the volume still gets written. A volume where
// nothing is readable produces no file, because an empty PDF looks like success.
// Output is written to a temporary file and renamed into place, so an
// interrupted run never leaves a half-written PDF behind.
func Convert(ctx context.Context, plan *Plan, opts Options) (*Result, error) {
	vols := plan.Selected()
	if len(vols) == 0 {
		return nil, errors.New("no volumes selected")
	}
	if err := os.MkdirAll(plan.Output, 0o755); err != nil {
		return nil, fmt.Errorf("cannot create output directory: %w", err)
	}

	res := &Result{}
	for i, vol := range vols {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		vr, err := convertVolume(ctx, vol, plan.Output, opts, func(page, pages int) {
			if opts.Progress != nil {
				opts.Progress(Progress{
					Volume: i + 1, Volumes: len(vols), VolumeName: vol.Name,
					Page: page, Pages: pages,
				})
			}
		})
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			res.Skipped = append(res.Skipped, Skipped{Volume: vol.Name, Reason: err.Error()})
			continue
		}
		res.Volumes = append(res.Volumes, vr)
		res.Skipped = append(res.Skipped, vr.Skipped...)
		res.SourceBytes += vr.SourceBytes
		res.OutputBytes += vr.OutputBytes
	}

	if len(res.Volumes) == 0 {
		return res, ErrNoOutput
	}
	return res, nil
}

func convertVolume(ctx context.Context, vol Volume, outDir string, opts Options, onPage func(page, pages int)) (VolumeResult, error) {
	vr := VolumeResult{
		Name:       vol.Name,
		Path:       filepath.Join(outDir, vol.OutputName()),
		PagesTotal: len(vol.Pages),
	}

	if _, err := os.Stat(vr.Path); err == nil && !opts.Force {
		return vr, fmt.Errorf("%s already exists (use --force to replace it)", vol.OutputName())
	}

	reader, err := openVolume(vol)
	if err != nil {
		return vr, err
	}
	defer reader.Close()

	// Pages are independent, so they are encoded in parallel. The results are
	// written back by index, which keeps reading order exact however the
	// workers interleave.
	type slot struct {
		data []byte
		src  int64
		err  error
	}
	slots := make([]slot, len(vol.Pages))

	// Bounded rather than one worker per core: each in-flight page holds a
	// decoded bitmap plus its candidates, so the ceiling here is really a
	// memory ceiling. Four keeps most of the speed-up at half the footprint.
	workers := runtime.GOMAXPROCS(0)
	if workers > maxEncodeWorkers {
		workers = maxEncodeWorkers
	}
	if workers > len(vol.Pages) {
		workers = len(vol.Pages)
	}
	if workers < 1 {
		workers = 1
	}

	var (
		wg     sync.WaitGroup
		next   int64 // next page index to claim
		done   int64 // pages finished, for progress
		abort  atomic.Bool
		progMu sync.Mutex
	)
	// Workers run concurrently, but a caller's progress callback is only ever
	// entered one at a time: a UI should not have to be goroutine-safe to
	// draw a counter.
	report := func(n, total int) {
		progMu.Lock()
		defer progMu.Unlock()
		onPage(n, total)
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(atomic.AddInt64(&next, 1) - 1)
				if i >= len(vol.Pages) || abort.Load() {
					return
				}
				if ctx.Err() != nil {
					abort.Store(true)
					return
				}
				pg := vol.Pages[i]
				raw, err := reader.read(pg)
				if err == nil {
					slots[i].src = int64(len(raw))
					slots[i].data, err = encodePage(raw, opts.Profile)
				}
				slots[i].err = err
				report(int(atomic.AddInt64(&done, 1)), len(vol.Pages))
			}
		}()
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return vr, err
	}

	encoded := make([][]byte, 0, len(vol.Pages))
	for i, sl := range slots {
		if sl.err != nil {
			vr.Skipped = append(vr.Skipped, Skipped{
				Volume: vol.Name, Page: vol.Pages[i].Rel, Reason: sl.err.Error(),
			})
			continue
		}
		encoded = append(encoded, sl.data)
		vr.SourceBytes += sl.src
	}

	if len(encoded) == 0 {
		return vr, errors.New("no readable pages")
	}
	if err := ctx.Err(); err != nil {
		return vr, err
	}

	if err := writePDF(ctx, vr.Path, encoded); err != nil {
		return vr, err
	}
	if info, err := os.Stat(vr.Path); err == nil {
		vr.OutputBytes = info.Size()
	}
	vr.Pages = len(encoded)
	return vr, nil
}

// writePDF assembles the pages and moves the finished file into place. The
// rename is the last step, so a reader never sees a partial PDF and a crash
// cannot leave a zero-byte file that looks like a result.
func writePDF(ctx context.Context, dst string, pages [][]byte) error {
	tmp := dst + ".partial"
	defer os.Remove(tmp)

	f, err := os.Create(tmp)
	if err != nil {
		return err
	}

	readers := make([]io.Reader, len(pages))
	for i, p := range pages {
		readers[i] = bytes.NewReader(p)
	}

	imp := pdfcpu.DefaultImportConfig()
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed

	if err := api.ImportImages(ctx, nil, f, readers, imp, conf); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// volumeReader hands back a page's bytes, whether it lives on disk or inside
// an archive. An archive is opened once per volume rather than once per page.
type volumeReader struct {
	zr *zip.ReadCloser
	// byName indexes archive entries so pages resolve without a linear scan.
	byName map[string]*zip.File
}

func openVolume(vol Volume) (*volumeReader, error) {
	if len(vol.Pages) == 0 || !vol.Pages[0].InArchive() {
		return &volumeReader{}, nil
	}
	zr, err := zip.OpenReader(vol.Pages[0].Archive)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s: %w", filepath.Base(vol.Pages[0].Archive), err)
	}
	vr := &volumeReader{zr: zr, byName: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		vr.byName[path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))] = f
	}
	return vr, nil
}

func (r *volumeReader) Close() error {
	if r.zr != nil {
		return r.zr.Close()
	}
	return nil
}

// maxPageBytes caps how much a single page may expand to. An archive can claim
// any uncompressed size it likes, so this bounds what a crafted file can make
// us allocate.
const maxPageBytes = 512 << 20

func (r *volumeReader) read(p Page) ([]byte, error) {
	if !p.InArchive() {
		info, err := os.Stat(p.Path)
		if err != nil {
			return nil, err
		}
		if info.Size() > maxPageBytes {
			return nil, fmt.Errorf("page is %d bytes, above the %d byte limit", info.Size(), maxPageBytes)
		}
		return os.ReadFile(p.Path)
	}
	f, ok := r.byName[p.Rel]
	if !ok {
		return nil, fmt.Errorf("%s is missing from the archive", p.Rel)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	// LimitReader guards against an archive that lies about its sizes.
	data, err := io.ReadAll(io.LimitReader(rc, maxPageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPageBytes {
		return nil, fmt.Errorf("page expands beyond the %d byte limit", maxPageBytes)
	}
	return data, nil
}
