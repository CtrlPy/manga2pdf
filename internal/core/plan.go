// Package core holds manga2pdf's conversion logic: turning a folder or archive
// of manga images into one PDF per volume.
//
// It deliberately depends on nothing from the CLI or the TUI, so both can drive
// it and a third front end could later be added without touching this package.
package core

import (
	"path/filepath"
	"strings"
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

// OutputName is the volume's PDF file name.
func (v Volume) OutputName() string { return v.Name + ".pdf" }

// Plan is the result of scanning a source: what was found and what would be
// written. It is shown to the user before anything is converted, so problems
// surface before work starts rather than after.
type Plan struct {
	// Source is the folder or archive that was scanned.
	Source string
	// Output is the directory the PDFs will be written to.
	Output string
	// Volumes are in reading order.
	Volumes []Volume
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
