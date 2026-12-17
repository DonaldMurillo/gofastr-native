package health_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/health"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSHealthManifest(t *testing.T) {
	def := health.Definition()
	ios := def.Manifest.IOS
	if ios.Factory != "GofastrHealth" || !slices.Equal(ios.Sources, []string{"GofastrHealth.swift"}) {
		t.Fatalf("unexpected health adapter: %+v", ios)
	}
	source, err := def.Assets.ReadFile(ios.Sources[0])
	if err != nil || len(source) == 0 {
		t.Fatalf("embedded HealthKit adapter: %d bytes, %v", len(source), err)
	}
}

func healthSwiftSources(t *testing.T, dir string, host []string) []string {
	t.Helper()
	var paths []string
	copySource := func(assets fs.ReadFileFS, name string) {
		data, err := assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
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
	if runtime.GOOS != "darwin" {
		t.Skip("HealthKit compilation requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	host, err := fs.Glob(renderios.Sources, "*.swift")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--sdk", "iphoneos", "swiftc", "-parse-as-library", "-whole-module-optimization", "-emit-object",
		"-module-name", "HealthChecks", "-o", filepath.Join(dir, "HealthChecks.o"),
		"-target", "arm64-apple-ios16.0", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache")}
	args = append(args, healthSwiftSources(t, dir, host)...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile HealthKit adapter with UIKit: %v\n%s", err, output)
	}
}

func TestIOSHealthPolicy(t *testing.T) {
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
	if err != nil {
		t.Fatalf("run HealthKit policy: %v\n%s", err, output)
	}
	samples := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(samples) != 2 {
		t.Fatalf("expected heart rate and sleep results, got %s", output)
	}
	check := func(raw string, kind health.RecordType, start, end string, value float64) {
		t.Helper()
		req := health.Request{Operation: health.Read, Type: kind, MaxRecords: 1, StartTime: start, EndTime: end}
		result, err := health.DecodeResultFor(req, raw)
		if err != nil || len(result.Records) != 1 || result.Records[0].Value != value {
			t.Fatalf("Swift %s sample: %+v, %v", kind, result, err)
		}
	}
	check(samples[0], health.HeartRate, "2026-01-01T00:00:00.100Z", "2026-01-01T00:00:01.100Z", 71.5)
	check(samples[1], health.Sleep, "2026-01-01T07:45:00.100Z", "2026-01-01T08:00:00.100Z", 15)
}

// The HealthKit adapter must not drop the admitted-action context: authorize
// prompts only from an admitted action, and status and read never prompt.
// Runs on any OS; the UIKit compile needs Xcode.
func TestIOSHealthAdmittedActionGate(t *testing.T) {
	data, err := health.Definition().Assets.ReadFile("GofastrHealth.swift")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	body := func(header string) string {
		t.Helper()
		re := regexp.MustCompile(`(?s)` + header + `[^{]*\{\n(.*?)\n    \}\n`)
		matches := re.FindAllStringSubmatch(source, -1)
		if len(matches) != 1 {
			t.Fatalf("want one function matching %q, found %d", header, len(matches))
		}
		return matches[0][1]
	}
	direct := body(`static func perform\(payload: String, presenter: UIViewController\?, respond:`)
	if strings.TrimSpace(direct) != "perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)" {
		t.Fatalf("perform without a context must forward as not admitted:\n%s", direct)
	}
	withContext := body(`static func perform\(payload: String, presenter: UIViewController\?, context: MobileServiceExtensionContext,\s+respond:`)
	at := -1
	for _, part := range []string{
		"case .permissions(let operation, let scopes):",
		`guard operation == "authorize", !types.isEmpty else { pending.finish(result); return }`,
		"guard context.canPresent,\n                  presenter?.viewIfLoaded?.window?.windowScene?.activationState == .foregroundActive else {\n                pending.finish(.cancelled)",
		"store.requestAuthorization(",
		"case .read(let read):",
	} {
		if n := strings.Count(withContext, part); n != 1 {
			t.Fatalf("authorize gate: want %q once, found %d", part, n)
		}
		i := strings.Index(withContext, part)
		if i < at {
			t.Fatalf("authorize gate: %q is out of order", part)
		}
		at = i
	}
	for call, want := range map[string]int{"requestAuthorization(": 1, "context.canPresent": 1, "context.admittedAction": 0} {
		if n := strings.Count(source, call); n != want {
			t.Fatalf("want %d %s, found %d", want, call, n)
		}
	}
}
