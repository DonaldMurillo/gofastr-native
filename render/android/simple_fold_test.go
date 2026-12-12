package android_test

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/render/android"
)

var updateFoldTable = flag.Bool("update-fold-table", false, "regenerate SimpleFoldTable.java from Go's Unicode tables")

func TestSimpleFoldTable(t *testing.T) {
	const name = "SimpleFoldTable.java"
	want := simpleFoldTable()
	if *updateFoldTable {
		if err := os.WriteFile(name, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := android.Sources.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s differs from Go's Unicode %s folding table. Run go test ./render/android -run TestSimpleFoldTable -args -update-fold-table", name, unicode.Version)
	}
}

// Android releases ship different Unicode versions. Map each noncanonical
// rune to the smallest member of its Go simple-fold cycle.
func simpleFoldTable() string {
	var from, to strings.Builder
	for r := rune(0); r <= unicode.MaxRune; r++ {
		lowest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			lowest = min(lowest, next)
		}
		if lowest != r {
			fmt.Fprintf(&from, "%d,", r)
			fmt.Fprintf(&to, "%d,", lowest)
		}
	}
	return "package dev.gofastr.nativeui;\nfinal class SimpleFoldTable {\n" +
		"    static final int[] FROM = {" + from.String() + "};\n" +
		"    static final int[] TO = {" + to.String() + "};\n}\n"
}
