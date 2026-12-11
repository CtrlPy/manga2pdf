package core

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// writePNG writes a tiny but genuinely valid 1x1 PNG.
func writePNG(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// 1x1 greyscale PNG, hand-assembled so the tests carry no image dependency.
	data := []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0, 0, 0, 0x0d, 'I', 'H', 'D', 'R',
		0, 0, 0, 1, 0, 0, 0, 1, 8, 0, 0, 0, 0, 0x3a, 0x7e, 0x9b, 0x55,
		0, 0, 0, 0x0a, 'I', 'D', 'A', 'T',
		0x78, 0x9c, 0x63, 0x60, 0x00, 0x00, 0x00, 0x02, 0x00, 0x01,
		0xe2, 0x21, 0xbc, 0x33,
		0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82,
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func volumeNames(p *Plan) []string {
	out := make([]string, len(p.Volumes))
	for i, v := range p.Volumes {
		out[i] = v.Name
	}
	return out
}

func mustScan(t *testing.T, dir string) *Plan {
	t.Helper()
	p, err := Scan(context.Background(), dir)
	if err != nil {
		t.Fatalf("Scan(%s): %v", dir, err)
	}
	return p
}

// A folder of loose images is one volume, named after the folder — the shape
// the original script produced, and the one most downloads arrive in.
func TestScan_SingleFolderIsOneVolume(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "MyManga")
	for _, n := range []string{"003.png", "001.png", "002.png"} {
		writePNG(t, filepath.Join(manga, n))
	}

	p := mustScan(t, manga)

	if got := volumeNames(p); len(got) != 1 || got[0] != "MyManga" {
		t.Fatalf("volumes = %v, want [MyManga]", got)
	}
	if n := len(p.Volumes[0].Pages); n != 3 {
		t.Fatalf("pages = %d, want 3", n)
	}
	want := []string{"001.png", "002.png", "003.png"}
	for i, pg := range p.Volumes[0].Pages {
		if filepath.Base(pg.Path) != want[i] {
			t.Errorf("page %d = %s, want %s", i, filepath.Base(pg.Path), want[i])
		}
	}
}

// Each subfolder becomes a volume, and chapters nested inside a volume are
// merged into it in reading order.
func TestScan_SubfoldersBecomeVolumesWithNestedChaptersMerged(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Series")
	writePNG(t, filepath.Join(manga, "Vol01", "Ch002", "001.png"))
	writePNG(t, filepath.Join(manga, "Vol01", "Ch001", "002.png"))
	writePNG(t, filepath.Join(manga, "Vol01", "Ch001", "001.png"))
	writePNG(t, filepath.Join(manga, "Vol02", "001.png"))

	p := mustScan(t, manga)

	if got := volumeNames(p); len(got) != 2 || got[0] != "Vol01" || got[1] != "Vol02" {
		t.Fatalf("volumes = %v, want [Vol01 Vol02]", got)
	}
	wantRel := []string{
		filepath.Join("Ch001", "001.png"),
		filepath.Join("Ch001", "002.png"),
		filepath.Join("Ch002", "001.png"),
	}
	if n := len(p.Volumes[0].Pages); n != 3 {
		t.Fatalf("Vol01 pages = %d, want 3", n)
	}
	for i, pg := range p.Volumes[0].Pages {
		if pg.Rel != wantRel[i] {
			t.Errorf("Vol01 page %d rel = %s, want %s", i, pg.Rel, wantRel[i])
		}
	}
}

// Regression from the original tool: images sitting in the root next to volume
// folders must not be silently dropped.
func TestScan_RootImagesAlongsideFoldersBecomeTheirOwnVolume(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Mixed")
	writePNG(t, filepath.Join(manga, "Vol02", "001.png"))
	writePNG(t, filepath.Join(manga, "001.png"))

	p := mustScan(t, manga)

	names := volumeNames(p)
	if len(names) != 2 {
		t.Fatalf("volumes = %v, want 2 (the folder and the loose root images)", names)
	}
	var rootVol *Volume
	for i := range p.Volumes {
		if p.Volumes[i].Shallow {
			rootVol = &p.Volumes[i]
		}
	}
	if rootVol == nil {
		t.Fatal("no shallow volume for the root images")
	}
	if n := len(rootVol.Pages); n != 1 {
		t.Fatalf("root volume pages = %d, want 1 (must not swallow Vol02's pages)", n)
	}
}

