package core

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ── output names ─────────────────────────────────────────────────────────────

// The same volume converted at two qualities must land in two files, so the
// results can be compared side by side instead of one silently replacing the
// other.
func TestOutputName_CarriesTheProfile(t *testing.T) {
	for _, c := range []struct {
		prof Profile
		want string
	}{
		{ProfileOriginal, "Vol01_original.pdf"},
		{ProfileBalanced, "Vol01_balanced.pdf"},
		{ProfileCompact, "Vol01_compact.pdf"},
	} {
		if got := OutputName("Vol01", c.prof, NameWithProfile); got != c.want {
			t.Errorf("OutputName(%s) = %q, want %q", c.prof, got, c.want)
		}
	}
}

// The compatibility wrapper still has to produce the names the original tool
// did, so the shell suite keeps passing.
func TestOutputName_PlainStyleKeepsTheOriginalNames(t *testing.T) {
	for _, p := range []Profile{ProfileOriginal, ProfileBalanced, ProfileCompact} {
		if got := OutputName("Vol01", p, NamePlain); got != "Vol01.pdf" {
			t.Errorf("plain name for %s = %q, want Vol01.pdf", p, got)
		}
	}
}

func TestPlan_OutputPathIsWhatGetsWritten(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	want := plan.OutputPath(plan.Volumes[0], ProfileCompact)

	res, err := Convert(context.Background(), plan, Options{Profile: ProfileCompact})
	if err != nil {
		t.Fatal(err)
	}
	if res.Volumes[0].Path != want {
		t.Errorf("wrote %q, but the plan promised %q", res.Volumes[0].Path, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("the promised file is not there: %v", err)
	}
}

// ── repeat conversion ────────────────────────────────────────────────────────

// The blocker from acceptance testing: converting the same source twice. The
// second run must not destroy the first result, and must say plainly what is
// in the way — not quote a command-line flag at someone using the interface.
func TestConvert_SecondRunReportsTheConflictWithoutMentioningFlags(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	plan, res := convertAll(t, manga, Options{Profile: ProfileOriginal})
	first := res.Volumes[0].Path
	before, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}

	res2, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err != ErrNoOutput {
		t.Fatalf("second run error = %v, want ErrNoOutput", err)
	}
	conflicts := res2.Conflicts()
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %d, want 1", len(conflicts))
	}
	if conflicts[0].Path != first {
		t.Errorf("conflict path = %q, want %q", conflicts[0].Path, first)
	}
	if strings.Contains(conflicts[0].Reason, "--force") {
		t.Errorf("the reason quotes a CLI flag at every front end: %q", conflicts[0].Reason)
	}
	if after, _ := os.ReadFile(first); string(after) != string(before) {
		t.Error("the first result was replaced without being asked")
	}
}

// Deleting the previous PDF has to be enough to convert again. This is the
// half of the blocker that looked like a stuck cache but was the output folder
// being somewhere other than where the user was deleting.
func TestConvert_DeletingTheOutputLetsItRunAgain(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	plan, res := convertAll(t, manga, Options{Profile: ProfileOriginal})
	if err := os.Remove(res.Volumes[0].Path); err != nil {
		t.Fatal(err)
	}

	res2, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err != nil {
		t.Fatalf("after deleting the output: %v", err)
	}
	if len(res2.Volumes) != 1 {
		t.Fatalf("volumes written = %d, want 1", len(res2.Volumes))
	}
	if res2.Outcome() != OutcomeComplete {
		t.Errorf("outcome = %v, want complete", res2.Outcome())
	}
}

// Switching profile must not collide at all: the names differ.
func TestConvert_AnotherProfileWritesAlongsideTheFirst(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 400, 600)

	plan, _ := convertAll(t, manga, Options{Profile: ProfileOriginal})
	res, err := Convert(context.Background(), plan, Options{Profile: ProfileCompact})
	if err != nil {
		t.Fatalf("converting the same volume at another quality: %v", err)
	}
	if len(res.Volumes) != 1 {
		t.Fatalf("volumes = %d, want 1", len(res.Volumes))
	}

	entries, _ := os.ReadDir(plan.Output)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	want := []string{"Vol_compact.pdf", "Vol_original.pdf"}
	if len(names) != 2 || names[0] != want[0] || names[1] != want[1] {
		t.Errorf("output dir = %v, want %v", names, want)
	}
}

