package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// What a volume is made of is shown before anything is converted, so a reader
// can tell a complete book from a folder that is missing half its chapters.

func TestVolume_ChaptersAreTheFoldersThePagesCameFrom(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Berserk")
	for _, ch := range []string{"Ch001", "Ch002", "Ch010"} {
		writePNG(t, filepath.Join(src, "Vol01", ch, "001.png"))
		writePNG(t, filepath.Join(src, "Vol01", ch, "002.png"))
	}

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Volumes[0].Chapters()
	want := []string{"Ch001", "Ch002", "Ch010"}
	if len(got) != len(want) {
		t.Fatalf("chapters = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("chapter %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// A volume whose pages lie directly in its folder has no chapters at all —
// saying it has one named "." would be an invention.
func TestVolume_LoosePagesHaveNoChapters(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Emanon")
	writePNG(t, filepath.Join(src, "001.png"))
	writePNG(t, filepath.Join(src, "002.png"))

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Volumes[0].Chapters(); len(got) != 0 {
		t.Errorf("chapters = %v, want none", got)
	}
}

// Chapters are listed in reading order, which is not alphabetical order: a
// chapter 10 that sorts before chapter 2 would misdescribe the book.
func TestVolume_ChaptersFollowReadingOrder(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Series")
	for _, ch := range []string{"Ch2", "Ch10", "Ch1"} {
		writePNG(t, filepath.Join(src, "Vol01", ch, "001.png"))
	}

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Volumes[0].Chapters()
	want := []string{"Ch1", "Ch2", "Ch10"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("chapters = %v, want %v", got, want)
		}
	}
}

// A zero-byte page is a download that stopped half way, and it will be skipped
// during conversion. Saying so before the run starts is the difference between
// a warning and a surprise.
func TestVolume_EmptyPagesAreReportedAsUnreadable(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Torn")
	writePNG(t, filepath.Join(src, "001.png"))
	if err := os.WriteFile(filepath.Join(src, "002.png"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	writePNG(t, filepath.Join(src, "003.png"))

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	bad := plan.Volumes[0].Unreadable()
	if len(bad) != 1 {
		t.Fatalf("unreadable = %d pages, want 1", len(bad))
	}
	if bad[0].Rel != "002.png" {
		t.Errorf("unreadable page is %q, want 002.png", bad[0].Rel)
	}
}

func TestVolume_AWholeVolumeReportsNothingUnreadable(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Whole")
	writePNG(t, filepath.Join(src, "001.png"))
	writePNG(t, filepath.Join(src, "002.png"))

	plan, err := Scan(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if bad := plan.Volumes[0].Unreadable(); len(bad) != 0 {
		t.Errorf("unreadable = %v, want none", bad)
	}
}

// Front ends ask core what counts as a page rather than keeping their own
// list, so the browser and the converter can never disagree about it.
func TestIsPageAndIsArchiveAgreeWithWhatScanTakes(t *testing.T) {
	for _, name := range []string{"001.jpg", "a.JPEG", "b.png", "c.webp", "d.tif", "e.BMP", "f.gif"} {
		if !IsPage(name) {
			t.Errorf("IsPage(%q) = false, but Scan would take it as a page", name)
		}
	}
	for _, name := range []string{"notes.txt", "cover.pdf", "x.cbz", "y", ".hidden"} {
		if IsPage(name) {
			t.Errorf("IsPage(%q) = true, but Scan would ignore it", name)
		}
	}
	for _, name := range []string{"v1.cbz", "v2.CBZ", "v3.zip"} {
		if !IsArchive(name) {
			t.Errorf("IsArchive(%q) = false", name)
		}
	}
	if IsArchive("001.jpg") || IsArchive("folder") {
		t.Error("IsArchive took something that is not an archive")
	}
}
