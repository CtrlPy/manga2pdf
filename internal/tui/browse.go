package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/gdamore/tcell/v2"
)

// The source browser is where a conversion starts: a listing on the left, and
// on the right what was actually found inside the row under the cursor — the
// volumes, and the PDFs they would produce. Nothing on this screen waits on
// the disk; see scanner.go for how that is kept true.

type browseEntry struct {
	name  string
	path  string
	isDir bool
	isCBZ bool
}

// visible is the listing after the filter: what the cursor moves through and
// what the counts are about. It is worked out when the listing or the filter
// changes rather than on every repaint, because a repaint happens twelve times
// a second while a folder is being described and a listing can be long.
func (a *App) visible() []browseEntry { return a.shown }

func (a *App) refilter() {
	if a.filter == "" {
		a.shown = a.entries
		return
	}
	needle := strings.ToLower(a.filter)
	out := make([]browseEntry, 0, len(a.entries))
	for _, e := range a.entries {
		if strings.Contains(strings.ToLower(e.name), needle) {
			out = append(out, e)
		}
	}
	a.shown = out
}

// highlighted is the entry the cursor is on, if any.
func (a *App) highlighted() (browseEntry, bool) {
	entries := a.visible()
	if a.browseI < 0 || a.browseI >= len(entries) {
		return browseEntry{}, false
	}
	return entries[a.browseI], true
}

func (a *App) openDir(dir string) {
	if dir == "" {
		dir = "."
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		a.err = err.Error()
		return
	}
	a.cwd, a.err, a.browseI = dir, "", 0
	a.filter, a.filtering, a.opening = "", false, ""
	a.entries = a.entries[:0]
	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".") {
			continue
		}
		isCBZ := core.IsArchive(it.Name())
		if !it.IsDir() && !isCBZ {
			continue
		}
		a.entries = append(a.entries, browseEntry{
			name: it.Name(), path: filepath.Join(dir, it.Name()),
			isDir: it.IsDir(), isCBZ: isCBZ,
		})
	}
	sort.Slice(a.entries, func(i, j int) bool {
		if a.entries[i].isDir != a.entries[j].isDir {
			return a.entries[i].isDir
		}
		return core.NaturalLess(a.entries[i].name, a.entries[j].name)
	})
	a.refilter()
	a.state = stateBrowse
}

func (a *App) keyBrowse(ev *tcell.EventKey) bool {
	if a.filtering {
		return a.keyFilter(ev)
	}
	entries := a.visible()
	switch ev.Key() {
	case tcell.KeyUp:
		a.browseI = clamp(a.browseI-1, 0, len(entries)-1)
	case tcell.KeyDown:
		a.browseI = clamp(a.browseI+1, 0, len(entries)-1)
	case tcell.KeyLeft:
		a.openDir(filepath.Dir(a.cwd))
	case tcell.KeyRight, tcell.KeyEnter:
		if e, ok := a.highlighted(); ok {
			if e.isDir && ev.Key() == tcell.KeyRight {
				a.openDir(e.path)
			} else {
				a.openSource(e.path)
			}
		}
	case tcell.KeyEscape:
		// Leaving the filter comes before leaving the browser: a listing that
		// is hiding things is the reason a reader presses escape.
		if a.filter != "" {
			a.setFilter("")
			return false
		}
		return true
	}
	switch ev.Rune() {
	case 'q':
		return true
	case '/':
		a.filtering = true
	case '?':
		a.openDiagnostics()
	case '~':
		home, _ := os.UserHomeDir()
		a.openDir(home)
	}
	return false
}

// keyFilter narrows the listing as it is typed. The cursor keeps moving while
// it does, so a filter can be refined and a row picked without leaving.
func (a *App) keyFilter(ev *tcell.EventKey) bool {
	switch ev.Key() {
	case tcell.KeyEnter:
		a.filtering = false // the filter stays; the keys go back to the listing
	case tcell.KeyEscape:
		a.filtering = false
		a.setFilter("")
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if r := []rune(a.filter); len(r) > 0 {
			a.setFilter(string(r[:len(r)-1]))
		}
	case tcell.KeyCtrlU:
		a.setFilter("")
	case tcell.KeyUp:
		a.browseI = clamp(a.browseI-1, 0, len(a.visible())-1)
	case tcell.KeyDown:
		a.browseI = clamp(a.browseI+1, 0, len(a.visible())-1)
	case tcell.KeyRune:
		a.setFilter(a.filter + string(ev.Rune()))
	}
	return false
}

