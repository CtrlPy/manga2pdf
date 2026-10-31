// Package cli is manga2pdf's command-line front end. It drives internal/core
// and does no conversion work of its own.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/CtrlPy/manga2pdf/internal/core"
	"github.com/CtrlPy/manga2pdf/internal/tui"
)

// Version is set at build time with -ldflags.
var Version = "dev"

const usage = `manga2pdf — convert manga folders and .cbz archives into PDFs

Usage:
  manga2pdf [options] <folder or .cbz>
  manga2pdf                        start the interactive interface

Options:
  -p, --profile NAME   original (default), balanced, or compact
  -o, --output DIR     where to write the PDFs (default: <source>-PDF)
  -f, --force          replace PDFs that already exist
  -q, --quiet          only report problems
  -V, --version        print the version
  -h, --help           print this help

Quality profiles:
  original   pages are embedded untouched; a JPEG stays byte-identical
  balanced   re-encodes for a smaller file, keeping lettering sharp
  compact    smaller still, for reading on a tablet

A page that cannot be read is skipped and named; the rest of the volume is
still written. Existing PDFs are never replaced unless you pass --force.
`

// Run executes the command line. It returns the process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("manga2pdf", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	var (
		profile     string
		output      string
		force       bool
		quiet       bool
		showVersion bool
		showHelp    bool
	)
	fs.StringVar(&profile, "profile", "original", "")
	fs.StringVar(&profile, "p", "original", "")
	fs.StringVar(&output, "output", "", "")
	fs.StringVar(&output, "o", "", "")
	fs.BoolVar(&force, "force", false, "")
	fs.BoolVar(&force, "f", false, "")
	fs.BoolVar(&quiet, "quiet", false, "")
	fs.BoolVar(&quiet, "q", false, "")
	fs.BoolVar(&showVersion, "version", false, "")
	fs.BoolVar(&showVersion, "V", false, "")
	fs.BoolVar(&showHelp, "help", false, "")
	fs.BoolVar(&showHelp, "h", false, "")

	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "manga2pdf: %v\n\n%s", err, usage)
		return 2
	}
	switch {
	case showHelp:
		fmt.Fprint(stdout, usage)
		return 0
	case showVersion:
		fmt.Fprintf(stdout, "manga2pdf %s\n", Version)
		return 0
	}

	rest := fs.Args()
	if len(rest) == 0 {
		// No source: open the interactive interface. The compatibility
		// wrapper still rejects a bare invocation itself, so the original
		// command line is unaffected.
		tui.SetVersion(Version)
		if err := tui.Run(ctx, ""); err != nil {
			fmt.Fprintf(stderr, "manga2pdf: %v\n\n%s", err, usage)
			return 1
		}
		return 0
	}
	if len(rest) > 1 {
		fmt.Fprintf(stderr, "manga2pdf: expected one source, got %d\n", len(rest))
		return 1
	}

	prof, ok := core.ParseProfile(profile)
	if !ok {
		fmt.Fprintf(stderr, "manga2pdf: unknown profile %q (original, balanced, compact)\n", profile)
		return 2
	}

	plan, err := core.Scan(ctx, rest[0])
	if err != nil {
		// A source with nothing convertible is "nothing to do", not a failure
		// — the behaviour the original tool had.
		if errors.Is(err, core.ErrNoImages) {
			if !quiet {
				fmt.Fprintf(stdout, "Nothing to convert in %s\n", filepath.Base(rest[0]))
			}
			return 0
		}
		fmt.Fprintf(stderr, "manga2pdf: %v\n", err)
		return 1
	}
	if output != "" {
		plan.Output = output
	}

	if !quiet {
		fmt.Fprintf(stdout, "Source  %s\n", plan.Source)
		fmt.Fprintf(stdout, "Output  %s\n", plan.Output)
		fmt.Fprintf(stdout, "        %d volume(s), %d pages, %s — profile %s\n\n",
			len(plan.Volumes), plan.Pages(), humanBytes(plan.Bytes()), prof)
	}

	var lastVolume string
	res, err := core.Convert(ctx, plan, core.Options{
		Profile: prof,
		Force:   force,
		Progress: func(p core.Progress) {
			if quiet {
				return
			}
			if p.VolumeName != lastVolume {
				if lastVolume != "" {
					fmt.Fprintln(stdout)
				}
				lastVolume = p.VolumeName
			}
			fmt.Fprintf(stdout, "\r  %s  page %d/%d", p.VolumeName, p.Page, p.Pages)
		},
	})
	if !quiet && lastVolume != "" {
		fmt.Fprintln(stdout)
	}

	if err != nil && !errors.Is(err, core.ErrNoOutput) {
		fmt.Fprintf(stderr, "\nmanga2pdf: %v\n", err)
		return 1
	}

	if !quiet {
		fmt.Fprintln(stdout)
		for _, v := range res.Volumes {
			line := fmt.Sprintf("  %-28s %4d pages  %9s", v.Name+".pdf", v.Pages, humanBytes(v.OutputBytes))
			if v.Pages < v.PagesTotal {
				line += fmt.Sprintf("  (%d skipped)", v.PagesTotal-v.Pages)
			}
			fmt.Fprintln(stdout, line)
		}
	}

	for _, s := range res.Skipped {
		where := s.Volume
		if s.Page != "" {
			where += " · " + s.Page
		}
		fmt.Fprintf(stderr, "  skipped: %s — %s\n", where, s.Reason)
	}

	if !quiet && len(res.Volumes) > 0 {
		fmt.Fprintf(stdout, "\n%s written", humanBytes(res.OutputBytes))
		if res.SourceBytes > 0 && res.Saved() > 0 {
			fmt.Fprintf(stdout, " — %s smaller than the source (%d%%)",
				humanBytes(res.Saved()), 100*res.Saved()/res.SourceBytes)
		}
		fmt.Fprintln(stdout)
	}

	if len(res.Volumes) == 0 {
		return 1
	}
	if len(res.Skipped) > 0 {
		return 1 // something was left out; say so in the exit code
	}
	return 0
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

var _ = os.Stdout
