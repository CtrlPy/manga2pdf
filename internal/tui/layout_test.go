package tui

import (
	"strings"
	"testing"
)

// A release is called omoide_emanon_part1_[kumo] and omoide_emanon_part2_
// [kumo]. Cutting the tail prints the same name twice and the reader cannot
// tell which volume they are about to convert.
func TestLongVolumeNamesStayDistinguishable(t *testing.T) {
	a := "omoide_emanon_part1_[kumo]"
	b := "omoide_emanon_part2_[kumo]"
	fit := nameFitter([]string{a, b})
	for _, width := range []int{8, 12, 16, 20, 24} {
		fa, fb := fit(a, width), fit(b, width)
		if fa == fb {
			t.Errorf("at %d columns both volumes read %q", width, fa)
		}
		if cols(fa) > width {
			t.Errorf("at %d columns %q occupies %d", width, fa, cols(fa))
		}
	}
}

// Every fit measures in columns, so a name in Japanese is not drawn twice as
// wide as the space it was given.
func TestFitsMeasureInColumnsNotRunes(t *testing.T) {
	name := "鋼の錬金術師" // six runes, twelve columns
	if cols(name) != 12 {
		t.Fatalf("cols(%q) = %d, want 12", name, cols(name))
	}
	for _, fit := range []struct {
		name string
		fn   func(string, int) string
	}{{"fitRight", fitRight}, {"fitLeft", fitLeft}, {"fitMiddle", fitMiddle}} {
		for _, n := range []int{1, 2, 3, 5, 8, 11, 12, 20} {
			got := fit.fn(name, n)
			if cols(got) > n {
				t.Errorf("%s(%q, %d) = %q, which is %d columns", fit.name, name, n, got, cols(got))
			}
		}
	}
}

// Truncation must never cut a character in half, which byte slicing does.
func TestFitsNeverSplitACharacter(t *testing.T) {
	for _, s := range []string{"Зоря над морем", "鋼の錬金術師", "Ωμέγα", "emánon"} {
		for n := 1; n <= cols(s)+2; n++ {
			for _, got := range []string{fitRight(s, n), fitLeft(s, n), fitMiddle(s, n)} {
				if !utf8Valid(got) {
					t.Errorf("fitting %q to %d produced invalid text %q", s, n, got)
				}
			}
		}
	}
}

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == '�' {
			return false
		}
	}
	return true
}

// A string that already fits comes back untouched, ellipsis and all.
func TestFitsLeaveShortStringsAlone(t *testing.T) {
	const s = "Vol01"
	if fitRight(s, 10) != s || fitLeft(s, 10) != s || fitMiddle(s, 10) != s {
		t.Error("a string shorter than the space it was given was changed")
	}
}

// The panes have to divide sensibly from a small terminal to a wide one, and
// neither may squeeze the other out.
func TestPaneWidthsAdaptToTheTerminal(t *testing.T) {
	names := []string{"omoide_emanon_part1_[kumo]", "omoide_emanon_part2_[kumo]"}
	for _, size := range [][2]int{{60, 18}, {80, 24}, {115, 32}, {200, 50}} {
		w, h := size[0], size[1]
		l := planLayout(w, h, names, 86)

		if l.left < minLeftPane {
			t.Errorf("%dx%d: volumes pane is %d columns, below the floor of %d",
				w, h, l.left, minLeftPane)
		}
		if right := w - l.left - 3; right < 1 {
			t.Errorf("%dx%d: pages pane has %d columns left", w, h, right)
		}
		if l.left > w*maxLeftPanePct/100 && l.left > minLeftPane {
			t.Errorf("%dx%d: volumes pane takes %d of %d columns", w, h, l.left, w)
		}
		if l.gridCols() < 1 || l.gridRows() < 1 {
			t.Errorf("%dx%d: thumbnail grid is %dx%d", w, h, l.gridCols(), l.gridRows())
		}
	}
}

// A wide terminal should spend the room on the content, not leave the panes
// at the size a narrow one needed.
func TestAWiderTerminalShowsMore(t *testing.T) {
	names := []string{"omoide_emanon_part1_[kumo]"}
	narrow := planLayout(80, 24, names, 86)
	wide := planLayout(200, 50, names, 86)

	if wide.gridCols() <= narrow.gridCols() {
		t.Errorf("200 columns fits %d thumbnails across, 80 fits %d",
			wide.gridCols(), narrow.gridCols())
	}
	if wide.gridRows() <= narrow.gridRows() {
		t.Errorf("50 rows fits %d thumbnails down, 24 fits %d",
			wide.gridRows(), narrow.gridRows())
	}
	if wide.thumbW < narrow.thumbW {
		t.Error("the wider terminal drew smaller thumbnails")
	}
}

