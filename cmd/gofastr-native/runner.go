package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

// runner executes (or, with dryRun, only prints) the build's steps.
type runner struct {
	ctx    context.Context
	out    io.Writer
	dryRun bool
	env    []string
	step   int
	dir    string
	probe  func(name string, args ...string) (string, error)
	getenv func(string) string
}

func (r *runner) query(name string, args ...string) (string, error) {
	if r.probe != nil {
		return r.probe(name, args...)
	}
	if (strings.EqualFold(filepath.Base(name), "go") || strings.EqualFold(filepath.Base(name), "go.exe")) && len(args) > 0 && args[0] == "list" {
		args = append([]string{"list", projectfs.ReadOnlyModuleFlag(r.ctx, r.dir)}, args[1:]...)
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

func (r *runner) run(desc, name string, args ...string) error {
	return r.runFiltered(desc, nil, "", name, args...)
}

func (r *runner) runFiltered(desc string, drop func(line string) bool, note string, name string, args ...string) error {
	r.header(desc)
	fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
	if r.dryRun {
		return nil
	}
	out := r.out
	var filter *lineFilter
	if drop != nil {
		filter = &lineFilter{out: r.out, drop: drop}
		out = filter
	}
	cmd := r.command(name, args...)
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if filter != nil {
		filter.flush()
		if filter.failed {
			err = errors.Join(err, errors.New("output filter failed"))
		}
		if filter.dropped > 0 {
			fmt.Fprintf(r.out, "    (%s: %d)\n", note, filter.dropped)
		}
	}
	if err != nil {
		return fmt.Errorf("step %d (%s): %w", r.step, desc, err)
	}
	return nil
}

type lineFilter struct {
	out     io.Writer
	drop    func(string) bool
	pending []byte
	dropped int
	failed  bool
}

func (f *lineFilter) Write(p []byte) (int, error) {
	f.pending = append(f.pending, p...)
	for {
		end := bytes.IndexByte(f.pending, '\n')
		if end < 0 {
			return len(p), nil
		}
		f.emit(f.pending[:end+1])
		f.pending = f.pending[end+1:]
	}
}

// Continue draining the child after a filter panic and report the failure
// after Wait. Closing the pipe early can hide the tool's own diagnostics.
func (f *lineFilter) omit(line []byte) (drop bool) {
	defer func() {
		if recover() != nil {
			f.failed = true
		}
	}()
	return f.drop(strings.TrimRight(string(line), "\r\n"))
}

func (f *lineFilter) emit(line []byte) {
	if !f.failed && f.omit(line) {
		f.dropped++
		return
	}
	_, _ = f.out.Write(line)
}

func (f *lineFilter) flush() {
	if len(f.pending) > 0 {
		f.emit(f.pending)
		f.pending = nil
	}
}

func (r *runner) tolerate(desc, name string, args ...string) {
	if err := r.run(desc, name, args...); err != nil {
		fmt.Fprintf(r.out, "    (ignored: %v)\n", err)
	}
}

func (r *runner) output(desc, placeholder, name string, args ...string) (string, error) {
	b, err := r.outputBytes(desc, []byte(placeholder), name, args...)
	return strings.TrimSpace(string(b)), err
}

func (r *runner) captureBytes(desc string, placeholder []byte, combine bool, name string, args ...string) ([]byte, error) {
	r.header(desc)
	fmt.Fprintf(r.out, "    $ %s\n", shellJoin(name, args))
	if r.dryRun {
		return placeholder, nil
	}
	cmd := r.command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("step %d (%s): %w\n%s", r.step, desc, err, strings.TrimSpace(stderr.String()))
	}
	if combine {
		return append(stdout.Bytes(), stderr.Bytes()...), nil
	}
	return stdout.Bytes(), nil
}

func (r *runner) outputBytes(desc string, placeholder []byte, name string, args ...string) ([]byte, error) {
	return r.captureBytes(desc, placeholder, false, name, args...)
}

func (r *runner) combinedOutputBytes(desc, name string, args ...string) ([]byte, error) {
	return r.captureBytes(desc, nil, true, name, args...)
}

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
