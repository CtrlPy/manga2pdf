package core

import (
	"os"
	"path/filepath"
	"strings"
)

// sweepPartials removes leftovers from a run that ended without running its
// cleanup — the terminal closed, the power went, the process was killed. Such
// a file is never completed, is invisible to the user, and costs as much space
// as the PDF would have.
//
// It only ever removes a regular file whose name is one this plan could itself
// have written, in this plan's own output folder. The working tree it runs in
// holds the owner's manga and PDFs: a blanket sweep of "*.partial" would be a
// cheaper rule and a worse one.
func sweepPartials(plan *Plan) {
	entries, err := os.ReadDir(plan.Output)
	if err != nil {
		return
	}
	prefixes := make([]string, 0, len(plan.Volumes))
	for _, v := range plan.Volumes {
		prefixes = append(prefixes, v.Name)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".pdf"+partialSuffix) {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(name, p) {
				os.Remove(filepath.Join(plan.Output, name))
				break
			}
		}
	}
}
