package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestCancelMidVolume(t *testing.T) {
	files, err := collect("../big/Vol01", false)
	if err != nil || len(files) == 0 {
		t.Skip("fixture missing")
	}
	out := "cancel_out.pdf"
	os.Remove(out)
	ctx, cancel := context.WithCancel(context.Background())
	// cancel 120 ms in, well inside a ~420 ms conversion
	go func() { time.Sleep(120 * time.Millisecond); cancel() }()
	start := time.Now()
	err = api.ImportImagesFile(ctx, files, out, pdfcpu.DefaultImportConfig(), model.NewDefaultConfiguration())
	dt := time.Since(start)
	t.Logf("cancel requested at 120ms; ImportImagesFile returned after %v with err=%v", dt, err)
	t.Logf("latency after cancel: %v", dt-120*time.Millisecond)
	if _, serr := os.Stat(out); serr == nil {
		info, _ := os.Stat(out)
		t.Logf("OUTPUT FILE LEFT BEHIND: %s (%d bytes)", out, info.Size())
	} else {
		t.Logf("no output file left behind (clean)")
	}
	matches, _ := filepath.Glob("*.partial")
	t.Logf("stray .partial files: %v", matches)
	os.Remove(out)
}
