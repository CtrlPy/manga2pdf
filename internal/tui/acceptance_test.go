package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

// These cover the problems found in manual acceptance testing. Each one is
// driven the way a person drives it: keys in, screen out.

func typeKeys(sim tcell.SimulationScreen, s string) {
	for _, r := range s {
		sim.InjectKey(tcell.KeyRune, r, tcell.ModNone)
	}
}

// The blocker: after one successful conversion, converting again hit a dead
// end that told the user to pass --force, which the interface has no way of
// doing. It must now ask, and the answer must be reachable from here.
func TestTUI_ConvertingTwiceAsksInsteadOfRefusing(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "QUALITY")

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	got := waitFor(t, sim, "DONE")
	if strings.Contains(got, "--force") {
		t.Errorf("the result screen quotes a command-line flag:\n%s", got)
	}

	// Back to the plan, and convert the same thing again.
	typeKeys(sim, "n")
	waitFor(t, sim, "QUALITY")
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)

	got = waitFor(t, sim, "ALREADY THERE")
	for _, want := range []string{"replace", "keep both", "skip them", "cancel"} {
		if !strings.Contains(got, want) {
			t.Errorf("the question is missing the %q answer:\n%s", want, got)
		}
	}
	if strings.Contains(got, "--force") {
		t.Error("the question still quotes --force")
	}

	// Keeping both must actually produce a second file.
	typeKeys(sim, "k")
	waitFor(t, sim, "PDF written")

	entries, err := os.ReadDir(filepath.Join(root, "Kotaro-PDF"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("output folder holds %v, want two files", names)
	}
}

// Deleting the PDF and converting again must simply work — the rescan on the
// way back to the plan is what makes the folder's current state the one that
// counts.
func TestTUI_DeletingTheOutputThenConvertingAgainJustWorks(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "QUALITY")

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitFor(t, sim, "PDF written")

	out := filepath.Join(root, "Kotaro-PDF", "Kotaro_original.pdf")
	if err := os.Remove(out); err != nil {
		t.Fatalf("the expected output was not there to delete: %v", err)
	}

	typeKeys(sim, "n")
	waitFor(t, sim, "QUALITY")
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)

	got := waitFor(t, sim, "PDF written")
	if strings.Contains(got, "ALREADY THERE") {
		t.Error("it still thinks the deleted file is in the way")
	}
	if _, err := os.Stat(out); err != nil {
		t.Errorf("the PDF was not written again: %v", err)
	}
}

// "DONE" over a run that wrote nothing was the most misleading thing on the
// screen.
func TestTUI_NothingWrittenDoesNotSayDone(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "QUALITY")

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitFor(t, sim, "PDF written")
	typeKeys(sim, "n")
	waitFor(t, sim, "QUALITY")
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitFor(t, sim, "ALREADY THERE")
	typeKeys(sim, "s") // skip them — so nothing at all is written

	got := waitFor(t, sim, "NOTHING WRITTEN")
	if strings.Contains(got, "PDF written") {
		t.Errorf("it claims a PDF was written:\n%s", got)
	}
	// A whole volume left out must not be counted as a page.
	if strings.Contains(got, "page(s) skipped") || strings.Contains(got, "1 page already") {
		t.Errorf("a skipped volume is reported as a page:\n%s", got)
	}
	if !strings.Contains(got, "1 volume already in the output folder") {
		t.Errorf("the reason is not stated as a volume:\n%s", got)
	}
}

// The output folder has to be changeable without leaving the interface.
func TestTUI_OutputFolderIsEditableInPlace(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "OUTPUT")

	typeKeys(sim, "o")
	waitFor(t, sim, "⏎ accept")

	// Clear it and type a folder that does not exist yet.
	sim.InjectKey(tcell.KeyCtrlU, 0, tcell.ModNone)
	fresh := filepath.Join(root, "Chosen", "Deep")
	typeKeys(sim, fresh)
	got := waitFor(t, sim, filepath.Join("Chosen", "Deep"))
	if !strings.Contains(got, "will be created") {
		t.Errorf("a folder that has to be created does not say so:\n%s", got)
	}

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	got = waitFor(t, sim, "o output")
	if !strings.Contains(got, filepath.Join("Chosen", "Deep")) {
		t.Errorf("the chosen folder is not on the OUTPUT row:\n%s", got)
	}

	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitFor(t, sim, "PDF written")
	if _, err := os.Stat(filepath.Join(fresh, "Kotaro_original.pdf")); err != nil {
		t.Errorf("the PDF did not land in the chosen folder: %v", err)
	}
}

