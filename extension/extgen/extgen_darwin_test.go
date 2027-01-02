//gofastr:test-reads render/ios/

package extgen

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func rendererSwift(t *testing.T) []string {
	t.Helper()
	sources, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	mustErrIf(t, err != nil || len(sources) == 0, "renderer sources: %v", err)
	return sources
}

//gofastr:no-ci
func TestSkeletonsTypeCheckAgainstUIKitRenderer(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("NOT RUN: skeleton type check against the UIKit renderer (-short)")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("NOT RUN: skeleton type check (xcrun is not on PATH)")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skip("NOT RUN: skeleton type check (no iOS simulator SDK)")
	}
	dir := t.TempDir()
	var sources []string
	for _, path := range writeFiles(t, dir, generateFixture(t)) {
		if strings.HasSuffix(path, ".swift") {
			sources = append(sources, path)
		}
	}
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift"]}}`
	badge, err := Generate(Config{Dir: writePackage(t, "package badge\n\ntype Props struct {\n\tTitle string `json:\"title\"`\n}\n", "gofastr-native.extension.json", manifest), Languages: []Language{Swift}, Skeleton: true})
	mustErr(t, err)
	sources = append(sources, writeFiles(t, dir, badge)...)
	args := append([]string{"--sdk", "iphonesimulator", "swiftc", "-typecheck", "-parse-as-library", "-module-name", "GofastrHost",
		"-sdk", strings.TrimSpace(string(sdk)), "-target", "arm64-apple-ios16.0-simulator"}, rendererSwift(t)...)
	if output, err := exec.Command("xcrun", append(args, sources...)...).CombinedOutput(); err != nil {
		t.Fatalf("skeleton type check: %v\n%s", err, output)
	}
}