// Two volumes that would write the same filename is the silent data-loss bug
// from the original tool: the second overwrote the first.
func TestScan_CollidingVolumeNamesAreDeduplicated(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Coll")
	writePNG(t, filepath.Join(manga, "Coll", "001.png")) // subfolder named like its parent
	writePNG(t, filepath.Join(manga, "001.png"))         // root images -> also wants "Coll"

	p := mustScan(t, manga)

	seen := map[string]bool{}
	for _, v := range p.Volumes {
		if seen[v.Name] {
			t.Fatalf("duplicate output name %q in %v — one volume would overwrite the other",
				v.Name, volumeNames(p))
		}
		seen[v.Name] = true
	}
	if len(p.Volumes) != 2 {
		t.Fatalf("volumes = %v, want 2", volumeNames(p))
	}
}

// A folder with no images at all should not produce an empty PDF.
func TestScan_FoldersWithoutImagesAreSkipped(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Partly")
	writePNG(t, filepath.Join(manga, "Vol01", "001.png"))
	if err := os.MkdirAll(filepath.Join(manga, "Vol02"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manga, "Vol02", "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := mustScan(t, manga)

	if got := volumeNames(p); len(got) != 1 || got[0] != "Vol01" {
		t.Fatalf("volumes = %v, want [Vol01] — Vol02 has no images", got)
	}
}

func TestScan_RecognisesAllSupportedImageExtensions(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Formats")
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".tif", ".tiff"} {
		writePNG(t, filepath.Join(manga, "page"+ext))
	}
	writePNG(t, filepath.Join(manga, "page.PNG")) // case must not matter
	if err := os.WriteFile(filepath.Join(manga, "readme.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := mustScan(t, manga)

	if n := len(p.Volumes[0].Pages); n != 9 {
		t.Fatalf("pages = %d, want 9 image files (and not readme.txt)", n)
	}
}

// Hidden files are metadata from the downloader, not pages.
func TestScan_SkipsHiddenFilesAndFolders(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Hidden")
	writePNG(t, filepath.Join(manga, "001.png"))
	writePNG(t, filepath.Join(manga, ".thumb.png"))
	writePNG(t, filepath.Join(manga, ".cache", "002.png"))

	p := mustScan(t, manga)

	if len(p.Volumes) != 1 {
		t.Fatalf("volumes = %v, want 1", volumeNames(p))
	}
	if n := len(p.Volumes[0].Pages); n != 1 {
		t.Fatalf("pages = %d, want 1 — hidden entries must be ignored", n)
	}
}

func TestScan_CBZArchiveIsOneVolume(t *testing.T) {
	root := t.TempDir()
	cbz := filepath.Join(root, "Chapter 1.cbz")

	f, err := os.Create(cbz)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, n := range []string{"010.png", "002.png", "001.png"} {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte{0x89, 'P', 'N', 'G'}); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	p := mustScan(t, cbz)

	if got := volumeNames(p); len(got) != 1 || got[0] != "Chapter 1" {
		t.Fatalf("volumes = %v, want [Chapter 1]", got)
	}
	pages := p.Volumes[0].Pages
	if len(pages) != 3 {
		t.Fatalf("pages = %d, want 3", len(pages))
	}
	want := []string{"001.png", "002.png", "010.png"}
	for i, pg := range pages {
		if pg.Rel != want[i] {
			t.Errorf("page %d = %s, want %s", i, pg.Rel, want[i])
		}
		if pg.Archive != cbz {
			t.Errorf("page %d archive = %q, want %q", i, pg.Archive, cbz)
		}
	}
}

func TestScan_MissingSourceIsAnError(t *testing.T) {
	if _, err := Scan(context.Background(), filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("expected an error for a source that does not exist")
	}
}

func TestScan_SourceWithNoImagesAnywhereIsAnError(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "readme.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Scan(context.Background(), root)
	if err == nil {
		t.Fatal("expected an error when the source holds no images at all")
	}
}

// The default output directory keeps the original tool's convention.
func TestScan_DefaultOutputDirMatchesTheOriginalConvention(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "MyManga")
	writePNG(t, filepath.Join(manga, "001.png"))

	p := mustScan(t, manga)

	if want := manga + "-PDF"; p.Output != want {
		t.Fatalf("Output = %q, want %q", p.Output, want)
	}
}

func TestScan_IsCancellable(t *testing.T) {
	root := t.TempDir()
	manga := filepath.Join(root, "Big")
	for i := 0; i < 50; i++ {
		writePNG(t, filepath.Join(manga, "page", string(rune('a'+i%26)), "001.png"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, manga); err == nil {
		t.Fatal("expected Scan to honour a cancelled context")
	}
}
