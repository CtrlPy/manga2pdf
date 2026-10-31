package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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

// Directory times tell whether the *set* of pages changed. They say nothing
// about a page rewritten in place, and that matters: the plan promises how
// many pages a file will hold and marks the ones that will be skipped, and
// both of those are read from what the page was when it was scanned.

func TestPlan_NoticesAPageRewrittenInPlace(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	page := filepath.Join(src, "001.png")
	writePNG(t, page)
	writePNG(t, filepath.Join(src, "002.png"))

	plan := mustScan(t, src)
	// The same name, more content — a page rescanned at a better resolution,
	// or a download finishing into a name it had already created.
	bigger := make([]byte, 4096)
	copy(bigger, []byte{0x89, 'P', 'N', 'G'})
	if err := os.WriteFile(page, bigger, 0o644); err != nil {
		t.Fatal(err)
	}
	if !plan.Stale() {
		t.Error("a page was replaced and the plan did not notice")
	}
}

// The case that costs something: the plan would otherwise promise a page the
// conversion is about to skip.
func TestPlan_NoticesAPageTruncatedToNothing(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	page := filepath.Join(src, "001.png")
	writePNG(t, page)

	plan := mustScan(t, src)
	if n := len(plan.Volumes[0].Unreadable()); n != 0 {
		t.Fatalf("a fresh scan already reports %d unreadable pages", n)
	}
	if err := os.WriteFile(page, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !plan.Stale() {
		t.Error("a page became unreadable and the plan still promised it")
	}
}

// A page rewritten with the same content at the same moment is the same page.
// Telling otherwise would mean reading every page to hash it, which costs as
// much as converting.
func TestPlan_APageRewrittenIdenticallyIsNotAChange(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	page := filepath.Join(src, "001.png")
	writePNG(t, page)

	plan := mustScan(t, src)
	info, err := os.Stat(page)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(page, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if plan.Stale() {
		t.Error("rewriting a page with its own content was taken for a change")
	}
}

// Content that changes without the size changing is what a time stamp is for.
func TestPlan_NoticesAPageChangedWithoutChangingSize(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	page := filepath.Join(src, "001.png")
	writePNG(t, page)

	plan := mustScan(t, src)
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 0xff
	// A second on, so the change is visible however coarse the clock is.
	if err := os.WriteFile(page, data, 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(page, later, later); err != nil {
		t.Fatal(err)
	}
	if !plan.Stale() {
		t.Error("a page changed without changing size and the plan did not notice")
	}
}

func TestPlan_NoticesAPageThatWentAway(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Vol01")
	writePNG(t, filepath.Join(src, "001.png"))
	writePNG(t, filepath.Join(src, "002.png"))

	plan := mustScan(t, src)
	if err := os.Remove(filepath.Join(src, "001.png")); err != nil {
		t.Fatal(err)
	}
	if !plan.Stale() {
		t.Error("a page was deleted and the plan did not notice")
	}
}

// Pages inside an archive cannot change without the archive changing, so they
// are not stat'ed one by one — there is nothing on disk to stat.
func TestPlan_AnArchivesPagesAreCoveredByTheArchive(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pages")
	for _, n := range []string{"001.png", "002.png", "003.png"} {
		writePNG(t, filepath.Join(dir, n))
	}
	cbz := filepath.Join(root, "Vol01.cbz")
	zipDir(t, dir, cbz)

	plan := mustScan(t, cbz)
	if plan.Stale() {
		t.Fatal("a freshly scanned archive is already stale")
	}
	// Changing a page inside the folder the archive was built from must not
	// register: the archive is what was scanned.
	if err := os.WriteFile(filepath.Join(dir, "001.png"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if plan.Stale() {
		t.Error("something outside the archive was taken for a change inside it")
	}
}
