// Package core holds manga2pdf's conversion logic: turning a folder or archive
// of manga images into one PDF per volume.
//
// It deliberately depends on nothing from the CLI or the TUI, so both can drive
// it and a third front end could later be added without touching this package.
package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Page is a single image destined to become one PDF page.
type Page struct {
	// Path is the file on disk. For a page inside an archive it is the
	// archive's path; read it through the archive, not directly.
	Path string
	// Rel is the page's name relative to its volume root. It is what page
	// order is computed from, and what the user is shown when a page fails.
	Rel string
	// Size is the stored size in bytes.
	Size int64
	// Mod is when the file was last written. With Size it is what tells a
	// page rewritten in place from the page that was scanned — see
	// Plan.Stale.
	Mod time.Time
	// Archive is the containing .cbz, or empty for a loose file.
	Archive string
}

// InArchive reports whether the page must be read out of an archive.
func (p Page) InArchive() bool { return p.Archive != "" }

// Volume is one output PDF.
type Volume struct {
	// Name is the output base name, already made unique within the plan, so
	// two volumes can never write to the same file.
	Name string
	// Root is the directory (or archive) the pages came from.
	Root string
	// Pages are in reading order.
	Pages []Page
	// Shallow marks the volume built from images lying directly in the
	// source root alongside other volume folders.
	Shallow bool
	// Selected drives whether this volume is converted. Scan selects
	// everything; the TUI lets the user narrow it.
	Selected bool
}

// Bytes is the total stored size of the volume's pages.
func (v Volume) Bytes() int64 {
	var n int64
	for _, p := range v.Pages {
		n += p.Size
	}
	return n
}

