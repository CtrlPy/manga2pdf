package core

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ErrNoImages means the source exists but holds nothing convertible. It is a
// distinct error because the original tool treated this as "nothing to do" and
// exited successfully, and that behaviour is part of the CLI contract.
var ErrNoImages = errors.New("no images found")

// imageExts are the page formats we can embed. Decoding is handled by the
// standard library plus golang.org/x/image; anything outside this set is
// treated as a non-page file and ignored.
var imageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".webp": true,
	".gif": true, ".bmp": true, ".tif": true, ".tiff": true,
}

var archiveExts = map[string]bool{".cbz": true, ".zip": true}

func isImageExt(ext string) bool   { return imageExts[strings.ToLower(ext)] }
func isArchiveExt(ext string) bool { return archiveExts[strings.ToLower(ext)] }

// IsPage reports whether a file name is one of the image formats that can
// become a PDF page. A front end describing a folder before it is scanned asks
// this rather than carrying its own list, so there is one answer to what
// counts as a page.
func IsPage(name string) bool { return isImageExt(filepath.Ext(name)) }

// IsArchive reports whether a file name is an archive of pages.
func IsArchive(name string) bool { return isArchiveExt(filepath.Ext(name)) }

// isHidden reports whether a directory entry should be skipped as metadata
// rather than content — dotfiles, and macOS resource-fork companions.
func isHidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "__MACOSX")
}

// Scan inspects a folder or .cbz archive and works out what would be converted.
// Nothing is read beyond directory metadata and archive indexes, so it stays
// fast on large libraries.
//
// The structure rules match the original tool: subfolders become volumes with
// their nested chapters merged, a folder of loose images becomes a single
// volume, and images lying in the root alongside volume folders become a volume
// of their own rather than being dropped.
func Scan(ctx context.Context, src string) (*Plan, error) {
	src = strings.TrimRight(src, string(filepath.Separator))
	if src == "" {
		return nil, fmt.Errorf("no source given")
	}
	abs, err := filepath.Abs(src)
	if err == nil {
		src = abs
	}

	info, err := os.Stat(src)
	if err != nil {
		return nil, fmt.Errorf("cannot read source: %w", err)
	}

	plan := &Plan{Source: src, Output: outputDirFor(src)}

	if !info.IsDir() {
		if !isArchiveExt(filepath.Ext(src)) {
			return nil, fmt.Errorf("%s is not a folder or a .cbz archive", filepath.Base(src))
		}
		v, err := scanArchive(ctx, src)
		if err != nil {
			return nil, err
		}
		plan.Volumes = []Volume{v}
		plan.watched = append(plan.watched, watchOf(src, info))
		return finish(plan)
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return nil, fmt.Errorf("cannot list %s: %w", filepath.Base(src), err)
	}

	taken := map[string]bool{}

	var subdirs []string
	for _, e := range entries {
		if e.IsDir() && !isHidden(e.Name()) {
			subdirs = append(subdirs, e.Name())
		}
	}
	sort.Slice(subdirs, func(i, j int) bool { return NaturalLess(subdirs[i], subdirs[j]) })

	for _, name := range subdirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root := filepath.Join(src, name)
		pages, seen, err := collectPages(ctx, root, false)
		if err != nil {
			return nil, err
		}
		plan.watched = append(plan.watched, seen...)
		if len(pages) == 0 {
			continue // a folder with no pages would only produce an empty PDF
		}
		plan.Volumes = append(plan.Volumes, Volume{
			Name:     uniqueName(taken, name),
			Root:     root,
			Pages:    pages,
			Selected: true,
		})
	}

	// Images sitting directly in the source root. When there are no subfolders
	// these are the whole manga; when there are, they are an extra volume that
	// the original tool was careful not to lose.
	//
	// That second case is also how a folder picks up images that have nothing
	// to do with the manga — a cover someone dropped there, an icon, anything.
	// They stay in the plan, because a loose page can be the one you want, but
	// they start unselected: a volume made of leftovers is offered, never
	// assumed. The rule is structural rather than a guess at file names, which
	// manga pages are free to share.
	rootPages, seen, err := collectPages(ctx, src, true)
	if err != nil {
		return nil, err
	}
	plan.watched = append(plan.watched, seen...)
	if len(rootPages) > 0 {
		shallow := len(subdirs) > 0
		plan.Volumes = append(plan.Volumes, Volume{
			Name:     uniqueName(taken, filepath.Base(src)),
			Root:     src,
			Pages:    rootPages,
			Shallow:  shallow,
			Selected: !shallow,
		})
	}

	return finish(plan)
}

