package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"go/format"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
)

const pluginUsage = `Usage:
  gofastr-native plugin init --name <name> --out <new-directory> [--package <go-package>] [--dry-run]

init creates a nativeui plugin package inside an existing Go module that
requires gofastr-native: a Go package whose New returns a nativeui.Plugin that
adds a screen, attaches an action to an app screen, wraps actions and has start
and stop hooks. --name is the plugin's unique name, such as example.feedback.
--package defaults to the --out directory name. An app made by init adds it in
screens/plugins.go.
`

// pluginNamePattern bounds plugin names: dotted lowercase words.
var pluginNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}(\.[a-z][a-z0-9-]{0,39}){0,5}$`)

func pluginCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, pluginUsage)
		return 0
	}
	if args[0] != "init" {
		fmt.Fprintf(stderr, "unknown plugin command %q\n%s", args[0], pluginUsage)
		return 2
	}
	flags := flag.NewFlagSet("plugin init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, pluginUsage) }
	dry := flags.Bool("dry-run", false, "list the files without writing them")
	name := flags.String("name", "", "the plugin's unique name, such as example.feedback")
	directory := flags.String("out", "", "new package directory")
	goPackage := flags.String("package", "", "Go package name (default: the --out directory name)")
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected plugin arguments:", flags.Args())
		return 2
	}
	if err := scaffoldPlugin(&runner{ctx: ctx, out: stdout, dryRun: *dry}, *name, *directory, *goPackage); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func scaffoldPlugin(r *runner, name, directory, pkg string) error {
	if !pluginNamePattern.MatchString(name) {
		return fmt.Errorf("--name %q must be dotted lowercase words, such as example.feedback", name)
	}
	directory, module, pkg, err := libraryDirectory(directory, pkg)
	if err != nil {
		return err
	}
	files, err := pluginFiles(name, pkg)
	if err != nil {
		return err
	}
	if err := r.do("create plugin "+name+" in "+directory, func() error {
		return writeScaffold(directory, files, writeNewScaffoldFile)
	}); err != nil {
		return err
	}
	for _, filename := range sortedScaffoldFiles(files) {
		fmt.Fprintf(r.out, "  %s\n", filepath.Join(directory, filename))
	}
	if r.dryRun {
		fmt.Fprintln(r.out, "NOT RUN: no files or directories created (dry run)")
		return nil
	}
	relative, err := filepath.Rel(module, directory)
	if err != nil {
		relative = directory
	}
	fmt.Fprintf(r.out, "Created plugin package %s. Next, from %s:\n  go mod tidy\n  go test ./%s\n", pkg, module, filepath.ToSlash(relative))
	fmt.Fprintln(r.out, "Then add it to an app's screens/plugins.go. See its README.md.")
	return nil
}

func pluginFiles(name, pkg string) (map[string][]byte, error) {
	if !pluginNamePattern.MatchString(name) {
		return nil, fmt.Errorf("--name %q must be dotted lowercase words, such as example.feedback", name)
	}
	if !validScaffoldPackage(pkg) {
		return nil, fmt.Errorf("--package %q must be a lowercase Go identifier", pkg)
	}
	last := name[strings.LastIndex(name, ".")+1:]
	label := strings.ToUpper(last[:1]) + strings.ReplaceAll(last[1:], "-", " ")
	data := map[string]string{
		"Package": pkg, "Identity": name, "Name": strconv.Quote(name),
		"Route": strconv.Quote("/plugins/" + pkg), "RoutePath": "/plugins/" + pkg,
		"Action": strconv.Quote("open-" + name), "Label": strconv.Quote(label),
	}
	files := map[string][]byte{}
	for source, target := range map[string]string{"plugin.go.tmpl": "plugin.go", "plugin_test.go.tmpl": "plugin_test.go", "readme.md.tmpl": "README.md"} {
		content, err := extensionScaffolds.ReadFile("scaffolds/plugin/" + source)
		if err != nil {
			return nil, err
		}
		parsed, err := template.New(source).Delims("<%", "%>").Option("missingkey=error").Parse(string(content))
		if err != nil {
			return nil, err
		}
		var rendered bytes.Buffer
		if err := parsed.Execute(&rendered, data); err != nil {
			return nil, err
		}
		content = rendered.Bytes()
		if strings.HasSuffix(target, ".go") {
			if content, err = format.Source(content); err != nil {
				return nil, fmt.Errorf("%s: %w", source, err)
			}
		}
		files[target] = content
	}
	return files, nil
}
