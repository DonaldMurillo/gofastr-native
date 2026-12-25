package health_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
)

func TestAndroidHealthConnectPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	compile := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"HealthConnectPolicy.java", filepath.Join("testdata", "HealthConnectPolicyTest.java"),
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile HealthConnectPolicy and fixture: %v\n%s", err, output)
	}
	run := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.HealthConnectPolicyTest")...)
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run HealthConnectPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
	for _, name := range []string{"write-pause", "sample-window", "weight-write", "heart-rate-write"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.HealthConnectPolicyTest", name)...)
			if output, err := run.CombinedOutput(); err != nil {
				t.Fatalf("run HealthConnectPolicyTest: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidHealthConnectRecordMappingsJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	source, err := os.ReadFile("GofastrHealth.java")
	if err != nil {
		t.Fatal(err)
	}
	const first = "private static HealthConnectManager manager("
	_, methods, found := strings.Cut(string(source), first)
	if !found {
		t.Fatal("Health Connect read dispatch methods missing")
	}
	methods, _, found = strings.Cut(methods, "static void writeRecord(")
	if !found {
		t.Fatal("Health Connect record conversion method boundary missing")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "HealthConnectRecordMappingsTest.java"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "HealthConnectRecordMappingsTest.java")
	program := strings.Replace(string(fixture), "/* adapter methods */", first+methods, 1)
	if err := os.WriteFile(path, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", dir, "HealthConnectPolicy.java", path).CombinedOutput(); err != nil {
		t.Fatalf("compile Health Connect record mappings: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, javacheck.JavaArgs("-cp", dir, "dev.gofastr.nativeui.HealthConnectRecordMappingsTest")...).CombinedOutput(); err != nil {
		t.Fatalf("run Health Connect record mappings: %v\n%s", err, output)
	}
	for _, name := range []string{"later-page", "end-of-results", "page-limit", "continuation-error"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if output, err := exec.Command(java, javacheck.JavaArgs("-cp", dir, "dev.gofastr.nativeui.HealthConnectRecordMappingsTest", name)...).CombinedOutput(); err != nil {
				t.Fatalf("run Health Connect read dispatch: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidHealthConnectCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 34)
	pre.CompileExtras(t.Context(), t, []string{"-nowarn"}, "HealthConnectPolicy.java", "GofastrHealth.java")
	t.Logf("GofastrHealth.java + HealthConnectPolicy.java compiled against Android SDK API %d", pre.API)
}
