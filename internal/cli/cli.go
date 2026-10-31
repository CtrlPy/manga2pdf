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
  manga2pdf --tui <folder or .cbz> start it on that source

Options:
      --tui            open the interface instead of converting; the quality
                       and the output folder are then chosen on screen
  -p, --profile NAME   original (default), balanced, or compact
  -o, --output DIR     where to write the PDFs (default: <source>-PDF)
  -f, --force          replace PDFs that already exist
      --names STYLE    profile (default) names files Vol01_balanced.pdf;
                       plain names them Vol01.pdf
  -q, --quiet          only report problems
  -V, --version        print the version
  -h, --help           print this help

Quality profiles:
  original   pages are embedded untouched; a JPEG stays byte-identical
  balanced   re-encodes for a smaller file, keeping lettering sharp
  compact    smaller still, for reading on a tablet

The quality is part of the file name, so the same volume can be converted at
two qualities and the results kept side by side.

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
		names       string
		quiet       bool
		useTUI      bool
		showVersion bool
		showHelp    bool
	)
	fs.StringVar(&profile, "profile", "original", "")
	fs.StringVar(&profile, "p", "original", "")
	fs.StringVar(&output, "output", "", "")
	fs.StringVar(&output, "o", "", "")
	fs.BoolVar(&force, "force", false, "")
	fs.BoolVar(&force, "f", false, "")
	fs.StringVar(&names, "names", "profile", "")
	fs.BoolVar(&quiet, "quiet", false, "")
	fs.BoolVar(&quiet, "q", false, "")
	fs.BoolVar(&useTUI, "tui", false, "")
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
	if len(rest) > 1 {
		fmt.Fprintf(stderr, "manga2pdf: expected one source, got %d\n", len(rest))
		return 1
	}
	if useTUI || len(rest) == 0 {
		// The interface, either where the terminal is or on the source it was
		// given. A source on its own still converts — that is the original
		// tool's whole behaviour, and the compatibility wrapper rejects a bare
		// invocation itself, so the original command line is unaffected.
		source := ""
		if len(rest) == 1 {
			source = rest[0]
		}
		tui.SetVersion(Version)
		if err := tui.Run(ctx, source); err != nil {
			fmt.Fprintf(stderr, "manga2pdf: %v\n\n%s", err, usage)
			return 1
		}
		return 0
	}

	prof, ok := core.ParseProfile(profile)
	if !ok {
		fmt.Fprintf(stderr, "manga2pdf: unknown profile %q (original, balanced, compact)\n", profile)
		return 2
	}
	var style core.NameStyle
	switch names {
	case "profile":
		style = core.NameWithProfile
	case "plain":
		style = core.NamePlain
	default:
		fmt.Fprintf(stderr, "manga2pdf: unknown name style %q (profile, plain)\n", names)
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
	plan.Names = style
	// The original tool converted everything under the folder it was given,
	// loose images in the root included. On the command line the folder you
	// named is the choice you made, so nothing here is left out; the interface
	// is where volumes are picked one by one.
	plan.SelectAll()

	if st := core.CheckOutput(plan.Output); !st.OK() {
		fmt.Fprintf(stderr, "manga2pdf: cannot write to %s — %v\n", plan.Output, st.Err)
		return 1
	}

	if !quiet {
		fmt.Fprintf(stdout, "Source  %s\n", plan.Source)
		fmt.Fprintf(stdout, "Output  %s\n", plan.Output)
		fmt.Fprintf(stdout, "        %d volume(s), %d pages, %s — profile %s\n\n",
			len(plan.Volumes), plan.Pages(), humanBytes(plan.Bytes()), prof)
		for _, v := range plan.Selected() {
			fmt.Fprintf(stdout, "  → %s\n", core.OutputName(v.Name, prof, plan.Names))
		}
		fmt.Fprintln(stdout)
	}

	onConflict := core.ConflictSkip
	if force {
		onConflict = core.ConflictReplace
	}

	// A counter that rewrites its own line is for a terminal. Redirected to a
	// file it becomes one line per page, which buries the result it is meant
	// to introduce, so there it reports once per volume instead.
	live := isTerminal(stdout)

	var lastVolume string
	res, err := core.Convert(ctx, plan, core.Options{
		Profile:    prof,
		OnConflict: onConflict,
		Progress: func(p core.Progress) {
			if quiet {
				return
			}
			if p.VolumeName != lastVolume {
				if lastVolume != "" && live {
					fmt.Fprintln(stdout)
				}
				lastVolume = p.VolumeName
				if !live {
					fmt.Fprintf(stdout, "  %s  %d pages\n", p.VolumeName, p.Pages)
				}
			}
			if live {
				fmt.Fprintf(stdout, "\r  %s  page %d/%d", p.VolumeName, p.Page, p.Pages)
			}
		},
	})
	if !quiet && lastVolume != "" && live {
		fmt.Fprintln(stdout)
	}

	if err != nil && !errors.Is(err, core.ErrNoOutput) {
		fmt.Fprintf(stderr, "\nmanga2pdf: %v\n", err)
		return 1
	}

	if !quiet {
		fmt.Fprintln(stdout)
		for _, v := range res.Volumes {
			line := fmt.Sprintf("  %-32s %4d pages  %9s",
				filepath.Base(v.Path), v.Pages, humanBytes(v.OutputBytes))
			if v.Pages < v.PagesTotal {
				line += fmt.Sprintf("  (%d of %d pages skipped)", v.PagesTotal-v.Pages, v.PagesTotal)
			}
			fmt.Fprintln(stdout, line)
		}
	}

	// Volumes and pages are reported apart: a missing volume is a missing book,
	// and counting it among skipped pages once made one look like the other.
	for _, s := range res.Conflicts() {
		fmt.Fprintf(stderr, "  not converted: %s — %s\n", s.Volume, s.Reason)
	}
	if len(res.Conflicts()) > 0 && !force {
		fmt.Fprintln(stderr, "  pass --force to replace them, or -o to write elsewhere")
	}
	for _, s := range res.Failures() {
		fmt.Fprintf(stderr, "  failed: %s — %s\n", s.Volume, s.Reason)
	}
	for _, s := range res.SkippedPages() {
		fmt.Fprintf(stderr, "  skipped page: %s · %s — %s\n", s.Volume, s.Page, s.Reason)
	}

	if !quiet && len(res.Volumes) > 0 {
		fmt.Fprintf(stdout, "\n%s written", humanBytes(res.OutputBytes))
		if res.SourceBytes > 0 && res.Saved() > 0 {
			fmt.Fprintf(stdout, " — %s smaller than the source (%d%%)",
				humanBytes(res.Saved()), 100*res.Saved()/res.SourceBytes)
		}
		fmt.Fprintln(stdout)
	}

	switch res.Outcome() {
	case core.OutcomeComplete:
		return 0
	case core.OutcomePartial:
		return 1 // something was left out; say so in the exit code
	default:
		if !quiet {
			fmt.Fprintln(stdout, "Nothing was written.")
		}
		return 1
	}
}

// isTerminal reports whether this writer is a terminal, which is what decides
// between a live counter and a line per volume.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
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
