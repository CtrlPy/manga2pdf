package core

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// extractImageStreams returns the raw, still-encoded bytes of each page's image
// XObject, in page order. Comparing these against the source file is how we
// prove a page was embedded rather than re-encoded.
func extractImageStreams(t *testing.T, path string) [][]byte {
	t.Helper()
	ctx, err := api.ReadContextFile(context.Background(), path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	xt := ctx.XRefTable

	var out [][]byte
	for p := 1; p <= ctx.PageCount; p++ {
		d, _, _, err := xt.PageDict(context.Background(), p, false)
		if err != nil {
			t.Fatalf("page %d: %v", p, err)
		}
		res, err := xt.DereferenceDict(d["Resources"])
		if err != nil {
			t.Fatalf("page %d resources: %v", p, err)
		}
		xo, err := xt.DereferenceDict(res["XObject"])
		if err != nil {
			t.Fatalf("page %d xobjects: %v", p, err)
		}
		for _, o := range xo {
			sd, _, err := xt.DereferenceStreamDict(o)
			if err != nil || sd == nil {
				continue
			}
			out = append(out, sd.Raw)
			break // one image per page in everything we produce
		}
	}
	return out
}

// zipDir packs every file in dir into a .cbz at dst.
func zipDir(t *testing.T, dir, dst string) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		w, err := zw.Create(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		src, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(w, src); err != nil {
			src.Close()
			t.Fatal(err)
		}
		src.Close()
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}
