package core

import (
	"bytes"
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// The approved quality targets. A profile that drops below its target is
// degrading pages more than the user agreed to.
const (
	balancedSSIMTarget = 0.995
	compactSSIMTarget  = 0.990
)

// realPages returns a handful of pages from the real manga kept in the working
// tree for development. Synthetic fixtures cannot stand in for this: screentone
// and small lettering are exactly where JPEG misbehaves.
func realVolume(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "Omoide Emanon", "omoide_emanon_part1_[kumo]")
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("real manga corpus not present (%v)", err)
	}
	return dir
}

func realPages(t *testing.T) []string {
	t.Helper()
	dir := realVolume(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("real manga corpus not present (%v) — skipping quality calibration", err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !isImageExt(filepath.Ext(e.Name())) {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	if len(out) < 10 {
		t.Skip("too few real pages to calibrate against")
	}
	// A spread across the volume: cover art, dialogue, screentone.
	picks := []int{2, 10, 18, 20, 36, 50, 60}
	var sel []string
	for _, i := range picks {
		if i < len(out) {
			sel = append(sel, out[i])
		}
	}
	return sel
}

// measureProfile encodes a page through a profile and reports the SSIM of the
// result against the source, plus the size ratio.
func measureProfile(t *testing.T, path string, prof Profile) (score, ratio float64) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	srcImg, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	out, err := encodePage(raw, prof)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	outImg, _, err := image.Decode(bytes.NewReader(out.data))
	if err != nil {
		t.Fatalf("%s re-decode: %v", filepath.Base(path), err)
	}
	a, b := grayOf(srcImg), grayOf(outImg)
	if a.Bounds() != b.Bounds() {
		// A resampled page cannot be compared pixel to pixel; the resolution
		// floor is what guards those, tested separately.
		return -1, float64(len(out.data)) / float64(len(raw))
	}
	return ssim(a, b), float64(len(out.data)) / float64(len(raw))
}

// The profiles must actually hit the quality they promise, measured on real
// manga rather than asserted from the quality number handed to the encoder —
// jpegli's scale is not libjpeg's, so the setting alone proves nothing.
func TestProfiles_MeetTheirQualityTargetsOnRealManga(t *testing.T) {
	pages := realPages(t)

	for _, tc := range []struct {
		prof   Profile
		target float64
	}{
		{ProfileBalanced, balancedSSIMTarget},
		{ProfileCompact, compactSSIMTarget},
	} {
		t.Run(tc.prof.String(), func(t *testing.T) {
			var worst = 1.0
			var worstPage string
			var totalRatio float64
			for _, p := range pages {
				score, ratio := measureProfile(t, p, tc.prof)
				totalRatio += ratio
				if score < 0 {
					continue // resampled; compared by the resolution floor instead
				}
				t.Logf("  %-34s ssim=%.5f  size=%.0f%%", filepath.Base(p), score, ratio*100)
				if score < worst {
					worst, worstPage = score, filepath.Base(p)
				}
			}
			t.Logf("  worst %.5f on %s, mean size %.0f%%",
				worst, worstPage, totalRatio/float64(len(pages))*100)
			if worst < tc.target {
				t.Errorf("%s fell to SSIM %.5f on %s, below its %.3f target — "+
					"lower the quality setting's aggressiveness",
					tc.prof, worst, worstPage, tc.target)
			}
		})
	}
}

// Whatever the profile, a page must never be resampled below the point where
// small lettering stops being legible.
func TestProfiles_NeverResampleBelowTheReadabilityFloor(t *testing.T) {
	for _, prof := range []Profile{ProfileBalanced, ProfileCompact} {
		p := prof.params()
		if p.resampleTo != 0 && p.resampleTo < minShortEdge {
			t.Errorf("%s resamples to %d px, below the %d px floor", prof, p.resampleTo, minShortEdge)
		}
		if p.resampleAbove != 0 && p.resampleAbove < p.resampleTo {
			t.Errorf("%s would enlarge pages (%d -> %d)", prof, p.resampleAbove, p.resampleTo)
		}
	}
}

// The sizes the profiles reach on the owner's real volume, as measured when
// they were calibrated. They are a regression bound, not a goal: a change that
// makes a profile produce a noticeably different file has changed what the
// owner gets, and should be a deliberate decision rather than a side effect.
//
// The bound is deliberately loose at five per cent. It is there to catch a
// ladder that stopped working, a gate that stopped gating, or an encoder that
// changed under us — not to pin the output to the byte.
var profileSizeBaseline = map[Profile]int64{
	ProfileOriginal: 43_614_866, // pages embedded untouched
	ProfileBalanced: 39_961_891,
	ProfileCompact:  30_329_977,
}

func TestProfileOutputSizesHaveNotDrifted(t *testing.T) {
	if testing.Short() {
		t.Skip("converts the real corpus three times")
	}
	src := realVolume(t)

	for prof, want := range profileSizeBaseline {
		t.Run(prof.String(), func(t *testing.T) {
			plan, err := Scan(context.Background(), src)
			if err != nil {
				t.Fatal(err)
			}
			plan.Output = t.TempDir()
			plan.SelectAll()
			res, err := Convert(context.Background(), plan, Options{Profile: prof})
			if err != nil {
				t.Fatal(err)
			}
			got := res.OutputBytes
			drift := float64(got-want) / float64(want) * 100
			t.Logf("%s: %d bytes, baseline %d (%+.2f%%)", prof, got, want, drift)
			if drift > 5 || drift < -5 {
				t.Errorf("%s produced %d bytes against a baseline of %d (%+.2f%%) — "+
					"the compression behaviour changed", prof, got, want, drift)
			}
		})
	}
}
