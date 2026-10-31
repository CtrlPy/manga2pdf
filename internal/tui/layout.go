package tui

import (
	"strconv"

	"github.com/mattn/go-runewidth"
)

// Everything here measures in *columns*, not bytes and not runes. A manga
// volume is as likely to be called 鋼の錬金術師 as Vol01, and a CJK glyph
// occupies two columns: counting bytes puts the dividing line through the
// middle of a character, and counting runes draws the pane half as wide as
// what lands on screen.

// cols is the number of terminal columns a string occupies.
func cols(s string) int { return runewidth.StringWidth(s) }

// longestOf is the width of the widest of these strings, in columns.
func longestOf(names []string) int {
	longest := 0
	for _, n := range names {
		if c := cols(n); c > longest {
			longest = c
		}
	}
	return longest
}

// fitRight keeps the beginning of a string — the right choice when what
// follows is less important than what starts it, as in a heading.
func fitRight(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if cols(s) <= n {
		return s
	}
	if n < 2 {
		return "…"
	}
	return runewidth.Truncate(s, n, "…")
}

// fitLeft keeps the end of a string. For a path being typed, or one whose
// last component identifies it, the tail is what the reader is looking for.
func fitLeft(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if cols(s) <= n {
		return s
	}
	if n < 2 {
		return "…"
	}
	r := []rune(s)
	want := n - 1 // room for the ellipsis
	width := 0
	i := len(r)
	for i > 0 {
		cw := runewidth.RuneWidth(r[i-1])
		if width+cw > want {
			break
		}
		width += cw
		i--
	}
	return "…" + string(r[i:])
}

// fitMiddle keeps both ends and drops the middle. Volume names are the case
// this exists for: a release is called omoide_emanon_part1_[kumo] and
// omoide_emanon_part2_[kumo], and the character that tells them apart is in
// the middle. Cutting the tail would print the same name twice.
func fitMiddle(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if cols(s) <= n {
		return s
	}
	if n < 5 {
		return fitRight(s, n)
	}
	// The tail gets slightly more than half, because that is where a volume
	// number and a group tag live.
	tail := (n - 1) / 2
	head := n - 1 - tail

	r := []rune(s)
	var hi, hw int
	for hi < len(r) {
		cw := runewidth.RuneWidth(r[hi])
		if hw+cw > head {
			break
		}
		hw += cw
		hi++
	}
	ti, tw := len(r), 0
	for ti > hi {
		cw := runewidth.RuneWidth(r[ti-1])
		if tw+cw > tail {
			break
		}
		tw += cw
		ti--
	}
	return string(r[:hi]) + "…" + string(r[ti:])
}

