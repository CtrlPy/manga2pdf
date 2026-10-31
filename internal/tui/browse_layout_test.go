package tui

import "testing"

// The browser is two panes: the listing on the left, and what was found inside
// the row under the cursor on the right. Neither may squeeze the other out of
// existence, at any size the interface claims to support.

func TestBrowsePanesAdaptToTheTerminal(t *testing.T) {
	names := []string{"omoide_emanon_part1_[kumo]", "omoide_emanon_part2_[kumo].cbz"}
	for _, size := range [][2]int{{60, 18}, {80, 24}, {115, 32}, {200, 50}} {
		w, h := size[0], size[1]
		l := browseLayout(w, h, names, 10)

		if l.left < minBrowsePane {
			t.Errorf("%dx%d: listing is %d columns, below the floor of %d",
				w, h, l.left, minBrowsePane)
		}
		if right := w - l.left - 3; right < 1 {
			t.Errorf("%dx%d: the structure pane has %d columns left", w, h, right)
		}
		if l.bottom <= l.top {
			t.Errorf("%dx%d: the panes are %d rows tall", w, h, l.bottom-l.top)
		}
	}
}

// A listing of short names must not reserve columns the structure pane could
// have used to spell out a volume.
func TestBrowseShortNamesDoNotReserveSpace(t *testing.T) {
	short := browseLayout(120, 32, []string{"Akira", "Berserk"}, 10)
	long := browseLayout(120, 32, []string{"omoide_emanon_part1_[kumo]_extended"}, 10)
	if short.left >= long.left {
		t.Errorf("short names took %d columns, long names %d", short.left, long.left)
	}
}

// Even an absurd name cannot push the structure pane off the screen.
func TestBrowseLongNamesCannotSwallowTheOtherPane(t *testing.T) {
	l := browseLayout(80, 24, []string{string(make([]byte, 0)) + repeat("x", 300)}, 10)
	if right := 80 - l.left - 3; right < structureFloor {
		t.Errorf("the structure pane was left %d columns, want at least %d", right, structureFloor)
	}
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

// The two trees share what rows there are. Whatever the split, neither may
// vanish and together they may never ask for more rows than exist — drawing
// past the bottom of a pane writes over the key bar.
func TestTheTwoTreesShareTheRowsTheyHave(t *testing.T) {
	cases := []struct{ rows, want1, want2 int }{
		{20, 3, 3}, {8, 12, 12}, {4, 12, 10}, {2, 9, 9}, {1, 5, 5},
		{0, 4, 4}, {6, 1, 1}, {5, 10, 0}, {5, 0, 10}, {3, 2, 7},
	}
	for _, c := range cases {
		n1, n2 := shareRows(c.rows, c.want1, c.want2)
		if n1 < 0 || n2 < 0 {
			t.Errorf("rows=%d want=%d,%d gave %d,%d", c.rows, c.want1, c.want2, n1, n2)
		}
		if n1+n2 > c.rows {
			t.Errorf("rows=%d want=%d,%d asked for %d+%d rows",
				c.rows, c.want1, c.want2, n1, n2)
		}
		if n1 > c.want1 || n2 > c.want2 {
			t.Errorf("rows=%d want=%d,%d gave more than asked: %d,%d",
				c.rows, c.want1, c.want2, n1, n2)
		}
		// With room for both, both get at least one line: a tree shown as a
		// heading and nothing else says less than nothing.
		if c.rows >= 2 && c.want1 > 0 && c.want2 > 0 && (n1 == 0 || n2 == 0) {
			t.Errorf("rows=%d want=%d,%d left one tree empty: %d,%d",
				c.rows, c.want1, c.want2, n1, n2)
		}
	}
}

// When there is room for everything, everything is shown.
func TestTheTreesAreWholeWhenTheyFit(t *testing.T) {
	n1, n2 := shareRows(20, 4, 4)
	if n1 != 4 || n2 != 4 {
		t.Errorf("with 20 rows for 4+4 lines got %d,%d", n1, n2)
	}
}
