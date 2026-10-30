package core

import (
	"math/rand"
	"sort"
	"testing"
)

// The ordering contract inherited from the original Python implementation:
//
//	re.split(r"(\d+)", s) -> digit runs compare as integers, the rest
//	compares case-insensitively as text.
//
// Page order is the one thing a reader cannot work around, so these cases are
// deliberately drawn from real scanlation naming.
func TestNaturalLess_PageOrder(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "numeric runs compare as numbers, not text",
			in:   []string{"ch10", "ch9", "ch1", "ch100", "ch2"},
			want: []string{"ch1", "ch2", "ch9", "ch10", "ch100"},
		},
		{
			name: "zero padding does not change the order",
			in:   []string{"010.png", "002.png", "1.png", "0003.png"},
			want: []string{"1.png", "002.png", "0003.png", "010.png"},
		},
		{
			name: "comparison is case-insensitive",
			in:   []string{"Vol02", "vol01", "VOL03"},
			want: []string{"vol01", "Vol02", "VOL03"},
		},
		{
			name: "nested chapter paths sort by each segment in turn",
			in: []string{
				"Ch010/001.png", "Ch002/010.png", "Ch002/002.png", "Ch001/001.png",
			},
			want: []string{
				"Ch001/001.png", "Ch002/002.png", "Ch002/010.png", "Ch010/001.png",
			},
		},
		{
			name: "real scanlation names, including a double-page spread and a suffix",
			in: []string{
				"omoide_emanon_004-005.jpg",
				"omoide_emanon_002.jpg",
				"omoide_emanon_000b.jpg",
				"omoide_emanon_000a.jpg",
				"omoide_emanon_010.png",
				"omoide_emanon_003.jpg",
			},
			want: []string{
				"omoide_emanon_000a.jpg",
				"omoide_emanon_000b.jpg",
				"omoide_emanon_002.jpg",
				"omoide_emanon_003.jpg",
				"omoide_emanon_004-005.jpg",
				"omoide_emanon_010.png",
			},
		},
		{
			name: "a leading number sorts before a leading letter",
			in:   []string{"cover.png", "01.png", "zz.png", "2.png"},
			want: []string{"01.png", "2.png", "cover.png", "zz.png"},
		},
		{
			name: "digits inside a word are still compared numerically",
			in:   []string{"p1a", "p1b", "p10a", "p2a"},
			want: []string{"p1a", "p1b", "p2a", "p10a"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := append([]string(nil), tc.in...)
			sort.Slice(got, func(i, j int) bool { return NaturalLess(got[i], got[j]) })
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("order mismatch\n got: %v\nwant: %v", got, tc.want)
				}
			}
		})
	}
}

// A comparator that is not a strict weak ordering makes sort.Slice produce
// results that depend on input order, which would scramble pages unpredictably.
func TestNaturalLess_IsStrictWeakOrdering(t *testing.T) {
	names := []string{
		"001.png", "002.png", "010.png", "ch1/001.png", "ch1/002.png",
		"ch10/001.png", "ch2/001.png", "cover.jpg", "Cover.jpg", "",
		"1", "01", "001", "a1b2", "a1b10", "a01b2",
	}

	for _, a := range names {
		if NaturalLess(a, a) {
			t.Errorf("irreflexivity violated: %q < %q", a, a)
		}
		for _, b := range names {
			if NaturalLess(a, b) && NaturalLess(b, a) {
				t.Errorf("asymmetry violated: %q and %q are both less than each other", a, b)
			}
			for _, c := range names {
				if NaturalLess(a, b) && NaturalLess(b, c) && !NaturalLess(a, c) {
					t.Errorf("transitivity violated: %q < %q < %q but not %q < %q", a, b, c, a, c)
				}
			}
		}
	}

	// Sorting the same set from different starting permutations must converge.
	rng := rand.New(rand.NewSource(1))
	base := append([]string(nil), names...)
	sort.Slice(base, func(i, j int) bool { return NaturalLess(base[i], base[j]) })
	for round := 0; round < 50; round++ {
		shuffled := append([]string(nil), names...)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		sort.Slice(shuffled, func(i, j int) bool { return NaturalLess(shuffled[i], shuffled[j]) })
		for i := range shuffled {
			if shuffled[i] != base[i] {
				t.Fatalf("sort is not deterministic across input permutations\n got: %v\nwant: %v", shuffled, base)
			}
		}
	}
}

// Numbers long enough to overflow int64 appear in some release naming; they
// must not wrap around into the wrong order.
func TestNaturalLess_VeryLongDigitRuns(t *testing.T) {
	in := []string{
		"p99999999999999999999999.png",
		"p00000000000000000000001.png",
		"p99999999999999999999998.png",
	}
	want := []string{
		"p00000000000000000000001.png",
		"p99999999999999999999998.png",
		"p99999999999999999999999.png",
	}
	got := append([]string(nil), in...)
	sort.Slice(got, func(i, j int) bool { return NaturalLess(got[i], got[j]) })
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("huge numbers mis-ordered\n got: %v\nwant: %v", got, want)
		}
	}
}
