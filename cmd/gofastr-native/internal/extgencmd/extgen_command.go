package extgencmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension/extgen"
)

type ExtensionGenFlags struct {
	Pkg, Out, Lang, Types, Namespace, JavaPackage string
	Skeleton, Check, DryRun                       bool
}

// extensionGen runs "extension gen": it generates wire types for a Go
// package directory and writes them, or with --check compares them.
func ExtensionGen(flags ExtensionGenFlags, stdout, stderr io.Writer) int {
	if flags.Pkg == "" {
		fmt.Fprintln(stderr, "extension gen requires --pkg <directory>")
		return 2
	}
	if info, err := os.Stat(flags.Pkg); err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "extension gen: --pkg %s is not a directory\n", flags.Pkg)
		return 2
	}
	cfg := extgen.Config{Dir: flags.Pkg, Namespace: flags.Namespace, JavaPackage: flags.JavaPackage, Skeleton: flags.Skeleton}
	languages, err := ParseExtGenLanguages(flags.Lang)
	if err != nil {
		fmt.Fprintf(stderr, "extension gen: %v\n", err)
		return 2
	}
	cfg.Languages = languages
	for _, name := range strings.Split(flags.Types, ",") {
		if name = strings.TrimSpace(name); name != "" {
			cfg.Types = append(cfg.Types, name)
		}
	}
	files, err := extgen.Generate(cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	out := flags.Out
	if out == "" {
		out = flags.Pkg
	}
	if flags.Check {
		return checkGenerated(out, files, stdout)
	}
	if flags.DryRun {
		for _, file := range files {
			fmt.Fprintf(stdout, "would write %s\n", filepath.Join(out, file.Name))
		}
		fmt.Fprintln(stdout, "NOT RUN: writes (dry run)")
		return 0
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, file := range files {
		path := filepath.Join(out, file.Name)
		if file.Skeleton {
			if _, err := os.Lstat(path); err == nil {
				fmt.Fprintf(stdout, "kept %s (adapter skeletons never overwrite)\n", path)
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(stderr, err)
				return 1
			}
		} else if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, file.Content) {
			fmt.Fprintf(stdout, "unchanged %s\n", path)
			continue
		}
		if err := os.WriteFile(path, file.Content, 0o644); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "wrote %s\n", path)
	}
	return 0
}

// checkGenerated reports each generated file that is missing or differs
// from what gen would write. Skeletons are hand-edited and not compared.
func checkGenerated(out string, files []extgen.File, stdout io.Writer) int {
	stale := 0
	for _, file := range files {
		if file.Skeleton {
			continue
		}
		path := filepath.Join(out, file.Name)
		current, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			fmt.Fprintf(stdout, "FAIL: %s is missing\n", path)
			stale++
		case err != nil:
			fmt.Fprintf(stdout, "FAIL: %s: %v\n", path, err)
			stale++
		case !bytes.Equal(current, file.Content):
			fmt.Fprintf(stdout, "FAIL: %s is out of date\n", path)
			stale++
		default:
			fmt.Fprintf(stdout, "ok %s\n", path)
		}
	}
	if stale > 0 {
		fmt.Fprintf(stdout, "FAIL: %d generated file(s) out of date; run gofastr-native extension gen with the same flags, without --check\n", stale)
		return 1
	}
	fmt.Fprintln(stdout, "PASS: generated files are up to date")
	return 0
}

// parseExtGenLanguages reads --lang: empty for the default (Swift plus the
// manifest's Android language), all, or a comma list of swift, kotlin and
// java.
func ParseExtGenLanguages(value string) ([]extgen.Language, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if value == "all" {
		return append([]extgen.Language(nil), extgen.Languages...), nil
	}
	var languages []extgen.Language
	for _, name := range strings.Split(value, ",") {
		language := extgen.Language(strings.TrimSpace(name))
		if !slices.Contains(extgen.Languages, language) {
			return nil, fmt.Errorf("--lang must be swift, kotlin, java, all or a comma list of them, not %q", value)
		}
		if !slices.Contains(languages, language) {
			languages = append(languages, language)
		}
	}
	return languages, nil
}
