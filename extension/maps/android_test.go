package maps_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidRasterTileFetchPolicy(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	source, err := os.ReadFile("RasterMap.java")
	if err != nil {
		t.Fatal(err)
	}
	section := func(start, end string) string {
		t.Helper()
		_, after, found := strings.Cut(string(source), start)
		body, _, ended := strings.Cut(after, end)
		if !found || !ended {
			t.Fatalf("raster policy section missing: %s", start)
		}
		return start + body
	}
	constants := section("    private static final int TILE_SIZE", "    private static final int WORKERS")
	load := section("    private Bitmap load(", "    private final class TileCanvas")
	fixture, err := os.ReadFile(filepath.Join("testdata", "RasterTileTest.java"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "RasterTileTest.java")
	program := strings.Replace(string(fixture), "    // Production policy", constants+load, 1)
	if err := os.WriteFile(path, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(java, path).CombinedOutput(); err != nil {
		t.Fatalf("raster tile fixture: %v\n%s", err, output)
	}
}

func TestAndroidMapPresentation(t *testing.T) {
	t.Parallel()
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