// Chapters are the sub-folders the volume's pages came from, in reading order
// and without repeats. They are what tells a complete book from a folder that
// is missing half of it, which is the question a reader has before converting
// rather than after.
//
// A volume whose pages lie directly in its folder has no chapters: reporting
// one named "." would be an invention rather than a description.
func (v Volume) Chapters() []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range v.Pages {
		// Pages from disk are separated by the platform's separator and pages
		// from an archive by a slash; both describe the same nesting.
		rel := strings.ReplaceAll(p.Rel, `\`, "/")
		rel = strings.ReplaceAll(rel, string(filepath.Separator), "/")
		i := strings.IndexByte(rel, '/')
		if i <= 0 {
			continue
		}
		if name := rel[:i]; !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// Unreadable lists the pages that cannot become a PDF page. A zero-byte file
// is the case that actually happens — a download that stopped, or a sync that
// created the name before the content — and the converter skips it. Reporting
// it from the plan turns a surprise at the end into a warning at the start.
//
// It is deliberately a cheap, structural test: scanning reads directory
// metadata only, and opening every page to find out whether it decodes would
// cost as much as converting.
func (v Volume) Unreadable() []Page {
	var out []Page
	for _, p := range v.Pages {
		if p.Size == 0 {
			out = append(out, p)
		}
	}
	return out
}

// NameStyle selects how an output file is named.
type NameStyle int

const (
	// NameWithProfile appends the quality it was converted at — Vol01_compact.pdf.
	// The same volume can then be converted twice and kept side by side, which
	// is the only way to compare two qualities without juggling folders.
	NameWithProfile NameStyle = iota
	// NamePlain is the original tool's naming — Vol01.pdf. The compatibility
	// wrapper uses it so existing scripts keep finding their files.
	NamePlain
)

// OutputName builds a volume's PDF file name.
func OutputName(volume string, p Profile, style NameStyle) string {
	if style == NamePlain {
		return volume + ".pdf"
	}
	return volume + "_" + p.String() + ".pdf"
}

// Plan is the result of scanning a source: what was found and what would be
// written. It is shown to the user before anything is converted, so problems
// surface before work starts rather than after.
type Plan struct {
	// Source is the folder or archive that was scanned.
	Source string
	// Output is the directory the PDFs will be written to.
	Output string
	// Names selects how output files are named. The zero value carries the
	// quality profile in the name.
	Names NameStyle
	// Volumes are in reading order.
	Volumes []Volume
	// watched is what the scan read, so the plan can tell whether the source
	// has changed under it since. See Stale.
	watched []watch
}

// watch is one thing the scan looked at and the state it was in.
type watch struct {
	path string
	mod  time.Time
	// size is only meaningful for a file; a directory's size says nothing.
	size int64
	dir  bool
	// count is how many entries a directory held. It is what actually catches
	// a page appearing or disappearing: a directory's time stamp is written
	// from a coarse clock, and measured on this machine two hundred out of
	// two hundred create-and-remove pairs left it unmoved. Counting is one
	// directory read, and it cannot miss.
	count int
}

// Stale reports whether the source has changed since the plan was made.
//
// A plan is shown before it is converted, and a front end may hold one while
// the reader reads it. A download finishing in between is the ordinary case,
// and converting the volume as it was would leave the new pages out silently —
// the one failure a reader cannot work around.
//
// Two things are checked, because two different things can change:
//
//   - **which pages there are.** Every directory the scan read is counted
//     again. Counting rather than comparing time stamps is deliberate: an
//     inode's time comes from a coarse clock, and a page appearing within the
//     same tick as the scan leaves the directory's time untouched. Measured
//     here, that is not a rare case but the usual one.
//   - **what each page is.** Every page's size and time stamp are compared
//     with what was scanned. Without this a page rewritten in place is
//     invisible, and the plan goes on promising a page count and a set of
//     warnings that were true of a file that is no longer there — including
//     promising a page the conversion is about to skip.
//
// What is deliberately not checked is whether a page's *content* changed while
// its size and time stamp did not. Telling that apart means reading every page
// to hash it, which costs about what converting costs, and nothing that
// happens on a disk by itself preserves both.
//
// This is exactly as strong as scanning the source again, because a scan reads
// nothing about a page that is not compared here: a path, a size and a time
// stamp. Measured on a real volume of seventy-seven pages it costs 110 µs
// against 269 µs to rescan — the same answer for 40% of the work, paid once,
// when a front end asks.
func (p *Plan) Stale() bool {
	for _, w := range p.watched {
		if w.dir {
			entries, err := os.ReadDir(w.path)
			if err != nil || len(entries) != w.count {
				return true
			}
			continue
		}
		info, err := os.Stat(w.path)
		if err != nil || info.IsDir() {
			return true
		}
		if info.Size() != w.size || !info.ModTime().Equal(w.mod) {
			return true
		}
	}
	for _, v := range p.Volumes {
		for _, pg := range v.Pages {
			if pg.InArchive() {
				// Nothing on disk to look at: an entry cannot change without
				// the archive changing, and the archive is watched.
				continue
			}
			info, err := os.Stat(pg.Path)
			if err != nil || info.Size() != pg.Size || !info.ModTime().Equal(pg.Mod) {
				return true
			}
		}
	}
	return false
}

// watchOf describes something the scan read.
func watchOf(path string, info os.FileInfo) watch {
	return watch{path: path, mod: info.ModTime(), size: info.Size(), dir: info.IsDir()}
}

// OutputPath is the file a volume would be written to at the given quality.
// Front ends show it before converting and the converter writes it, so what
// the user is promised and what lands on disk cannot drift apart.
func (p *Plan) OutputPath(v Volume, prof Profile) string {
	return filepath.Join(p.Output, OutputName(v.Name, prof, p.Names))
}

// Conflicts lists the output files that already exist for the selected
// volumes, so a front end can ask once, up front, instead of discovering them
// one at a time half way through.
func (p *Plan) Conflicts(prof Profile) []string {
	var out []string
	for _, v := range p.Selected() {
		path := p.OutputPath(v, prof)
		if _, err := os.Stat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

// SelectAll marks every volume for conversion. The command line uses it: the
// original tool converted everything under the folder it was given, including
// images lying loose in the root, and that is still its contract.
func (p *Plan) SelectAll() {
	for i := range p.Volumes {
		p.Volumes[i].Selected = true
	}
}

// Selected returns the volumes marked for conversion.
func (p *Plan) Selected() []Volume {
	out := make([]Volume, 0, len(p.Volumes))
	for _, v := range p.Volumes {
		if v.Selected {
			out = append(out, v)
		}
	}
	return out
}

// Pages is the total number of pages across selected volumes.
func (p *Plan) Pages() int {
	n := 0
	for _, v := range p.Selected() {
		n += len(v.Pages)
	}
	return n
}

// Bytes is the total source size across selected volumes.
func (p *Plan) Bytes() int64 {
	var n int64
	for _, v := range p.Selected() {
		n += v.Bytes()
	}
	return n
}

// uniqueName returns name, or name with a counter appended, so that no two
// volumes in a plan ever resolve to the same output file. The original tool
// silently overwrote in this case.
func uniqueName(taken map[string]bool, name string) string {
	if name == "" {
		name = "volume"
	}
	if !taken[strings.ToLower(name)] {
		taken[strings.ToLower(name)] = true
		return name
	}
	for i := 2; ; i++ {
		candidate := name + " (" + itoa(i) + ")"
		if !taken[strings.ToLower(candidate)] {
			taken[strings.ToLower(candidate)] = true
			return candidate
		}
	}
}

// uniqueFile returns path, or path with a counter before the extension, so
// writing never destroys a file that is already there.
func uniqueFile(path string) string {
	if _, err := os.Stat(path); err != nil {
		return path
	}
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for i := 2; ; i++ {
		candidate := stem + " (" + itoa(i) + ")" + ext
		if _, err := os.Stat(candidate); err != nil {
			return candidate
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

// outputDirFor returns the conventional output directory for a source, keeping
// the original tool's behaviour: a sibling folder with a -PDF suffix.
func outputDirFor(src string) string {
	src = strings.TrimRight(src, string(filepath.Separator))
	if ext := filepath.Ext(src); isArchiveExt(ext) {
		src = strings.TrimSuffix(src, ext)
	}
	return src + "-PDF"
}

// OutputState describes whether a chosen output directory can actually be
// used. A front end asks before converting so a bad path is a sentence on
// screen rather than a failure half way through a long run.
type OutputState struct {
	// Exists is true when the directory is already there.
	Exists bool
	// WillCreate is true when it is missing but can be created.
	WillCreate bool
	// Err explains why the path cannot be used, and is nil when it can.
	Err error
}

// OK reports whether converting into this path can go ahead.
func (s OutputState) OK() bool { return s.Err == nil }

// CheckOutput inspects a candidate output directory without creating anything.
func CheckOutput(dir string) OutputState {
	if strings.TrimSpace(dir) == "" {
		return OutputState{Err: errors.New("no output folder given")}
	}
	info, err := os.Stat(dir)
	switch {
	case err == nil && !info.IsDir():
		return OutputState{Exists: true, Err: errors.New("that path is a file, not a folder")}
	case err == nil:
		if err := probeWritable(dir); err != nil {
			return OutputState{Exists: true, Err: errors.New("the folder is not writable")}
		}
		return OutputState{Exists: true}
	case !os.IsNotExist(err):
		return OutputState{Err: err}
	}

	// Missing: it can be created if some existing ancestor allows it.
	parent := dir
	for {
		next := filepath.Dir(parent)
		if next == parent {
			return OutputState{Err: errors.New("the folder cannot be created there")}
		}
		parent = next
		info, err := os.Stat(parent)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return OutputState{Err: err}
		}
		if !info.IsDir() {
			return OutputState{Err: errors.New("the path runs through a file")}
		}
		if err := probeWritable(parent); err != nil {
			return OutputState{Err: errors.New("no permission to create it there")}
		}
		return OutputState{WillCreate: true}
	}
}

// probeWritable settles the question by trying, rather than reading mode bits:
// permission on Linux is more than the mode, and the only honest test is a
// write.
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".manga2pdf-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}
