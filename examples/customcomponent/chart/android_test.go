package chart_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Run the actual factory on the JVM with deterministic view and JSON doubles.
// The separate extension check compiles against the real SDK and host.
func TestAndroidAdapter(t *testing.T) {
	for _, tool := range []string{"java", "javac"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("JDK unavailable")
		}
	}
	classes := t.TempDir()
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes, "TrailChartFactory.java", "testdata/ChartTest.java"}
	files, err := os.ReadFile("testdata/android-stubs.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, stub := range strings.Split(strings.ReplaceAll(string(files), "\r\n", "\n"), "\n--- ")[1:] {
		name, source, ok := strings.Cut(stub, "\n")
		if !ok || !filepath.IsLocal(name) {
			t.Fatalf("invalid stub %q", name)
		}
		path := filepath.Join(classes, name)
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if out, err := exec.CommandContext(t.Context(), "javac", args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), "java", "-ea", "-cp", classes, "ChartTest").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