// Converting into a different directory must work even when the default one
// is full of results.
func TestConvert_AnotherOutputDirectoryIsUsedAsGiven(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	plan, _ := convertAll(t, manga, Options{Profile: ProfileOriginal})
	plan.Output = filepath.Join(root, "elsewhere", "nested")

	res, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err != nil {
		t.Fatalf("converting into a new directory: %v", err)
	}
	if dir := filepath.Dir(res.Volumes[0].Path); dir != plan.Output {
		t.Errorf("wrote into %q, want %q", dir, plan.Output)
	}
}

// ── conflict policies ────────────────────────────────────────────────────────

func TestConvert_ConflictPolicies(t *testing.T) {
	setup := func(t *testing.T) (*Plan, string) {
		t.Helper()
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
		return plan, existing
	}

	t.Run("skip leaves the file alone", func(t *testing.T) {
		plan, existing := setup(t)
		res, _ := Convert(context.Background(), plan, Options{OnConflict: ConflictSkip})
		if got, _ := os.ReadFile(existing); string(got) != "precious" {
			t.Fatal("the existing PDF was overwritten")
		}
		if len(res.Conflicts()) != 1 {
			t.Fatal("the conflict was not reported")
		}
	})

	t.Run("replace writes over it", func(t *testing.T) {
		plan, existing := setup(t)
		res, err := Convert(context.Background(), plan, Options{OnConflict: ConflictReplace})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Volumes) != 1 {
			t.Fatal("nothing was written")
		}
		if got, _ := os.ReadFile(existing); string(got) == "precious" {
			t.Fatal("replace did not replace the file")
		}
	})

	t.Run("rename keeps both", func(t *testing.T) {
		plan, existing := setup(t)
		res, err := Convert(context.Background(), plan, Options{OnConflict: ConflictRename})
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(existing); string(got) != "precious" {
			t.Fatal("rename clobbered the original anyway")
		}
		if res.Volumes[0].Path == existing {
			t.Fatal("rename wrote to the same path")
		}
		if _, err := os.Stat(res.Volumes[0].Path); err != nil {
			t.Fatalf("the renamed file is missing: %v", err)
		}
		if !strings.Contains(filepath.Base(res.Volumes[0].Path), "Vol_original") {
			t.Errorf("renamed to %q, which no longer identifies the volume", filepath.Base(res.Volumes[0].Path))
		}
	})
}

// ── the result model ─────────────────────────────────────────────────────────

// Two volumes left out were reported as "2 pages skipped". A volume is not a
// page, and the difference is the difference between a cosmetic warning and a
// missing book.
func TestResult_SeparatesSkippedVolumesFromSkippedPages(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Series")
	writeJPEG(t, filepath.Join(manga, "Vol01", "001.jpg"), 200, 300)
	writeJPEG(t, filepath.Join(manga, "Vol02", "001.jpg"), 200, 300)
	writeJPEG(t, filepath.Join(manga, "Vol03", "001.jpg"), 200, 300)
	// Vol03 gets a second page that cannot be decoded.
	if err := os.WriteFile(filepath.Join(manga, "Vol03", "002.jpg"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	// Convert once so Vol01 and Vol02 are in the way on the second run.
	if _, err := Convert(context.Background(), plan, Options{}); err != nil {
		t.Fatal(err)
	}
	os.Remove(plan.OutputPath(plan.Volumes[2], ProfileOriginal)) // free Vol03 only

	res, err := Convert(context.Background(), plan, Options{})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if n := len(res.SkippedVolumes()); n != 2 {
		t.Errorf("skipped volumes = %d, want 2", n)
	}
	if n := len(res.SkippedPages()); n != 1 {
		t.Errorf("skipped pages = %d, want 1", n)
	}
	if res.Outcome() != OutcomePartial {
		t.Errorf("outcome = %v, want partial", res.Outcome())
	}
}

// Nothing written is not a success, however it is dressed up.
func TestResult_NothingWrittenIsNotSuccess(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	plan, _ := convertAll(t, manga, Options{})
	res, err := Convert(context.Background(), plan, Options{})
	if err != ErrNoOutput {
		t.Fatalf("err = %v, want ErrNoOutput", err)
	}
	if res.Outcome() != OutcomeNothing {
		t.Errorf("outcome = %v, want nothing", res.Outcome())
	}
}

func TestResult_CleanRunIsComplete(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Vol")
	writeJPEG(t, filepath.Join(manga, "001.jpg"), 200, 300)

	_, res := convertAll(t, manga, Options{})
	if res.Outcome() != OutcomeComplete {
		t.Errorf("outcome = %v, want complete", res.Outcome())
	}
	if len(res.Skipped) != 0 {
		t.Errorf("unexpected skips: %v", res.Skipped)
	}
}

// ── stray images in the source root ──────────────────────────────────────────

// Pointing the tool at a folder that happens to hold a stray image next to the
// real volume folders produced a PDF of that stray image, named after the
// folder. The volume must still be offered — a loose page might be wanted —
// but nothing incidental gets converted without being asked for.
func TestScan_LooseRootImagesBesideVolumesAreNotSelectedByDefault(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "project")
	writeJPEG(t, filepath.Join(src, "Manga", "001.jpg"), 200, 300)
	writeJPEG(t, filepath.Join(src, "logo.jpg"), 64, 64)

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Volumes) != 2 {
		t.Fatalf("volumes = %d, want 2 (the folder and the loose image)", len(plan.Volumes))
	}
	for _, v := range plan.Volumes {
		if v.Shallow && v.Selected {
			t.Errorf("the loose-image volume %q is selected by default", v.Name)
		}
		if !v.Shallow && !v.Selected {
			t.Errorf("the real volume %q is not selected", v.Name)
		}
	}

	res, err := Convert(context.Background(), plan, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range res.Volumes {
		if v.Name == "project" {
			t.Error("the stray image was converted anyway")
		}
	}
}

// A folder of loose images with no subfolders is the ordinary case and must
// still be converted without being switched on by hand.
func TestScan_AFolderOfLooseImagesIsStillSelected(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Oneshot")
	writeJPEG(t, filepath.Join(src, "001.jpg"), 200, 300)

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Volumes) != 1 || !plan.Volumes[0].Selected {
		t.Fatalf("a plain folder of pages must be selected: %+v", plan.Volumes)
	}
}