// setFilter changes what the listing shows and keeps the cursor inside it.
func (a *App) setFilter(f string) {
	a.filter = f
	a.refilter()
	a.browseI = clamp(a.browseI, 0, len(a.visible())-1)
}

// openSource moves to the plan for a source. The browser has usually already
// described it, and that description is taken over rather than rebuilt: the
// walk has been done, and doing it again is a pause on a keystroke that should
// feel immediate.
//
// When it has not been described yet, the open is remembered and the browser
// stays put. Scanning here on the event loop would freeze the interface for as
// long as the folder takes, with nothing on screen to say why; waiting in the
// browser shows the same spinner the pane was already showing.
func (a *App) openSource(path string) {
	plan := a.scans.adopt(path)
	if plan == nil {
		a.opening, a.err = path, ""
		return
	}
	a.plan, a.source, a.err = plan, path, ""
	a.volI, a.pageI, a.focus = 0, 0, 0
	a.editing, a.conflicts = false, nil
	a.opening, a.state = "", statePlan
}

// settle finishes an open that was waiting on the folder being described. It
// runs between events, so the transition happens as soon as the answer lands
// rather than on the next keystroke.
func (a *App) settle() {
	if a.state != stateBrowse || a.opening == "" {
		return
	}
	cur, ok := a.highlighted()
	if !ok || cur.path != a.opening {
		a.opening = "" // the cursor moved on; the open went with it
		return
	}
	switch got := a.scans.look(a.opening); got.state {
	case scanReady:
		a.openSource(a.opening)
	case scanFailed:
		a.err, a.opening = errText(got.err), ""
	}
}

// shortHome writes a path the way a terminal does, so the part that matters
// is not pushed off the row by the home directory.
func shortHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~" + path[len(home):]
	}
	return path
}

// ── drawing ──────────────────────────────────────────────────────────────────

func (a *App) drawBrowse(w, h int) {
	entries := a.visible()
	a.browseI = clamp(a.browseI, 0, len(entries)-1)

	// The listing's rows depend only on the height, so the window can be
	// worked out before the panes are sized — and the panes are sized from
	// what is in that window.
	rows := browseLayout(w, h, nil, 0)
	visible := rows.bottom - rows.top - 3 // heading, the blank under it, the count
	start := 0
	if visible > 0 && a.browseI >= visible {
		start = a.browseI - visible + 1
	}
	end := start + visible
	if end > len(entries) {
		end = len(entries)
	}
	if start > end {
		start = end
	}
	window := entries[start:end]

	// Only the rows about to be drawn are described. A folder of a thousand
	// entries then costs what the few dozen on screen cost.
	names := make([]string, len(window))
	metas := make([]string, len(window))
	metaW := 0
	for i, e := range window {
		names[i] = e.name
		if s, ok := a.shapes.get(e.path); ok {
			metas[i] = s.describe(e.isCBZ)
			if c := cols(metas[i]); c > metaW {
				metaW = c
			}
		}
	}

	l := browseLayout(w, h, names, metaW)
	a.drawBrowsePath(w, l)
	a.vline(l.left, l.top, l.bottom)
	a.drawListing(l, window, names, metas, start, len(a.entries), metaW)

	// Describing the row under the cursor is background work; this only asks
	// what is known so far.
	got := scanned{}
	if cur, ok := a.highlighted(); ok {
		got = a.scans.look(cur.path)
	} else {
		a.scans.look("")
	}
	a.animating = got.state == scanWaiting || got.state == scanRunning
	a.drawStructure(l, got)

	switch {
	case a.err != "":
		a.hline(h-2, w)
		a.text(2, h-1, w, stAccent, fitRight("⚠ "+a.err, w-4))
	case a.filtering:
		a.keybar(h-1, w, []string{"⏎ keep", "^u clear", "esc leave the filter"})
	default:
		// In order of what a reader reaches for: the bar drops from the end
		// when the window is narrow, and opening a source is the whole point
		// of the screen.
		a.keybar(h-1, w, []string{
			"↑↓ move", "⏎ open", "→ enter dir", "← up", "/ filter",
			"~ home", "? terminal", "q quit",
		})
	}
}