// A folder that cannot be written to must be refused before anything starts.
func TestTUI_UnwritableOutputFolderIsRefusedUpFront(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission cannot be tested")
	}
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))
	locked := filepath.Join(root, "locked")
	if err := os.MkdirAll(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "OUTPUT")

	typeKeys(sim, "o")
	sim.InjectKey(tcell.KeyCtrlU, 0, tcell.ModNone)
	typeKeys(sim, filepath.Join(locked, "out"))
	waitFor(t, sim, "no permission to create it there")

	// Accepting is refused, and the editor stays open so the path can be fixed
	// rather than the choice being silently dropped.
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitFor(t, sim, "⚠ no permission to create it there")

	// Backing out leaves the original folder in place.
	sim.InjectKey(tcell.KeyEscape, 0, tcell.ModNone)
	got := waitFor(t, sim, "Kotaro-PDF")
	if strings.Contains(got, filepath.Join(locked, "out")) {
		t.Error("an unwritable folder was accepted")
	}
}

// Tab completion is how an existing folder gets picked without typing it out.
func TestTUI_TabCompletesAnExistingFolder(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))
	if err := os.MkdirAll(filepath.Join(root, "Readable"), 0o755); err != nil {
		t.Fatal(err)
	}

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "OUTPUT")

	typeKeys(sim, "o")
	sim.InjectKey(tcell.KeyCtrlU, 0, tcell.ModNone)
	typeKeys(sim, filepath.Join(root, "Read"))
	sim.InjectKey(tcell.KeyTab, 0, tcell.ModNone)
	got := waitFor(t, sim, "Readable")
	if !strings.Contains(got, "✓ ready") {
		t.Errorf("an existing writable folder is not shown as usable:\n%s", got)
	}
}

// The file each volume would produce is named on screen before anything runs,
// and the name carries the quality.
func TestTUI_PlanNamesTheFileEachVolumeWouldProduce(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Kotaro")
	writePage(t, filepath.Join(manga, "001.jpg"))

	sim, stop := runUI(t, manga, 120, 32)
	defer stop()
	waitFor(t, sim, "Kotaro_original.pdf")

	sim.InjectKey(tcell.KeyRune, '3', tcell.ModNone)
	waitFor(t, sim, "Kotaro_compact.pdf")
}

// The stray-logo case: an image lying loose beside the volume folders is
// offered but never converted unasked, and the screen says why.
func TestTUI_LooseImagesBesideVolumesAreOfferedNotAssumed(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "project")
	writePage(t, filepath.Join(src, "Manga", "001.jpg"))
	writePage(t, filepath.Join(src, "logo.jpg"))

	sim, stop := runUI(t, src, 120, 32)
	defer stop()
	waitFor(t, sim, "selected 1 of 2")

	// Move onto the loose-image volume; the reason it is not ticked is shown.
	sim.InjectKey(tcell.KeyDown, 0, tcell.ModNone)
	waitFor(t, sim, "loose files in the source folder")

	sim.InjectKey(tcell.KeyUp, 0, tcell.ModNone)
	sim.InjectKey(tcell.KeyEnter, 0, tcell.ModNone)
	waitFor(t, sim, "PDF written")

	entries, err := os.ReadDir(filepath.Join(root, "project-PDF"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "project") {
			t.Errorf("the loose image was converted anyway: %s", e.Name())
		}
	}
	if len(entries) != 1 {
		t.Errorf("output folder holds %d files, want only the manga", len(entries))
	}
}
