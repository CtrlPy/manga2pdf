package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A plan is shown before it is converted, and a front end may hold one for a
// while before the reader presses the key. Between those two moments the
// folder can change — a download finishing is the ordinary case — and
// converting the volume as it was would silently leave the new pages out.
// Losing a page is the one failure a reader cannot work around.

func TestPlan_AFreshScanIsNotStale(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	writePNG(t, filepath.Join(src, "001.png"))
	writePNG(t, filepath.Join(src, "002.png"))

	plan := mustScan(t, src)
	if plan.Stale() {
		t.Error("a plan is stale the moment it is made")
	}
}

func TestPlan_NoticesAPageAddedAfterTheScan(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	writePNG(t, filepath.Join(src, "001.png"))

	plan := mustScan(t, src)
	writePNG(t, filepath.Join(src, "002.png"))
	if !plan.Stale() {
		t.Error("a page arrived after the scan and the plan did not notice")
	}
}

func TestPlan_NoticesAPageRemovedAfterTheScan(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	writePNG(t, filepath.Join(src, "001.png"))
	writePNG(t, filepath.Join(src, "002.png"))

	plan := mustScan(t, src)
	if err := os.Remove(filepath.Join(src, "002.png")); err != nil {
		t.Fatal(err)
	}
	if !plan.Stale() {
		t.Error("a page was deleted after the scan and the plan did not notice")
	}
}

// A page arriving deep inside a chapter is the case a check on the volume
// folder alone would miss.
func TestPlan_NoticesAPageAddedInsideAChapter(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Series")
	writePNG(t, filepath.Join(src, "Vol01", "Ch001", "001.png"))
	writePNG(t, filepath.Join(src, "Vol01", "Ch002", "001.png"))

	plan := mustScan(t, src)
	writePNG(t, filepath.Join(src, "Vol01", "Ch002", "002.png"))
	if !plan.Stale() {
		t.Error("a page arrived inside a chapter and the plan did not notice")
	}
}

// A whole volume appearing in the source root is the same question one level up.
func TestPlan_NoticesAVolumeAddedToTheSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Series")
	writePNG(t, filepath.Join(src, "Vol01", "001.png"))

	plan := mustScan(t, src)
	writePNG(t, filepath.Join(src, "Vol02", "001.png"))
	if !plan.Stale() {
		t.Error("a volume arrived in the source and the plan did not notice")
	}
}

func TestPlan_NoticesTheSourceGoingAway(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Vol01")
	writePNG(t, filepath.Join(src, "001.png"))

	plan := mustScan(t, src)
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	if !plan.Stale() {
		t.Error("the source was deleted and the plan did not notice")
	}
}

// An archive is one file, so it is that file that has to be watched.
func TestPlan_NoticesAnArchiveBeingRewritten(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pages")
	writePNG(t, filepath.Join(dir, "001.png"))
	cbz := filepath.Join(root, "Vol01.cbz")
	zipDir(t, dir, cbz)

	plan := mustScan(t, cbz)
	if plan.Stale() {
		t.Fatal("a freshly scanned archive is already stale")
	}
	writePNG(t, filepath.Join(dir, "002.png"))
	zipDir(t, dir, cbz)
	if !plan.Stale() {
		t.Error("the archive was rewritten and the plan did not notice")
	}
}

// Reading the folder must not itself count as a change, or every plan would be
// stale by the time it was looked at.
func TestPlan_ReadingTheSourceDoesNotMakeItStale(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	writePNG(t, filepath.Join(src, "001.png"))

	plan := mustScan(t, src)
	for i := 0; i < 3; i++ {
		if _, err := os.ReadDir(src); err != nil {
			t.Fatal(err)
		}
		if plan.Stale() {
			t.Fatalf("reading the source made the plan stale (pass %d)", i)
		}
	}
}

// A source named explicitly is scanned whatever it is called. Only folders
// found inside one are skipped for starting with a dot.
func TestScan_ASourceWhoseOwnNameIsHiddenIsStillScanned(t *testing.T) {
	src := filepath.Join(t.TempDir(), ".incoming")
	writePNG(t, filepath.Join(src, "001.png"))

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatalf("Scan(%s): %v", src, err)
	}
	if len(plan.Volumes) != 1 || len(plan.Volumes[0].Pages) != 1 {
		t.Errorf("got %d volumes, want one with one page", len(plan.Volumes))
	}
}