// drawBrowsePath is the row above the panes: where we are, and the filter.
// The filter sits at a fixed column rather than after the path, so that it
// does not move about as the path changes under it.
func (a *App) drawBrowsePath(w int, l layout) {
	x := a.tag(1, 4, w, colVermilion, "OPEN")

	fw := 18
	if fw > w/4 {
		fw = w / 4
	}
	fx := w - fw - 4
	if fx < x+8 {
		fx, fw = x+8, w-x-12
	}
	a.text(x, 4, fx-1, stBase, fitLeft(shortHome(a.cwd), fx-1-x))

	if fw < 4 {
		a.hline(5, w)
		return
	}
	a.text(fx, 4, w, stFaint, "/")
	switch {
	case a.filtering:
		fx = a.text(fx+2, 4, w, stBase.Underline(true), fitLeft(a.filter, fw-1))
		a.screen.SetContent(fx, 4, '▏', nil, stAccent)
		a.screen.ShowCursor(fx, 4)
	case a.filter != "":
		a.screen.HideCursor()
		a.text(fx+2, 4, w, stAccent, fitLeft(a.filter, fw))
	default:
		a.screen.HideCursor()
		a.text(fx+2, 4, w, stDim, fitRight("type to filter", fw))
	}
	a.hline(5, w)
}

func (a *App) drawListing(l layout, window []browseEntry, names, metas []string, start, total, metaW int) {
	a.text(2, l.top, l.left, stHeading, "BROWSE")

	// The names come first: a metadata column that leaves a name unreadable
	// has cost more than it is worth, and it can wait for a wider window. What
	// counts as readable is measured against the names actually in the
	// listing — a column of short names needs no eight.
	nameRoom := l.left - 5
	if metaW > 0 {
		need := longestOf(names)
		if need > 8 {
			need = 8
		}
		if r := l.left - 6 - metaW; r >= need {
			nameRoom = r
		} else {
			metaW = 0
		}
	}
	fit := nameFitter(names)

	y := l.top + 2
	for i, e := range window {
		st, gst := stBase, stDim
		if e.isCBZ {
			gst = stBase.Foreground(colViolet)
		}
		if start+i == a.browseI {
			st, gst = stSelected, stSelected
			for x := 0; x < l.left; x++ {
				a.screen.SetContent(x, y, ' ', nil, st)
			}
		}
		glyph := "▸"
		if e.isCBZ {
			glyph = "▪"
		}
		a.text(2, y, l.left, gst, glyph)
		a.text(4, y, l.left, st, fit(e.name, nameRoom))
		if metaW > 0 && metas[i] != "" {
			mst := stDim
			if start+i == a.browseI {
				mst = stSelected
			}
			a.text(l.left-1-cols(metas[i]), y, l.left, mst, metas[i])
		}
		y++
	}

	count := fmt.Sprintf("%d items", total)
	if a.filter != "" {
		count = fmt.Sprintf("%d of %d shown", len(a.visible()), total)
	}
	a.text(2, l.bottom-1, l.left, stDim, fitRight(count, l.left-3))
}

