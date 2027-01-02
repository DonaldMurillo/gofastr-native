package health_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/health"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func healthSwiftSources(t *testing.T, dir string, host []string) []string {
	t.Helper()
	var paths []string
	copySource := func(assets fs.ReadFileFS, name string) {
		data, err := assets.ReadFile(name)
		mustErr(t, err)
		path := filepath.Join(dir, name)
		mustErr(t, os.WriteFile(path, data, 0600))
		paths = append(paths, path)
	}
	for _, name := range host {
		copySource(renderios.Sources, name)
	}
	def := health.Definition()
	for _, name := range def.Manifest.IOS.Sources {
		copySource(def.Assets, name)
	}
	return paths
}

func TestIOSHealthCompilesWithUIKit(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("HealthKit compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skipf("iOS SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	extras := healthSwiftSources(t, dir, nil)
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile HealthKit adapter with UIKit")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile HealthKit adapter with UIKit: %v", err)
	}
}

func TestIOSHealthPolicy(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler unavailable")
	}
	dir := t.TempDir()
	executable := filepath.Join(dir, "HealthPolicy")
	args := []string{"-parse-as-library", "-o", executable}
	args = append(args, healthSwiftSources(t, dir, []string{"GofastrServiceExtensions.swift"})...)
	args = append(args, filepath.Join("testdata", "HealthPolicy.swift"))
	if output, err := exec.Command(swiftc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile HealthKit policy: %v\n%s", err, output)
	}
	output, err := exec.Command(executable).CombinedOutput()
	mustErrIf(t, err != nil, "run HealthKit policy: %v\n%s", err, output)
	samples := strings.Split(strings.TrimSpace(string(output)), "\n")
	mustErrIf(t, len(samples) != 2, "expected heart rate and sleep results, got %s", output)
	check := func(raw string, kind health.RecordType, start, end string, value float64) {
		t.Helper()
		req := health.Request{Operation: health.Read, Type: kind, MaxRecords: 1, StartTime: start, EndTime: end}
		result, err := health.DecodeResultFor(req, raw)
		mustErrIf(t, err != nil || len(result.Records) != 1 || result.Records[0].Value != value, "Swift %s sample: %+v, %v", kind, result, err)
	}
	check(samples[0], health.HeartRate, "2026-01-01T00:00:00.100Z", "2026-01-01T00:00:01.100Z", 71.5)
	check(samples[1], health.Sleep, "2026-01-01T07:45:00.100Z", "2026-01-01T08:00:00.100Z", 15)
}