// Short names must not leave a half-empty pane the pages could have used.
func TestShortNamesDoNotReserveSpace(t *testing.T) {
	short := planLayout(120, 32, []string{"Vol01", "Vol02"}, 86)
	long := planLayout(120, 32, []string{"omoide_emanon_part1_[kumo]_extended_edition"}, 86)
	if short.left >= long.left {
		t.Errorf("short names reserved %d columns, long names %d", short.left, long.left)
	}
	if short.gridCols() <= long.gridCols() {
		t.Errorf("short names left room for %d thumbnails, long names %d",
			short.gridCols(), long.gridCols())
	}
}

// A guard against the layout silently returning nonsense on a window smaller
// than the interface supports.
func TestLayoutSurvivesATinyWindow(t *testing.T) {
	for _, size := range [][2]int{{20, 6}, {40, 10}, {1, 1}} {
		l := planLayout(size[0], size[1], []string{strings.Repeat("x", 200)}, 9999)
		if l.thumbW < 1 || l.thumbH < 1 {
			t.Errorf("%dx%d: thumbnail is %dx%d", size[0], size[1], l.thumbW, l.thumbH)
		}
		if l.gridCols() < 1 || l.gridRows() < 1 {
			t.Errorf("%dx%d: grid is %dx%d", size[0], size[1], l.gridCols(), l.gridRows())
		}
	}
}

// What the names actually look like once shortened, so a regression in the
// windowing is visible as text rather than as a failed inequality.
func TestWhatShortenedNamesLookLike(t *testing.T) {
	names := []string{"omoide_emanon_part1_[kumo]", "omoide_emanon_part2_[kumo]"}
	fit := nameFitter(names)
	for _, width := range []int{10, 14, 18, 26} {
		t.Logf("%2d: %q  %q", width, fit(names[0], width), fit(names[1], width))
	}
}

// Names with nothing in common keep their beginnings, which is what tells
// them apart.
func TestUnrelatedNamesKeepTheirBeginnings(t *testing.T) {
	names := []string{"Akira", "Berserk volume one", "Vagabond"}
	fit := nameFitter(names)
	if got := fit("Berserk volume one", 10); !strings.HasPrefix(got, "Berserk") {
		t.Errorf("got %q, want it to start with Berserk", got)
	}
}

// A listing holds names that have nothing to do with each other next to names
// that differ only in their last character. Shortening has to keep each one
// distinct from the others it is actually beside — a rule about the whole list
// at once gives up as soon as one unrelated name joins it.
func TestNamesStayDistinctAmongUnrelatedNeighbours(t *testing.T) {
	names := []string{
		"Berserk, the Black Swordsman",
		"notes",
		"Yokohama Kaidashi Kikou v01",
		"Yokohama Kaidashi Kikou v02",
		"Hoshi no Koe [raw].cbz",
	}
	fit := nameFitter(names)
	for _, width := range []int{8, 11, 14, 20, 27} {
		a := fit("Yokohama Kaidashi Kikou v01", width)
		b := fit("Yokohama Kaidashi Kikou v02", width)
		if a == b {
			t.Errorf("at %d columns both volumes read %q", width, a)
		}
		if cols(a) > width || cols(b) > width {
			t.Errorf("at %d columns the names are %d and %d wide", width, cols(a), cols(b))
		}
		// A name with nothing in common with the rest keeps its beginning,
		// which is what identifies it.
		if got := fit("Berserk, the Black Swordsman", width); width >= 4 &&
			!strings.HasPrefix(got, "B") {
			t.Errorf("at %d columns an unrelated name reads %q", width, got)
		}
	}
}

// One name being the beginning of another is the case that has no
// distinguishing middle at all; it must still come back something readable.
func TestANameThatIsThePrefixOfAnotherStillFits(t *testing.T) {
	names := []string{"Vol1", "Vol10", "Vol100"}
	fit := nameFitter(names)
	for _, n := range names {
		for width := 1; width <= 8; width++ {
			if got := fit(n, width); cols(got) > width {
				t.Errorf("fit(%q, %d) = %q, %d columns", n, width, got, cols(got))
			}
		}
	}
}
