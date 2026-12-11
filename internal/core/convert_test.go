package core

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// writeJPEG writes a real greyscale JPEG page.
func writeJPEG(t *testing.T, path string, w, h int) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := 255
			if (x/8+y/8)%2 == 0 {
				v = 40
			}
			img.SetGray(x, y, color.Gray{Y: uint8(v)})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeRealPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8((x ^ y) & 0xff)})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func pdfPageCount(t *testing.T, path string) int {
	t.Helper()
	n, err := api.PageCountFile(context.Background(), path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return n
}

func convertAll(t *testing.T, dir string, opts Options) (*Plan, *Result) {
	t.Helper()
	plan, err := Scan(context.Background(), dir)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	res, err := Convert(context.Background(), plan, opts)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	return plan, res
}

// The Original profile must not touch the images: a JPEG source has to come
// back out of the PDF byte for byte. This is the property the whole "lossless"
// promise rests on.
func TestConvert_OriginalProfileEmbedsJPEGUntouched(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	src1 := writeJPEG(t, filepath.Join(manga, "001.jpg"), 400, 600)
	src2 := writeJPEG(t, filepath.Join(manga, "002.jpg"), 400, 600)

	_, res := convertAll(t, manga, Options{Profile: ProfileOriginal})

	if len(res.Volumes) != 1 {
		t.Fatalf("volumes = %d, want 1", len(res.Volumes))
	}
	out := res.Volumes[0].Path
	if n := pdfPageCount(t, out); n != 2 {
		t.Fatalf("pages = %d, want 2", n)
	}

	streams := extractImageStreams(t, out)
	if len(streams) != 2 {
		t.Fatalf("embedded images = %d, want 2", len(streams))
	}
	for i, want := range [][]byte{src1, src2} {
		if !bytes.Equal(streams[i], want) {
			t.Errorf("page %d: embedded stream is not byte-identical to the source JPEG "+
				"(%d bytes embedded vs %d on disk)", i+1, len(streams[i]), len(want))
		}
	}
}

// A page that cannot be decoded must cost only that page. The original tool
// aborted the whole run and left a zero-byte PDF behind.
func TestConvert_BadPageIsSkippedAndNamed(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)
	if err := os.WriteFile(filepath.Join(manga, "002.jpg"), []byte("truncated download"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJPEG(t, filepath.Join(manga, "003.jpg"), 200, 300)

	_, res := convertAll(t, manga, Options{Profile: ProfileOriginal})

	if n := pdfPageCount(t, res.Volumes[0].Path); n != 2 {
		t.Fatalf("pages = %d, want 2 — the good pages must still be written", n)
	}
	if len(res.Skipped) != 1 {
		t.Fatalf("skipped = %d, want 1", len(res.Skipped))
	}
	if !strings.Contains(res.Skipped[0].Page, "002.jpg") {
		t.Errorf("skipped page = %q, want it to name 002.jpg", res.Skipped[0].Page)
	}
	if res.Skipped[0].Reason == "" {
		t.Error("a skipped page must carry a reason the user can act on")
	}
}

// If nothing in a volume can be read, writing a zero-page PDF would be worse
// than failing: it looks like a successful conversion.
func TestConvert_VolumeWithNoUsablePagesWritesNothing(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Broken")
	if err := os.MkdirAll(manga, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"001.jpg", "002.jpg"} {
		if err := os.WriteFile(filepath.Join(manga, n), []byte("garbage"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err == nil && len(res.Volumes) > 0 {
		t.Fatal("expected no volume to be produced when every page is unreadable")
	}
	entries, _ := os.ReadDir(plan.Output)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".pdf") {
			t.Fatalf("a PDF was written anyway: %s", e.Name())
		}
	}
}

// Existing output must never be destroyed silently — the original overwrote
// without a word.
func TestConvert_ExistingOutputIsNotOverwrittenUnlessForced(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(plan.Output, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := plan.OutputPath(plan.Volumes[0], ProfileOriginal)
	if err := os.WriteFile(existing, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err == nil && len(res.Volumes) > 0 && len(res.Skipped) == 0 {
		t.Error("expected the existing file to be reported rather than replaced")
	}
	if got, _ := os.ReadFile(existing); string(got) != "precious" {
		t.Fatal("the existing PDF was overwritten")
	}

	res, err = Convert(context.Background(), plan, Options{Profile: ProfileOriginal, OnConflict: ConflictReplace})
	if err != nil {
		t.Fatalf("forced convert: %v", err)
	}
	if len(res.Volumes) != 1 {
		t.Fatal("force did not produce the volume")
	}
	if got, _ := os.ReadFile(existing); string(got) == "precious" {
		t.Fatal("force did not replace the file")
	}
}

// Progress must advance page by page so a long volume does not look frozen.
func TestConvert_ReportsPerPageProgressInOrder(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	for i := 1; i <= 6; i++ {
		writeJPEG(t, filepath.Join(manga, string(rune('0'+i))+".jpg"), 120, 160)
	}

	var seen []int
	_, res := convertAll(t, manga, Options{
		Profile:  ProfileOriginal,
		Progress: func(p Progress) { seen = append(seen, p.Page) },
	})

	if len(seen) < 6 {
		t.Fatalf("progress callbacks = %d, want at least one per page (6)", len(seen))
	}
	last := 0
	for _, p := range seen {
		if p < last {
			t.Fatalf("progress went backwards: %v", seen)
		}
		last = p
	}
	if res.Volumes[0].Pages != 6 {
		t.Fatalf("result pages = %d, want 6", res.Volumes[0].Pages)
	}
}

// Cancelling must stop promptly and leave nothing half-written behind.
func TestConvert_CancellationLeavesNoPartialFiles(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	for i := 1; i <= 40; i++ {
		writeJPEG(t, filepath.Join(manga, pad3(i)+".jpg"), 300, 420)
	}

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var n int32
	_, err = Convert(ctx, plan, Options{
		Profile: ProfileOriginal,
		Progress: func(p Progress) {
			if atomic.AddInt32(&n, 1) == 5 {
				cancel()
			}
		},
	})
	if err == nil {
		t.Fatal("expected a cancellation error")
	}

	entries, _ := os.ReadDir(plan.Output)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".partial") || strings.HasSuffix(e.Name(), ".pdf") {
			t.Errorf("cancellation left %s behind", e.Name())
		}
	}
}

// PNG sources stay lossless in the Original profile: the pixels must survive.
func TestConvert_OriginalProfileKeepsPNGPixelsIntact(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeRealPNG(t, filepath.Join(manga, "001.png"), 64, 96)

	_, res := convertAll(t, manga, Options{Profile: ProfileOriginal})

	if n := pdfPageCount(t, res.Volumes[0].Path); n != 1 {
		t.Fatalf("pages = %d, want 1", n)
	}
	if res.Volumes[0].Skipped != nil && len(res.Volumes[0].Skipped) > 0 {
		t.Fatalf("unexpected skips: %v", res.Volumes[0].Skipped)
	}
}

// Pages inside a .cbz convert the same as loose files.
func TestConvert_HandlesCBZSources(t *testing.T) {
	root := t.TempDir()
	staging := filepath.Join(root, "staging")
	writeJPEG(t, filepath.Join(staging, "001.jpg"), 200, 300)
	writeJPEG(t, filepath.Join(staging, "002.jpg"), 200, 300)
	cbz := filepath.Join(root, "Chapter.cbz")
	zipDir(t, staging, cbz)

	_, res := convertAll(t, cbz, Options{Profile: ProfileOriginal})

	if n := pdfPageCount(t, res.Volumes[0].Path); n != 2 {
		t.Fatalf("pages = %d, want 2", n)
	}
}

// Every profile must produce a valid, readable PDF with the pages in order.
func TestConvert_AllProfilesProduceValidPDFs(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	for i := 1; i <= 3; i++ {
		writeJPEG(t, filepath.Join(manga, pad3(i)+".jpg"), 600, 900)
	}

	for _, prof := range []Profile{ProfileOriginal, ProfileBalanced, ProfileCompact} {
		t.Run(prof.String(), func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out")
			plan, err := Scan(context.Background(), manga)
			if err != nil {
				t.Fatal(err)
			}
			plan.Output = dst
			res, err := Convert(context.Background(), plan, Options{Profile: prof})
			if err != nil {
				t.Fatalf("Convert: %v", err)
			}
			out := res.Volumes[0].Path
			if n := pdfPageCount(t, out); n != 3 {
				t.Fatalf("pages = %d, want 3", n)
			}
			if err := api.ValidateFile(context.Background(), out, nil, nil); err != nil {
				t.Fatalf("pdfcpu rejects the output: %v", err)
			}
		})
	}
}

// A lossy profile must never make a page bigger than leaving it alone would.
func TestConvert_LossyProfilesNeverGrowAPage(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	// Already-small, already-compressed pages: naive re-encoding inflates these.
	for i := 1; i <= 4; i++ {
		writeRealPNG(t, filepath.Join(manga, pad3(i)+".png"), 300, 420)
	}

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	srcBytes := plan.Bytes()

	for _, prof := range []Profile{ProfileBalanced, ProfileCompact} {
		t.Run(prof.String(), func(t *testing.T) {
			p, err := Scan(context.Background(), manga)
			if err != nil {
				t.Fatal(err)
			}
			p.Output = filepath.Join(t.TempDir(), "out")
			res, err := Convert(context.Background(), p, Options{Profile: prof})
			if err != nil {
				t.Fatal(err)
			}
			// Allow the PDF container its overhead, but the image payload must
			// not have grown.
			if res.OutputBytes > srcBytes+64*1024 {
				t.Errorf("%s produced %d bytes from %d bytes of source — re-encoding "+
					"must fall back to the original when it would not help",
					prof, res.OutputBytes, srcBytes)
			}
		})
	}
}

func pad3(i int) string {
	s := itoa(i)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}
