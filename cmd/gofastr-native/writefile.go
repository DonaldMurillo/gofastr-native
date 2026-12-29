package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

// pruneGeneratedSources runs pruneGenerated outside a dry run and names
// what it removed. A dry run never touches the output directory.
func pruneGeneratedSources(r *runner, roots, keep []string) error {
	if r.dryRun {
		return nil
	}
	removed, err := projectfs.PruneGenerated(roots, keep)
	if len(removed) > 0 {
		names := make([]string, len(removed))
		for i, path := range removed {
			names[i] = filepath.Base(path)
		}
		fmt.Fprintf(r.out, "    (removed %d stale generated source(s): %s)\n", len(removed), strings.Join(names, ", "))
	}
	if err != nil {
		return fmt.Errorf("remove stale generated sources: %w", err)
	}
	return nil
}
