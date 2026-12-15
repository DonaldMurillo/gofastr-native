package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// runner executes (or, with dryRun, only prints) the build's steps. Every
// external command goes through it, so --dry-run shows exactly what a real
// run would execute, in order, and a failure names the step it broke.
type runner struct {
	ctx    context.Context
	out    io.Writer
	dryRun bool
	// env is appended to the process environment for every command
	// (PATH with the pinned gomobile/gobind first, the Android SDK vars).
	env  []string
	step int
	dir  string
	// probe and getenv replace doctor's read-only queries and environment
	// reads in tests. Nil means run the command (quietOutput) and read the
	// real environment.
	probe  func(name string, args ...string) (string, error)
	getenv func(string) string
}

// query runs a read-only doctor probe: no step header, stdout only.
func (r *runner) query(name string, args ...string) (string, error) {
	if r.probe != nil {
		return r.probe(name, args...)
	}
	if (strings.EqualFold(filepath.Base(name), "go") || strings.EqualFold(filepath.Base(name), "go.exe")) && len(args) > 0 && args[0] == "list" {
		// Ambient GOFLAGS=-mod=mod must not let a doctor probe update the
		// consuming app's manifests. Preserve vendor mode when applicable.
		mode := readOnlyModuleFlag(r.ctx, r.dir)
		args = append([]string{"list", mode}, args[1:]...)
	}
	return r.quietOutput(name, args...)
}

func (r *runner) envValue(key string) string {
	if r.getenv != nil {
		return r.getenv(key)
	}
	return os.Getenv(key)
}

func (r *runner) header(desc string) {
	r.step++
	fmt.Fprintf(r.out, "\n[%d] %s\n", r.step, desc)
}

func (r *runner) command(name string, args ...string) *exec.Cmd {
	// Call the SDK's Java entry points directly on Windows. This also avoids
	// cmd.exe reparsing paths and arguments containing spaces or metacharacters.
	if runtime.GOOS == "windows" {
		switch strings.ToLower(filepath.Base(name)) {
		case "d8.bat":
			args = append([]string{"-cp", filepath.Join(filepath.Dir(name), "lib", "d8.jar"), "com.android.tools.r8.D8"}, args...)
			name = jdkTool("java")
		case "apksigner.bat":
			args = append([]string{"-jar", filepath.Join(filepath.Dir(name), "lib", "apksigner.jar")}, args...)
			name = jdkTool("java")
		}
	}
	cmd := exec.CommandContext(r.ctx, name, args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), r.env...)
	// A child that keeps its pipes open after exit (a simulator helper,
	// an emulator it forked) must not wedge Wait.
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// run executes one step, streaming its output.
func (r *runner) run(desc, name string, args ...string) error {
	r.header(desc)
	fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
	if r.dryRun {
		return nil
	}
	cmd := r.command(name, args...)
	cmd.Stdout = r.out
	cmd.Stderr = r.out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("step %d (%s): %w", r.step, desc, err)
	}
	return nil
}

// runFiltered is run, but leaves out the output lines drop matches and then
// reports how many it left out, labelled with note.
func (r *runner) runFiltered(desc string, drop func(line string) bool, note string, name string, args ...string) error {
	r.header(desc)
	fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
	if r.dryRun {
		return nil
	}
	filter := &lineFilter{out: r.out, drop: drop}
	cmd := r.command(name, args...)
	cmd.Stdout = filter
	cmd.Stderr = filter
	err := cmd.Run()
	filter.flush()
	if filter.dropped > 0 {
		fmt.Fprintf(r.out, "    (%s: %d)\n", note, filter.dropped)
	}
	if err != nil {
		return fmt.Errorf("step %d (%s): %w", r.step, desc, err)
	}
	return nil
}

// lineFilter passes whole lines to out unless drop matches them.
type lineFilter struct {
	out     io.Writer
	drop    func(string) bool
	pending []byte
	dropped int
}

func (filter *lineFilter) Write(p []byte) (int, error) {
	filter.pending = append(filter.pending, p...)
	for {
		end := bytes.IndexByte(filter.pending, '\n')
		if end < 0 {
			return len(p), nil
		}
		filter.emit(filter.pending[:end+1])
		filter.pending = filter.pending[end+1:]
	}
}

func (filter *lineFilter) emit(line []byte) {
	if filter.drop(strings.TrimRight(string(line), "\r\n")) {
		filter.dropped++
		return
	}
	_, _ = filter.out.Write(line)
}

func (filter *lineFilter) flush() {
	if len(filter.pending) > 0 {
		filter.emit(filter.pending)
		filter.pending = nil
	}
}

// tolerate runs a step whose failure is expected and harmless (booting a
// simulator that is already booted).
func (r *runner) tolerate(desc, name string, args ...string) {
	if err := r.run(desc, name, args...); err != nil {
		fmt.Fprintf(r.out, "    (ignored: %v)\n", err)
	}
}

// output runs a step and returns its stdout. In a dry run nothing runs and
// placeholder stands in for the answer.
func (r *runner) output(desc, placeholder, name string, args ...string) (string, error) {
	b, err := r.outputBytes(desc, []byte(placeholder), name, args...)
	return strings.TrimSpace(string(b)), err
}

func (r *runner) outputBytes(desc string, placeholder []byte, name string, args ...string) ([]byte, error) {
	r.header(desc)
	fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
	if r.dryRun {
		return placeholder, nil
	}
	cmd := r.command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("step %d (%s): %w\n%s", r.step, desc, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// combinedOutputBytes runs a step and returns stdout followed by stderr,
// for tools such as codesign -d that report on stderr. In a dry run
// nothing runs and it returns nil.
func (r *runner) combinedOutputBytes(desc, name string, args ...string) ([]byte, error) {
	r.header(desc)
	fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
	if r.dryRun {
		return nil, nil
	}
	cmd := r.command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("step %d (%s): %w\n%s", r.step, desc, err, strings.TrimSpace(stderr.String()))
	}
	return append(stdout.Bytes(), stderr.Bytes()...), nil
}

// do runs an in-process step (writing a file, repacking a zip).
func (r *runner) do(desc string, fn func() error) error {
	r.header(desc)
	if r.dryRun {
		return nil
	}
	if err := fn(); err != nil {
		return fmt.Errorf("step %d (%s): %w", r.step, desc, err)
	}
	return nil
}

func (r *runner) sleep(d time.Duration, why string) {
	r.header(fmt.Sprintf("wait %s %s", d, why))
	if r.dryRun {
		return
	}
	select {
	case <-time.After(d):
	case <-r.ctx.Done():
	}
}

// shellJoin renders a command the way a person would paste it.
func shellJoin(name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	for _, a := range append([]string{name}, args...) {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
