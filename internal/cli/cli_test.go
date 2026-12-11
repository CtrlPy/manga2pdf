package cli

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The command line is a contract: the original tool's invocations have to keep
// working exactly as they did, whatever is added beside them.

func writePage(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, 40, 56))
	for y := 0; y < 56; y++ {
		for x := 0; x < 40; x++ {
			v := uint8(255)
			if (x/4+y/4)%2 == 0 {
				v = 40
			}
			img.SetGray(x, y, color.Gray{Y: v})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = Run(context.Background(), args, &o, &e)
	return code, o.String(), e.String()
}

// A source argument converts. That is the original tool's whole behaviour and
// nothing added beside it may change it.
func TestRun_ASourceArgumentStillConverts(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Vol01")
	for i := 1; i <= 3; i++ {
		writePage(t, filepath.Join(src, string(rune('0'+i))+".png"))
	}

	code, out, errOut := run(t, "-o", filepath.Join(root, "out"), src)
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(root, "out", "Vol01_original.pdf")); err != nil {
		t.Errorf("no PDF was written: %v\n%s", err, out)
	}
}

// --tui opens the interface on a source instead of converting it. The one
// thing it must not do is convert: that is the difference between the two.
func TestRun_TuiOpensWithoutConverting(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Vol01")
	writePage(t, filepath.Join(src, "001.png"))

	// With no terminal the interface cannot start, which is the error we
	// expect here — what matters is that nothing was converted on the way.
	code, out, errOut := run(t, "--tui", src)
	if code == 0 {
		t.Logf("the interface started and exited: %s%s", out, errOut)
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), "-PDF") {
				t.Errorf("--tui converted the source: %s was written", e.Name())
			}
		}
	}
}

func TestRun_TuiWithoutASourceIsTheSameAsNoArguments(t *testing.T) {
	// Both open the browser; with no terminal both fail the same way.
	withFlag, _, _ := run(t, "--tui")
	bare, _, _ := run(t)
	if withFlag != bare {
		t.Errorf("--tui alone exited %d, no arguments exited %d", withFlag, bare)
	}
}

func TestRun_TuiRejectsMoreThanOneSource(t *testing.T) {
	code, _, errOut := run(t, "--tui", "a", "b")
	if code == 0 {
		t.Error("two sources were accepted")
	}
	if !strings.Contains(errOut, "one source") {
		t.Errorf("the complaint does not say what is wrong: %q", errOut)
	}
}

// The flag has to be in the help, or nobody will find it.
func TestRun_HelpMentionsTui(t *testing.T) {
	code, out, _ := run(t, "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "--tui") {
		t.Errorf("the help does not mention --tui:\n%s", out)
	}
}

// Every flag the original contract rests on still parses.
func TestRun_TheOldFlagsStillParse(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "Vol01")
	writePage(t, filepath.Join(src, "001.png"))

	for _, args := range [][]string{
		{"-p", "compact", "-o", filepath.Join(root, "a"), src},
		{"--profile", "balanced", "--output", filepath.Join(root, "b"), src},
		{"--names", "plain", "-o", filepath.Join(root, "c"), src},
		{"-q", "-o", filepath.Join(root, "d"), src},
		{"-f", "-o", filepath.Join(root, "e"), src},
	} {
		code, out, errOut := run(t, args...)
		if code != 0 {
			t.Errorf("%v exited %d: %s%s", args, code, out, errOut)
		}
	}
}