// drawStructure is the right-hand pane: what was found inside the row under
// the cursor, and what it would produce. It draws from the state of the scan
// rather than from the plan, because "not yet known" is a thing the pane has
// to be able to say.
func (a *App) drawStructure(l layout, got scanned) {
	x0, w := l.left+2, l.w
	pw := w - x0 - 1
	a.text(x0, l.top, w, stHeading, "DETECTED STRUCTURE")
	y := l.top + 2

	switch got.state {
	case scanNone:
		a.text(x0, y, w, stDim, fitRight("nothing here to look inside", pw))
		return
	case scanWaiting, scanRunning:
		msg := spinnerAt(a.frame) + " looking inside"
		if a.opening != "" {
			msg = spinnerAt(a.frame) + " opening — looking inside"
		}
		// A folder that is taking a while says so, rather than looking stuck.
		if d := time.Since(got.since); d > time.Second {
			msg += fmt.Sprintf(" — %.0fs", d.Seconds())
		}
		a.text(x0, y, w, stDim, fitRight(msg, pw))
		return
	case scanFailed:
		a.text(x0, y, w, stWarn, fitRight("⚠ "+errText(got.err), pw))
		return
	}
	plan := got.plan
	if plan == nil {
		return
	}

	sel := plan.Selected()
	rows := l.bottom - y
	note := "◉ structure detected automatically — no flags needed"
	showNote := rows >= 7 && cols(note)+1 <= pw
	if showNote {
		rows -= 2
	}
	// A root line for each tree, and a heading for the second. A blank row
	// between them is the first thing given up when the pane is short: the
	// concept reads as two blocks, but one block is better than neither.
	gap := 0
	if rows-4 >= len(plan.Volumes)+len(sel) {
		gap = 1
	}
	n1, n2 := shareRows(rows-3-gap, len(plan.Volumes), len(sel))
	if n1 <= 0 {
		return
	}

	names := make([]string, len(plan.Volumes))
	for i, v := range plan.Volumes {
		names[i] = v.Name
	}
	y = a.drawDetected(x0, y, pw, plan, nameFitter(names), n1)
	y = a.drawProduced(x0, y+gap, pw, plan, sel, n2)

	if showNote {
		a.text(x0, l.bottom-1, w, stOK, "◉")
		a.text(x0+2, l.bottom-1, w, stDim, note[4:])
	}
}

// drawDetected lists the volumes found, with the chapters they are made of and
// how many pages each has. It returns the row after the tree.
func (a *App) drawDetected(x0, y, pw int, plan *core.Plan, fit func(string, int) string, n int) int {
	w := x0 + pw + 1
	vols := plan.Volumes

	// An archive is not a folder, and writing it with a trailing slash would
	// say it is.
	root := filepath.Base(plan.Source)
	if !core.IsArchive(root) {
		root += "/"
	}
	total := plural(len(vols), "volume")
	a.text(x0, y, x0+pw-cols(total)-1, stBase, fitLeft(root, pw-cols(total)-2))
	a.text(x0+pw-cols(total), y, w, stDim, total)
	y++

	maxPages, warnW := 0, 0
	for _, v := range vols {
		if len(v.Pages) > maxPages {
			maxPages = len(v.Pages)
		}
		if len(v.Unreadable()) > 0 {
			warnW = 2
		}
	}
	pagesW := len(strconv.Itoa(maxPages)) + 6 // " pages"
	// The gap before the count: a name that runs straight into a number reads
	// as one word.
	avail := pw - 3 - pagesW - warnW - 2

	// The name column is as wide as the names, not as wide as the pane: a
	// column stretched across a large terminal pushes what follows it to the
	// far side of the screen, where it stops reading as part of the same line.
	nameMax := 0
	chapMax := 0
	notes := make([]string, len(vols))
	for i, v := range vols {
		if c := cols(v.Name); c > nameMax {
			nameMax = c
		}
		notes[i] = chapterNote(v)
		if c := cols(notes[i]); c > chapMax {
			chapMax = c
		}
	}
	if chapMax > 20 {
		chapMax = 20
	}
	// What a name needs before the chapters are worth their columns.
	need := nameMax
	if need > 20 {
		need = 20
	}
	nameW, chapW := avail, 0
	if avail-chapMax-4 >= need {
		chapW, nameW = chapMax, avail-chapMax-4
	}
	if nameW > nameMax {
		nameW = nameMax
	}
	if nameW < 1 {
		return y
	}

	// The "and N more" line is one of the rows this tree was given, not an
	// extra one: an extra one is drawn below the pane, over the key bar.
	show, more := n, false
	if len(vols) > n {
		show, more = n-1, true
	}
	for i := 0; i < show; i++ {
		v := vols[i]
		stem := "├─ "
		if i == len(vols)-1 {
			stem = "└─ "
		}
		nst, pst := stBase, stOK
		if v.Shallow {
			// Loose files alongside the volume folders: offered, not assumed,
			// and left out of what would be produced.
			nst, pst = stDim, stDim
		}
		broken := len(v.Unreadable())
		if broken > 0 {
			pst = stWarn
		}
		a.text(x0, y, w, stFaint, stem)
		a.text(x0+3, y, w, nst, fit(v.Name, nameW))
		if chapW > 0 {
			a.text(x0+3+nameW+2, y, w, stDim, fitRight(notes[i], chapW))
		}
		pages := fmt.Sprintf("%d pages", len(v.Pages))
		a.text(x0+pw-warnW-cols(pages), y, w, pst, pages)
		if broken > 0 {
			a.text(x0+pw-1, y, w, stWarn, "⚠")
		}
		y++
	}
	if more {
		a.text(x0+3, y, w, stFaint, fitRight(fmt.Sprintf("… and %d more", len(vols)-show), pw-3))
		y++
	}
	return y
}