// fitAround shortens a string while keeping the rune span [from, to) whole.
// The window grows outward from that span until the budget is spent, and an
// ellipsis marks each side where text was dropped.
func fitAround(s string, from, to, n int) string {
	r := []rune(s)
	if from < 0 || to > len(r) || from >= to {
		return fitMiddle(s, n)
	}
	if cols(s) <= n {
		return s
	}
	core := string(r[from:to])
	if cols(core) >= n {
		// Even the distinguishing part is wider than the space. Anchor at its
		// start: the first character that differs is the one that matters.
		lead, budget := "", n
		if from > 0 {
			lead, budget = "…", n-1
		}
		return lead + fitRight(core, budget)
	}

	start, end := from, to
	budget := n - cols(core)
	if start > 0 {
		budget-- // the leading ellipsis
	}
	if end < len(r) {
		budget-- // the trailing ellipsis
	}

	// Reaching an end of the string is worth more than one more character in
	// the middle, because it also buys back the ellipsis that marked it.
	if end < len(r) && cols(string(r[end:])) <= budget+1 {
		budget -= cols(string(r[end:])) - 1
		end = len(r)
	}
	if start > 0 && cols(string(r[:start])) <= budget+1 {
		budget -= cols(string(r[:start])) - 1
		start = 0
	}

	// Otherwise grow towards the tail first: what follows a volume number is
	// usually a short group tag, and keeping it makes the name recognisable.
	for budget > 0 && (end < len(r) || start > 0) {
		grew := false
		if end < len(r) {
			if cw := runewidth.RuneWidth(r[end]); cw <= budget {
				budget -= cw
				end++
				grew = true
			}
		}
		if budget > 0 && start > 0 {
			if cw := runewidth.RuneWidth(r[start-1]); cw <= budget {
				budget -= cw
				start--
				grew = true
			}
		}
		if !grew {
			break
		}
	}

	out := string(r[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(r) {
		out += "…"
	}
	return out
}

// distinguishing works out, for each name, which part of it tells it apart
// from the others it is listed beside. That part is what has to survive being
// shortened: a release names its volumes omoide_emanon_part1_[kumo] and
// omoide_emanon_part2_[kumo], and cutting the tail prints the same name twice.
//
// The comparison is against the most similar other name rather than against
// all of them at once. A listing holds a folder called notes next to two that
// differ only in their last character, and a rule about what every name shares
// gives up the moment one unrelated name joins the list.
func distinguishing(names []string) [][2]int {
	rs := make([][]rune, len(names))
	for i, n := range names {
		rs[i] = []rune(n)
	}
	out := make([][2]int, len(names))
	for i := range rs {
		prefix, suffix := 0, 0
		for j := range rs {
			if i == j || string(rs[i]) == string(rs[j]) {
				continue
			}
			if p := commonHead(rs[i], rs[j]); p > prefix {
				prefix = p
			}
			if s := commonTail(rs[i], rs[j]); s > suffix {
				suffix = s
			}
		}
		from, to := prefix, len(rs[i])-suffix
		if from >= to {
			// One name is the beginning of another, or what they share from
			// each end meets in the middle. There is no distinguishing part to
			// protect, so the whole name is the answer.
			from, to = 0, len(rs[i])
		}
		out[i] = [2]int{from, to}
	}
	return out
}

func commonHead(a, b []rune) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func commonTail(a, b []rune) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

// nameFitter returns a function that shortens any one of these names to a
// width while keeping what distinguishes it from the others.
func nameFitter(names []string) func(string, int) string {
	spans := distinguishing(names)
	byName := make(map[string][2]int, len(names))
	for i, n := range names {
		if _, seen := byName[n]; !seen {
			byName[n] = spans[i]
		}
	}
	return func(s string, n int) string {
		sp, ok := byName[s]
		if !ok {
			return fitMiddle(s, n)
		}
		r := []rune(s)
		from, to := sp[0], sp[1]
		if from < 0 || to > len(r) || from >= to {
			return fitMiddle(s, n)
		}
		return fitAround(s, from, to, n)
	}
}

// layout is the geometry of one frame. It is computed once per repaint from
// the terminal size and what is actually being shown, so a 24-line window and
// a 60-line window are the same screen rather than two designs.
type layout struct {
	w, h int
	// left is the width of the VOLUMES pane; the divider sits on this column
	// and the right pane starts two columns later.
	left int
	// top and bottom bound the two panes, exclusive of the rules.
	top, bottom int
	// thumbW and thumbH are one page thumbnail in cells.
	thumbW, thumbH int
}

// Layout constants, from the approved concept read back as proportions rather
// than pixels: the volumes pane is about 30% of the width, and a page
// thumbnail is roughly as tall as a page is relative to its width.
const (
	minLeftPane    = 22
	maxLeftPanePct = 42
	// rightPaneFloor is what the pages pane needs before the volumes pane is
	// allowed to take any more: a heading and one thumbnail column.
	rightPaneFloor = 24
	// minGridCols is how many pages must stand side by side before the grid
	// reads as a volume rather than as a list.
	minGridCols = 4
)

// thumbLadder is the sizes a thumbnail may take, smallest first. A page is
// taller than it is wide, and a half-block cell is two pixels tall, so a cell
// box of w x h shows a page of w x 2h pixels: 10x7 is close to the 0.7 aspect
// of a scanned page.
var thumbLadder = [][2]int{{4, 3}, {6, 4}, {8, 6}, {10, 7}, {12, 9}, {14, 10}}

// planLayout works out the frame for the conversion plan. The volume names
// and the largest page count are what decide how wide the left pane wants to
// be: reserving a fixed width for either spends columns the page grid could
// have used.
func planLayout(w, h int, names []string, maxCount int) layout {
	l := layout{w: w, h: h, top: 6, bottom: h - 5}

	// What the left pane needs: the selection mark, a gap, the longest name,
	// a gap, the "already there" dot and the page count.
	longest := longestOf(names)
	countCols := len(strconv.Itoa(maxCount))
	if countCols < 1 {
		countCols = 1
	}
	// mark, gap, name, gap, the "already there" dot, gap, count, margin.
	want := 2 + 2 + longest + 2 + 1 + 1 + countCols + 1
	if want < minLeftPane {
		want = minLeftPane
	}

	max := w * maxLeftPanePct / 100
	if m := w - rightPaneFloor; m < max {
		max = m
	}
	if want > max {
		want = max
	}
	if want < minLeftPane {
		// A window too narrow for both panes gives the left one its floor and
		// lets the right one take what is left; drawPages copes with little.
		want = minLeftPane
	}
	l.left = want

	// The largest thumbnail that still leaves room for a sensible grid.
	avail := w - l.left - 3
	rows := l.gridHeight()
	// The largest thumbnail that still fills the pane. Four columns is the
	// floor — the concept shows five, and a grid narrower than that stops
	// reading as a volume and starts reading as a list — and two rows are
	// preferred over one, because a single row leaves the pane half empty
	// while showing fewer pages.
	l.thumbW, l.thumbH = thumbLadder[0][0], thumbLadder[0][1]
	for _, want := range []int{2, 1} {
		found := false
		for _, t := range thumbLadder {
			if avail/(t[0]+2) >= minGridCols && rows/(t[1]+1) >= want {
				l.thumbW, l.thumbH = t[0], t[1]
				found = true
			}
		}
		if found {
			break
		}
	}
	return l
}

// gridCols and gridRows are how many thumbnails fit at this size.
func (l layout) gridCols() int {
	n := (l.w - l.left - 3) / (l.thumbW + 2)
	if n < 1 {
		return 1
	}
	return n
}

func (l layout) gridRows() int {
	n := l.gridHeight() / (l.thumbH + 1)
	if n < 1 {
		return 1
	}
	return n
}

// gridHeight is the rows the thumbnails may occupy: the pane, less its
// heading, less the line that says how many pages did not fit. That line is
// reserved whether or not it is needed, so the grid does not change size
// depending on how many pages a volume happens to have.
func (l layout) gridHeight() int { return l.bottom - l.top - 3 }

// ── the source browser ───────────────────────────────────────────────────────

// Browser proportions. The listing is narrower than the plan's volume pane:
// what is on the right — the structure found inside the row under the cursor —
// is the reason the screen exists, and spelling out a volume name and a page
// count takes room.
const (
	minBrowsePane    = 18
	maxBrowsePanePct = 45
	// structureFloor is what the right pane needs before the listing may take
	// any more: a tree stem, a name worth reading, and a page count.
	structureFloor = 28
)

// browseLayout works out the frame for the source browser. metaW is the width
// of the metadata column in the listing — how big an archive is, how many
// pages or folders are inside — which the caller measures from what it is
// actually about to draw.
func browseLayout(w, h int, names []string, metaW int) layout {
	// The panes run from under the path row to the rule above the key bar.
	l := layout{w: w, h: h, top: 6, bottom: h - 2}

	// The glyph, a gap, the longest name, a gap, the metadata, a margin.
	want := 2 + 2 + longestOf(names) + 2 + metaW + 1
	if want < minBrowsePane {
		want = minBrowsePane
	}
	max := w * maxBrowsePanePct / 100
	if m := w - structureFloor - 3; m < max {
		max = m
	}
	if want > max {
		want = max
	}
	if want < minBrowsePane {
		// A window too narrow for both gives the listing its floor and lets
		// the structure pane take what is left.
		want = minBrowsePane
	}
	l.left = want
	return l
}

// shareRows divides the rows of the structure pane between the two trees —
// what was detected, and what it would produce. Neither may disappear while
// there is room for both: a heading over nothing says less than nothing.
// Together they never ask for more rows than exist, because drawing past the
// bottom of the pane writes over the key bar.
func shareRows(rows, want1, want2 int) (int, int) {
	if rows <= 0 {
		return 0, 0
	}
	if want1 < 0 {
		want1 = 0
	}
	if want2 < 0 {
		want2 = 0
	}
	if want1+want2 <= rows {
		return want1, want2
	}
	if want1 == 0 || want2 == 0 {
		// Only one tree has anything to say; it gets the pane.
		if want1 > rows {
			want1 = rows
		}
		if want2 > rows {
			want2 = rows
		}
		return want1, want2
	}

	n1 := rows / 2
	if n1 < 1 {
		n1 = 1
	}
	if n1 > want1 {
		n1 = want1
	}
	n2 := rows - n1
	if n2 > want2 {
		n2 = want2
		if n1 = rows - n2; n1 > want1 {
			n1 = want1
		}
	}
	if n2 < 1 && rows >= 2 {
		n2 = 1
		if n1 = rows - 1; n1 > want1 {
			n1 = want1
		}
	}
	if n1 < 0 {
		n1 = 0
	}
	if n2 < 0 {
		n2 = 0
	}
	return n1, n2
}
