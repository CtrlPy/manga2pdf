// Minimal manga->PDF converter in Go, mirroring the Python core's contract.
package main

import (
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

var imgExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".tif": true, ".tiff": true}

var digits = regexp.MustCompile(`(\d+)`)

// natural sort key comparison: ch10 after ch9
func natLess(a, b string) bool {
	as, bs := digits.Split(a, -1), digits.Split(b, -1)
	an, bn := digits.FindAllString(a, -1), digits.FindAllString(b, -1)
	for i := 0; i < len(as) || i < len(bs); i++ {
		if i < len(as) && i < len(bs) {
			x, y := strings.ToLower(as[i]), strings.ToLower(bs[i])
			if x != y {
				return x < y
			}
		}
		if i < len(an) && i < len(bn) {
			x, _ := strconv.Atoi(an[i])
			y, _ := strconv.Atoi(bn[i])
			if x != y {
				return x < y
			}
		}
	}
	return len(a) < len(b)
}

func collect(root string, shallow bool) ([]string, error) {
	var out []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if shallow && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if imgExt[strings.ToLower(filepath.Ext(p))] {
			out = append(out, p)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		ri, _ := filepath.Rel(root, out[i])
		rj, _ := filepath.Rel(root, out[j])
		return natLess(ri, rj)
	})
	return out, err
}

// convertVolume writes one PDF. Per-page isolation: a bad page is skipped, not fatal.
func convertVolume(ctx context.Context, files []string, out string, progress func(int, int)) (int, []string, error) {
	var skipped []string
	var good []string
	// pdfcpu has no per-page callback, so import page by page into a growing doc.
	tmp := out + ".partial"
	defer os.Remove(tmp)

	imp := pdfcpu.DefaultImportConfig()
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed

	for i, f := range files {
		select {
		case <-ctx.Done():
			return 0, skipped, ctx.Err()
		default:
		}
		// validate the page cheaply; a bad page is skipped, not fatal
		fh, err := os.Open(f)
		if err != nil {
			skipped = append(skipped, filepath.Base(f))
			continue
		}
		_, _, derr := image.DecodeConfig(fh)
		fh.Close()
		if derr != nil {
			skipped = append(skipped, filepath.Base(f))
			continue
		}
		good = append(good, f)
		if progress != nil {
			progress(i+1, len(files))
		}
	}
	if len(good) == 0 {
		return 0, skipped, fmt.Errorf("no usable pages")
	}
	if err := api.ImportImagesFile(ctx, good, tmp, imp, conf); err != nil {
		return 0, skipped, err
	}
	if err := os.Rename(tmp, out); err != nil {
		return 0, skipped, err
	}
	return len(good), skipped, nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Println("usage: goconv <manga_dir>")
		os.Exit(1)
	}
	src := strings.TrimRight(os.Args[1], "/")
	dst := src + "-PDF"
	if err := os.MkdirAll(dst, 0o755); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	ctx := context.Background()
	start := time.Now()

	entries, _ := os.ReadDir(src)
	var vols []string
	for _, e := range entries {
		if e.IsDir() {
			vols = append(vols, filepath.Join(src, e.Name()))
		}
	}
	// root images alongside volumes must not be silently lost
	rootImgs, _ := collect(src, true)
	type job struct {
		path    string
		shallow bool
	}
	var jobs []job
	for _, v := range vols {
		jobs = append(jobs, job{v, false})
	}
	if len(vols) == 0 {
		jobs = []job{{src, false}}
	} else if len(rootImgs) > 0 {
		jobs = append(jobs, job{src, true})
	}
	for _, jb := range jobs {
		v := jb.path
		files, err := collect(v, jb.shallow)
		if err != nil || len(files) == 0 {
			fmt.Printf("  skip %s: no images\n", filepath.Base(v))
			continue
		}
		out := filepath.Join(dst, filepath.Base(v)+".pdf")
		n, skipped, err := convertVolume(ctx, files, out, nil)
		if err != nil {
			fmt.Printf("  %s: FAILED: %v\n", filepath.Base(v), err)
			continue
		}
		fmt.Printf("  %s: %d pages", filepath.Base(v), n)
		if len(skipped) > 0 {
			fmt.Printf(", %d skipped: %v", len(skipped), skipped)
		}
		fmt.Println()
	}
	fmt.Printf("done in %.2fs\n", time.Since(start).Seconds())
}
