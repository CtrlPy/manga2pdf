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
	"syscall"

	"github.com/CtrlPy/manga2pdf/internal/cli"
)

func main() {
	// Ctrl-C cancels the conversion rather than killing the process outright,
	// so the half-written file is cleaned up and finished volumes are kept.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}