// The command line keeps the original tool's behaviour: everything it finds
// under the folder you named gets converted.
func TestPlan_SelectAllRestoresTheCommandLineContract(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Mixed")
	writeJPEG(t, filepath.Join(src, "Vol02", "001.jpg"), 200, 300)
	writeJPEG(t, filepath.Join(src, "001.jpg"), 200, 300)

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	plan.SelectAll()
	if n := len(plan.Selected()); n != 2 {
		t.Fatalf("selected = %d, want 2", n)
	}
}

// Before converting, a front end must be able to say exactly which files are
// in the way — so the user is asked once, up front, rather than finding out
// volume by volume afterwards.
func TestPlan_ConflictsListsExistingOutputFiles(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Series")
	writeJPEG(t, filepath.Join(manga, "Vol01", "001.jpg"), 200, 300)
	writeJPEG(t, filepath.Join(manga, "Vol02", "001.jpg"), 200, 300)

	plan, err := Scan(context.Background(), manga)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Conflicts(ProfileOriginal); len(got) != 0 {
		t.Fatalf("conflicts before converting = %v, want none", got)
	}
	if _, err := Convert(context.Background(), plan, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := plan.Conflicts(ProfileOriginal); len(got) != 2 {
		t.Errorf("conflicts after converting = %v, want 2", got)
	}
	if got := plan.Conflicts(ProfileCompact); len(got) != 0 {
		t.Errorf("another profile reports conflicts %v, but writes different names", got)
	}
}

// ── choosing an output folder ────────────────────────────────────────────────

func TestCheckOutput(t *testing.T) {
	root := t.TempDir()

	existing := filepath.Join(root, "out")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if st := CheckOutput(existing); !st.OK() || !st.Exists || st.WillCreate {
		t.Errorf("an existing writable folder: %+v", st)
	}

	fresh := filepath.Join(root, "new", "nested")
	if st := CheckOutput(fresh); !st.OK() || st.Exists || !st.WillCreate {
		t.Errorf("a folder that can be created: %+v", st)
	}

	file := filepath.Join(root, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := CheckOutput(file); st.OK() {
		t.Error("a plain file was accepted as an output folder")
	}
	if st := CheckOutput(filepath.Join(file, "under")); st.OK() {
		t.Error("a path running through a file was accepted")
	}

	if st := CheckOutput(""); st.OK() {
		t.Error("an empty path was accepted")
	}

	// A folder with no write permission must be rejected before converting,
	// not discovered when the first PDF fails to open.
	locked := filepath.Join(root, "locked")
	if err := os.MkdirAll(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission cannot be tested")
	}
	if st := CheckOutput(locked); st.OK() {
		t.Error("a read-only folder was accepted")
	}
	if st := CheckOutput(filepath.Join(locked, "under")); st.OK() {
		t.Error("creating inside a read-only folder was accepted")
	}
}
