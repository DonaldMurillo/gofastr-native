package android

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpeechProviderPolicy(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"javac", "java"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("missing %s", tool)
		}
	}
	dir := t.TempDir()
	source, err := Sources.ReadFile("Speech.java")
	if err != nil {
		t.Fatal(err)
	}
	var fixture strings.Builder
	for line := range strings.Lines(string(source)) {
		if !strings.HasPrefix(line, "import android.") && !strings.HasPrefix(line, "import org.json.") {
			fixture.WriteString(line)
		}
	}
	path := filepath.Join(dir, "Speech.java")
	if err := os.WriteFile(path, []byte(fixture.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("javac", "--release", "11", "-encoding", "UTF-8", "-d", dir, path, filepath.Join("testdata", "SpeechChecks.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile speech checks: %v\n%s", err, output)
	}
	if output, err := exec.Command("java", "-ea", "-cp", dir, "dev.gofastr.nativeui.SpeechChecks").CombinedOutput(); err != nil {
		t.Fatalf("speech policy: %v\n%s", err, output)
	}
}
