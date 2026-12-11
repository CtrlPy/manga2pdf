package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ── temporary files ──────────────────────────────────────────────────────────

// A run that is killed outright — the terminal closed, the machine powered
// off — never reaches a deferred cleanup, so the half-written file stays on
// disk. It is invisible to the user, it is never completed, and it occupies
// as much space as the PDF would have. The next run clears its own leftovers.
func TestOrphanedTemporaryFilesAreCleanedUp(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeBytes(t, filepath.Join(src, "Vol01", "001.jpg"), jpegBytes(t, 120, 160))
	out := filepath.Join(root, "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}

	ours := []string{
		"Vol01_original.pdf.partial",
		"Vol01_balanced.pdf.partial",
		"Vol01_original (2).pdf.partial",
	}
	theirs := []string{
		"holiday photos.pdf.partial", // no volume of ours is called that
		"Vol01_original.pdf",         // a finished result, not a leftover
	}
	for _, n := range append(append([]string{}, ours...), theirs...) {
		writeBytes(t, filepath.Join(out, n), []byte("leftover"))
	}

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = out
	plan.SelectAll()
	if _, err := Convert(context.Background(), plan, Options{
		Profile:    ProfileOriginal,
		OnConflict: ConflictReplace,
	}); err != nil {
		t.Fatalf("Convert: %v", err)
	}

	for _, n := range ours {
		if _, err := os.Stat(filepath.Join(out, n)); err == nil {
			t.Errorf("%s is still there — a leftover of ours was not cleaned up", n)
		}
	}
	for _, n := range theirs {
		if _, err := os.Stat(filepath.Join(out, n)); err != nil {
			t.Errorf("%s was removed — only our own leftovers may be touched", n)
		}
	}
}

// The sweep must not reach outside the output folder or into a subdirectory
// that happens to be named like one of our files.
func TestCleanupLeavesDirectoriesAlone(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeBytes(t, filepath.Join(src, "Vol01", "001.jpg"), jpegBytes(t, 120, 160))
	out := filepath.Join(root, "out")
	// Named like a leftover of ours, but for a profile this run is not
	// writing, so the sweep is what would reach it.
	trap := filepath.Join(out, "Vol01_compact.pdf.partial")
	if err := os.MkdirAll(filepath.Join(trap, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = out
	plan.SelectAll()
	if _, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal}); err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trap, "inside")); err != nil {
		t.Errorf("a directory was removed by the leftover sweep: %v", err)
	}
}

// ── cancellation ─────────────────────────────────────────────────────────────

// Cancelling means "stop", not "undo". A volume that is already written is a
// finished result and stays, both on disk and in the report — re-converting it
// would cost the user minutes they already spent.
func TestCancellationKeepsVolumesAlreadyWritten(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	for _, vol := range []string{"Vol01", "Vol02", "Vol03"} {
		for i := 1; i <= 6; i++ {
			writeBytes(t, filepath.Join(src, vol, string(rune('0'+i))+".jpg"), jpegBytes(t, 200, 280))
		}
	}

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = filepath.Join(root, "out")
	plan.SelectAll()

	ctx, cancel := context.WithCancel(context.Background())
	res, err := Convert(ctx, plan, Options{
		Profile: ProfileOriginal,
		Progress: func(p Progress) {
			// Stop once the first volume is complete and the second is under way.
			if p.Volume == 2 && p.Page == 1 {
				cancel()
			}
		},
	})
	if err == nil {
		t.Fatal("expected a cancellation error")
	}
	if res == nil || len(res.Volumes) != 1 {
		t.Fatalf("expected the finished volume to be reported, got %d", len(res.Volumes))
	}
	if _, err := os.Stat(res.Volumes[0].Path); err != nil {
		t.Errorf("the finished volume is not on disk: %v", err)
	}

	entries, _ := os.ReadDir(plan.Output)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == partialSuffix {
			t.Errorf("cancellation left %s behind", e.Name())
		}
	}
	if len(entries) != 1 {
		t.Errorf("output holds %d files, want exactly the one finished volume", len(entries))
	}
}

// Cancelling has to feel immediate. The bound is one page's encoding, because
// a page is the unit the workers check for cancellation between; the limit
// here is far above what was measured (0.4 ms untouched, ~120 ms re-encoding)
// so it catches a change that stops checking at all, not normal variance.
func TestCancellationRespondsPromptly(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes full-size pages")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	for i := 1; i <= 12; i++ {
		writeBytes(t, filepath.Join(src, "Vol01", pad3(i)+".jpg"), jpegBytes(t, 1600, 2300))
	}
	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = filepath.Join(root, "out")
	plan.SelectAll()

	ctx, cancel := context.WithCancel(context.Background())
	var cancelled time.Time
	_, err = Convert(ctx, plan, Options{
		Profile: ProfileCompact,
		Progress: func(p Progress) {
			if p.Page == 2 && cancelled.IsZero() {
				cancelled = time.Now()
				cancel()
			}
		},
	})
	if err == nil {
		t.Fatal("expected a cancellation error")
	}
	if took := time.Since(cancelled); took > 2*time.Second {
		t.Errorf("cancellation took %v — the workers are not checking often enough", took)
	}
}
