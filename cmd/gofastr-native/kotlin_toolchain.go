package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/kotlintoolchain"
)

const kotlinToolchainUsage = `usage: gofastr-native kotlin-toolchain [--dir <cache>] [--check]

Downloads the pinned Kotlin ` + kotlintoolchain.Version + ` compiler and standard library from Maven
Central into the cache, checking each file's SHA-256. Builds and extension
check fetch them on their own when an extension lists .kt sources and no
kotlinc is set; run this first to fetch ahead of time or for offline use.

  --dir    cache directory (default $` + kotlintoolchain.EnvCache + ` or the user cache)
  --check  only report which compiler a build would use and what is missing

A kotlinc named by $` + kotlintoolchain.EnvCompiler + ` or found on PATH replaces the pinned
compiler; the pinned kotlin-stdlib is still the one compiled against and
packaged.
`

func kotlinToolchainCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kotlin-toolchain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, kotlinToolchainUsage) }
	dir := fs.String("dir", "", "cache directory")
	check := fs.Bool("check", false, "report without downloading")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprint(stderr, kotlinToolchainUsage)
		return 2
	}
	if *dir != "" {
		absolute, err := filepath.Abs(*dir)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		*dir = absolute
	}
	r := &runner{ctx: ctx, out: stdout}
	if *check {
		cache, err := kotlinCacheDir(r, *dir)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		toolchain, missing, err := kotlintoolchain.Find(cache, kotlinLookup(r))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "Kotlin compiler: %s\nkotlin-stdlib: %s\n", toolchain.Source, toolchain.Stdlib)
		for _, artifact := range missing {
			fmt.Fprintln(stdout, "missing", artifact.URL())
		}
		if len(missing) > 0 {
			fmt.Fprintln(stdout, "Run gofastr-native kotlin-toolchain to download them.")
			return 1
		}
		return 0
	}
	toolchain, err := resolveKotlin(r, *dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "Kotlin compiler: %s\nkotlin-stdlib: %s\n", toolchain.Source, toolchain.Stdlib)
	return 0
}

func kotlinCacheDir(r *runner, dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	return kotlintoolchain.Dir(r.envValue)
}

func kotlinLookup(r *runner) kotlintoolchain.Lookup {
	return kotlintoolchain.Lookup{Getenv: r.envValue, LookPath: exec.LookPath, Java: jdkTool("java")}
}

// resolveKotlin finds the Kotlin compiler and fetches what the pinned
// toolchain is missing. A dry run reports the downloads without making them.
func resolveKotlin(r *runner, dir string) (kotlintoolchain.Toolchain, error) {
	cache, err := kotlinCacheDir(r, dir)
	if err != nil {
		return kotlintoolchain.Toolchain{}, err
	}
	toolchain, missing, err := kotlintoolchain.Find(cache, kotlinLookup(r))
	if err != nil {
		if r.dryRun {
			toolchain.Command, toolchain.Source = []string{"kotlinc"}, "kotlinc (not found)"
			return toolchain, nil
		}
		return toolchain, err
	}
	if len(missing) == 0 {
		return toolchain, nil
	}
	if r.dryRun {
		r.header(fmt.Sprintf("fetch %d pinned Kotlin %s artifacts into %s", len(missing), kotlintoolchain.Version, cache))
		return toolchain, nil
	}
	err = r.do(fmt.Sprintf("fetch the pinned Kotlin %s toolchain", kotlintoolchain.Version), func() error {
		return kotlintoolchain.Fetch(r.ctx, cache, missing, r.out)
	})
	return toolchain, err
}

// splitKotlinSources returns the .kt files among sources.
func splitKotlinSources(sources []string) []string {
	var kotlin []string
	for _, source := range sources {
		if strings.EqualFold(filepath.Ext(source), ".kt") {
			kotlin = append(kotlin, source)
		}
	}
	return kotlin
}

// javaSources returns sources without the .kt files.
func javaSources(sources []string) []string {
	return slices.DeleteFunc(slices.Clone(sources), func(source string) bool {
		return strings.EqualFold(filepath.Ext(source), ".kt")
	})
}

var kotlinStdlibJar = regexp.MustCompile(`^org\.jetbrains\.kotlin_kotlin-stdlib-[0-9][^/\\]*\.jar$`)

// The Maven stdlib jar does not contain these texts. Keep them with the
// rest of the Android build assets so both APK and AAB include them.
func writeKotlinStdlibNotices(assets string) error {
	dir := filepath.Join(assets, "kotlin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, name := range []string{"LICENSE.txt", "COPYRIGHT.txt"} {
		content, err := templates.ReadFile("templates/android/kotlin/" + name)
		if err != nil {
			return err
		}
		if err := writeOwnerOnly(filepath.Join(dir, name), content); err != nil {
			return err
		}
	}
	return nil
}

// withKotlinStdlib replaces any kotlin-stdlib a library set already brings
// with the pinned one, so d8 sees one copy of each kotlin.* class. Newer
// stdlib releases run code compiled against older ones.
func withKotlinStdlib(jars []string, stdlib string) []string {
	out := slices.DeleteFunc(slices.Clone(jars), func(jar string) bool {
		return kotlinStdlibJar.MatchString(filepath.Base(jar))
	})
	return append(out, stdlib)
}

// compileKotlin compiles the .kt files among sources into classes. kotlinc
// reads the .java files only to resolve references; javac compiles them
// afterwards with classes on its classpath.
func compileKotlin(r *runner, toolchain kotlintoolchain.Toolchain, classes string, sources, classpath []string, android bool) error {
	if err := r.do("create the class directory", func() error { return os.MkdirAll(classes, 0o755) }); err != nil {
		return err
	}
	args := toolchain.Args(classes, sources, kotlintoolchain.Options{Classpath: classpath, Android: android})
	if len(args) > 64 && !r.dryRun {
		// Long source lists exceed the Windows command line; kotlinc reads
		// one argument per line from an @file.
		argsFile := filepath.Join(filepath.Dir(classes), "kotlinc.args")
		quoted := make([]string, len(args))
		for index, arg := range args {
			quoted[index] = kotlinArgQuote(arg)
		}
		if err := writeOwnerOnly(argsFile, []byte(strings.Join(quoted, "\n")+"\n")); err != nil {
			return err
		}
		args = []string{"@" + argsFile}
	}
	return r.run("compile the Kotlin sources", toolchain.Command[0], append(slices.Clone(toolchain.Command[1:]), args...)...)
}

func kotlinArgQuote(arg string) string {
	if !strings.ContainsAny(arg, " \t\"'\\") {
		return arg
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(arg) + `"`
}
