// Command manga2pdf converts folders and .cbz archives of manga images into
// PDFs, one per volume.
//
// Given a source it converts straight away; given nothing it starts the
// interactive terminal interface.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/CtrlPy/manga2pdf/internal/cli"
	"github.com/CtrlPy/manga2pdf/internal/core"
)

func main() {
	// A soft heap limit sized to what this machine can actually spare. On a
	// machine with room it sits far above the working set and never engages;
	// on one without, the collector works harder rather than the heap growing
	// until the kernel kills the run half way through a volume. Setting the
	// process limit is the program's decision, not the conversion core's.
	if limit := core.MemoryLimit(); limit > 0 {
		debug.SetMemoryLimit(limit)
	}

	// Ctrl-C cancels the conversion rather than killing the process outright,
	// so the half-written file is cleaned up and finished volumes are kept.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}