// drawProduced lists the files the conversion would write. It is the answer to
// the question the screen exists for, so it names them in full wherever the
// width allows.
func (a *App) drawProduced(x0, y, pw int, plan *core.Plan, sel []core.Volume, n int) int {
	w := x0 + pw + 1
	x := a.text(x0, y, w, stHeading, "WILL PRODUCE")
	legend := "pages · source"
	if x+2+cols(legend) <= x0+pw {
		a.text(x0+pw-cols(legend), y, w, stDim, legend)
	}
	y++

	if len(sel) == 0 {
		a.text(x0, y, w, stWarn,
			fitRight("nothing — these are loose files, tick them on the next screen", pw))
		return y + 1
	}

	root := filepath.Base(plan.Output) + "/"
	a.text(x0, y, w, stDim, fitLeft(root, pw))
	y++
	if n <= 0 {
		return y
	}

	names := make([]string, len(sel))
	stats := make([]string, len(sel))
	// What will be left out of a file is the one thing here worth more than
	// the file's name, so it takes its columns first.
	notes := make([]string, len(sel))
	statW, noteW := 0, 0
	for i, v := range sel {
		names[i] = core.OutputName(v.Name, a.profile, plan.Names)
		broken := len(v.Unreadable())
		// The count is what the file will hold, not what the folder holds:
		// this column is a promise about the PDF.
		stats[i] = fmt.Sprintf("%d · %s", len(v.Pages)-broken, humanBytes(v.Bytes()))
		if c := cols(stats[i]); c > statW {
			statW = c
		}
		if broken > 0 {
			notes[i] = plural(broken, "page") + " skipped"
			if c := cols(notes[i]) + 2; c > noteW {
				noteW = c
			}
		}
	}
	fit := nameFitter(names)
	nameW := pw - 3 - statW - 2 - noteW
	if nameW < 16 && noteW > 0 {
		// Not enough room for both, and a file name cut to nothing identifies
		// nothing. The ⚠ above still flags the volume, and the page count here
		// is already lower than the one found — the note only saves arithmetic.
		nameW, noteW = nameW+noteW, 0
	}
	if nameW < 1 {
		return y
	}

	show, more := n, false
	if len(sel) > n {
		show, more = n-1, true
	}
	for i := 0; i < show; i++ {
		stem := "├─ "
		if i == len(sel)-1 {
			stem = "└─ "
		}
		a.text(x0, y, w, stFaint, stem)
		a.text(x0+3, y, w, stBase, fit(names[i], nameW))
		if noteW > 0 && notes[i] != "" {
			a.text(x0+pw-statW-2-cols(notes[i]), y, w, stWarn, notes[i])
		}
		a.text(x0+pw-cols(stats[i]), y, w, stDim, stats[i])
		y++
	}
	if more {
		a.text(x0+3, y, w, stFaint, fitRight(fmt.Sprintf("… and %d more", len(sel)-show), pw-3))
		y++
	}
	return y
}

// chapterNote says what a volume is made of, in the width of a column.
func chapterNote(v core.Volume) string {
	ch := v.Chapters()
	switch len(ch) {
	case 0:
		if v.Shallow {
			return "loose files"
		}
		return "loose images"
	case 1:
		return ch[0]
	}
	return ch[0] + " … " + ch[len(ch)-1]
}

// spinnerAt is the "working on it" mark. Braille is one column wide in every
// terminal that has it, which the quadrant and circle glyphs are not.
var spinnerFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

func spinnerAt(frame int) string {
	return string(spinnerFrames[(frame/2)%len(spinnerFrames)])
}

// errText trims the noise off a scan failure, which is read in a pane two
// columns wide rather than in a log.
func errText(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if errors.Is(err, core.ErrNoImages) {
		return "no images here"
	}
	return msg
}
