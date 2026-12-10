package maps_test

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAndroidMapPresentation(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-d", classes,
		"MapPresentation.java", "MapViewport.java", filepath.Join("testdata", "MapPresentationTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile map and doubles: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.maps.MapPresentationTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run map against doubles: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
