package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A front end showing a queue while a conversion runs has to say what became
// of the volumes already behind it. Progress alone says which one is being
// written, not whether the one before it was written at all — and a failed
// volume shown as done is the screen telling the user they have a book they
// do not have.

func TestConvert_ReportsWhatBecameOfEachVolume(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Series")
	for _, v := range []string{"Vol01", "Vol02", "Vol03"} {
		writeJPEG(t, filepath.Join(src, v, "001.jpg"), 200, 280)
		writeJPEG(t, filepath.Join(src, v, "002.jpg"), 200, 280)
	}
	// Vol02 has nothing readable in it, so no file can be written for it.
	for _, n := range []string{"001.jpg", "002.jpg"} {
		if err := os.WriteFile(filepath.Join(src, "Vol02", n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plan := mustScan(t, src)
	plan.Output = filepath.Join(root, "out")
	plan.SelectAll()

	type done struct {
		name string
		ok   bool
	}
	var finished []done
	if _, err := Convert(context.Background(), plan, Options{
		Profile: ProfileOriginal,
		OnVolume: func(name string, skip *Skipped) {
			finished = append(finished, done{name, skip == nil})
		},
	}); err != nil {
		t.Fatal(err)
	}

	if len(finished) != 3 {
		t.Fatalf("heard about %d volumes, want 3: %+v", len(finished), finished)
	}
	want := []done{{"Vol01", true}, {"Vol02", false}, {"Vol03", true}}
	for i, w := range want {
		if finished[i] != w {
			t.Errorf("volume %d came back %+v, want %+v", i, finished[i], w)
		}
	}
}

// Each one is reported as it finishes, not all of them at the end: a queue
// that only fills in once the run is over is not a queue.
func TestConvert_ReportsAVolumeBeforeTheNextOneStarts(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Series")
	for _, v := range []string{"Vol01", "Vol02"} {
		writeJPEG(t, filepath.Join(src, v, "001.jpg"), 200, 280)
	}
	plan := mustScan(t, src)
	plan.Output = filepath.Join(root, "out")
	plan.SelectAll()

	var order []string
	if _, err := Convert(context.Background(), plan, Options{
		Profile: ProfileOriginal,
		Progress: func(p Progress) {
			order = append(order, "page "+p.VolumeName)
		},
		OnVolume: func(name string, _ *Skipped) {
			order = append(order, "done "+name)
		},
	}); err != nil {
		t.Fatal(err)
	}

	// The first volume is reported done before the second one's pages start.
	doneFirst, startedSecond := -1, -1
	for i, s := range order {
		if s == "done Vol01" && doneFirst < 0 {
			doneFirst = i
		}
		if s == "page Vol02" && startedSecond < 0 {
			startedSecond = i
		}
	}
	if doneFirst < 0 || startedSecond < 0 {
		t.Fatalf("the run did not report both: %v", order)
	}
	if doneFirst > startedSecond {
		t.Errorf("Vol01 was reported done after Vol02 started: %v", order)
	}
}

// A volume left alone because its file is already there is not a failure, and
// the queue should not show it as one.
func TestConvert_AnExistingFileIsReportedAsItsOwnOutcome(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Series")
	writeJPEG(t, filepath.Join(src, "Vol01", "001.jpg"), 200, 280)
	plan := mustScan(t, src)
	plan.Output = filepath.Join(root, "out")
	plan.SelectAll()

	if _, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal}); err != nil {
		t.Fatal(err)
	}
	var got *Skipped
	// The second run writes nothing, which is an error in its own right —
	// what is being checked is what it said about the volume on the way.
	if _, err := Convert(context.Background(), plan, Options{
		Profile:  ProfileOriginal,
		OnVolume: func(_ string, skip *Skipped) { got = skip },
	}); err != nil && !errors.Is(err, ErrNoOutput) {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("the second run reported the volume as written")
	}
	if got.Kind != SkipExists {
		t.Errorf("reported as %v, want the file already being there", got.Kind)
	}
}
