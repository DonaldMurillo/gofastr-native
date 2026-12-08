package main

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
)

// codesign -d writes TeamIdentifier=... to stderr. The iOS build's
// self-check reads it through combinedOutputBytes, so stderr must come back.
func TestCombinedOutputBytesIncludesStderr(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	r := &runner{ctx: context.Background(), out: io.Discard}
	got, err := r.combinedOutputBytes("report on stderr", "sh", "-c", "echo Identifier=x; echo TeamIdentifier=ABCDE12345 >&2")
	if err != nil {
		t.Fatal(err)
	}
	if team := signatureTeam(string(got)); team != "ABCDE12345" {
		t.Fatalf("team = %q from %q", team, got)
	}
	if !strings.HasPrefix(string(got), "Identifier=x\n") {
		t.Fatalf("stdout should come first: %q", got)
	}

	dry := &runner{ctx: context.Background(), out: io.Discard, dryRun: true}
	if got, err := dry.combinedOutputBytes("dry", "false"); err != nil || got != nil {
		t.Fatalf("dry run = %q, %v", got, err)
	}
}