func finish(plan *Plan) (*Plan, error) {
	if len(plan.Volumes) == 0 {
		return nil, fmt.Errorf("%w in %s", ErrNoImages, filepath.Base(plan.Source))
	}
	return plan, nil
}

// collectPages gathers image files under root in reading order. With shallow
// set, only files directly in root are taken, leaving subfolders to the volumes
// that own them.
//
// It also returns every directory it read. A directory's modification time
// changes whenever a name inside it appears or disappears, so that list is
// what lets the finished plan tell whether the pages it describes are still
// the pages that are there — see Plan.Stale.
func collectPages(ctx context.Context, root string, shallow bool) ([]Page, []watch, error) {
	var pages []Page
	var seen []watch
	// How many entries each directory held, counted as the walk passes them.
	// Every child gets one call, including the ones that are then skipped, so
	// this is the same number a directory read would give afterwards.
	counts := map[string]int{}

	walk := func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p != root {
			counts[filepath.Dir(p)]++
		}
		if d.IsDir() {
			// The root is taken as given — a source the user named explicitly
			// is scanned even if its own name starts with a dot.
			if p != root && (shallow || isHidden(d.Name())) {
				return fs.SkipDir
			}
			if info, statErr := d.Info(); statErr == nil {
				seen = append(seen, watchOf(p, info))
			}
			return nil
		}
		if isHidden(d.Name()) || !isImageExt(filepath.Ext(d.Name())) {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			rel = d.Name()
		}
		page := Page{Path: p, Rel: rel}
		if info, statErr := d.Info(); statErr == nil {
			page.Size, page.Mod = info.Size(), info.ModTime()
		}
		pages = append(pages, page)
		return nil
	}

	if err := filepath.WalkDir(root, walk); err != nil {
		return nil, nil, err
	}
	for i := range seen {
		seen[i].count = counts[seen[i].path]
	}
	sort.Slice(pages, func(i, j int) bool { return NaturalLess(pages[i].Rel, pages[j].Rel) })
	return pages, seen, nil
}

// scanArchive reads a .cbz index. Entry names are normalised and checked so a
// crafted archive cannot describe a path outside the volume.
func scanArchive(ctx context.Context, src string) (Volume, error) {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return Volume{}, fmt.Errorf("cannot open %s: %w", filepath.Base(src), err)
	}
	defer zr.Close()

	var pages []Page
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return Volume{}, err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		name := path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		if name == "." || path.IsAbs(name) || strings.HasPrefix(name, "../") {
			continue // never let an archive entry escape its volume
		}
		if !isImageExt(path.Ext(name)) {
			continue
		}
		skip := false
		for _, seg := range strings.Split(name, "/") {
			if isHidden(seg) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		pages = append(pages, Page{
			Path:    src,
			Rel:     name,
			Size:    int64(f.UncompressedSize64),
			Mod:     f.Modified,
			Archive: src,
		})
	}
	sort.Slice(pages, func(i, j int) bool { return NaturalLess(pages[i].Rel, pages[j].Rel) })

	if len(pages) == 0 {
		return Volume{}, fmt.Errorf("%w in %s", ErrNoImages, filepath.Base(src))
	}
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	return Volume{Name: base, Root: src, Pages: pages, Selected: true}, nil
}
