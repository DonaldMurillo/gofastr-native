package medialibrary

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestIOSMediaLibraryCompile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("no iOS SDK: %v", err)
	}
	dir := t.TempDir()
	host, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	if err != nil || len(host) == 0 {
		t.Fatalf("locate UIKit renderer: %v", err)
	}
	args := []string{"--sdk", "iphoneos", "swiftc", "-parse-as-library", "-module-name", "MediaLibraryChecks",
		"-target", "arm64-apple-ios16.0", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache"), "-whole-module-optimization",
		"-emit-object", "-o", filepath.Join(dir, "checks.o")}
	args = append(args, host...)
	args = append(args, Definition().Manifest.IOS.Sources...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile media library with UIKit: %v\n%s", err, output)
	}
}

func TestIOSMediaLibraryPolicy(t *testing.T) {
	swift, err := exec.LookPath("swiftc")
	if err != nil || runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "policy")
	if output, err := exec.Command(swift, "MediaLibraryPolicy.swift", filepath.Join("testdata", "main.swift"), "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift media policy: %v\n%s", err, output)
	}
	pick := Request{Operation: PickMedia, Kind: Mixed, MaxItems: MaxItems, MaxItemBytes: MaxItemBytes, MaxTotalBytes: MaxTotalBytes}
	args := []string{dir}
	for _, req := range []Request{
		pick, {Operation: AccessStatus, Kind: Mixed}, {Operation: ListAlbums, Kind: Video, MaxAlbums: MaxAlbums},
		{Operation: BrowseAlbum, Kind: Photo, AlbumID: validAlbumID, Limit: 1},
		{Operation: BrowseAlbum, Kind: Mixed, AlbumID: validAlbumID, Limit: MaxPageSize, Offset: MaxOffset},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MaxThumbnailDimension, MaxBytes: MaxThumbnailBytes},
		{Operation: Release}, {Operation: Release, AssetID: validAssetID},
	} {
		op, err := Service(req)
		if err != nil {
			t.Fatal(err)
		}
		args = append(args, op.Payload)
	}
	output, err := exec.Command(binary, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run Swift media policy: %v\n%s", err, output)
	}
	op, _ := Service(pick)
	if err := Definition().AcceptService(*op, strings.TrimSpace(string(output))); err != nil {
		t.Fatalf("Swift picker result rejected: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "gofastr-medialibrary")); !os.IsNotExist(err) {
		t.Fatalf("snapshot directory survived cleanup: %v", err)
	}
}

// swiftBody returns the body of the one function whose header matches header,
// up to its closing brace at indent.
func swiftBody(t *testing.T, source, header, indent string) string {
	t.Helper()
	re := regexp.MustCompile(`(?s)` + header + `[^{]*\{\n(.*?)\n` + indent + `\}\n`)
	matches := re.FindAllStringSubmatch(source, -1)
	if len(matches) != 1 {
		t.Fatalf("want one function matching %q, found %d", header, len(matches))
	}
	return matches[0][1]
}

// ordered fails unless each part occurs once in text, in the given order.
func ordered(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	at := -1
	for _, part := range parts {
		if n := strings.Count(text, part); n != 1 {
			t.Fatalf("%s: want %q once, found %d", what, part, n)
		}
		i := strings.Index(text, part)
		if i < at {
			t.Fatalf("%s: %q is out of order", what, part)
		}
		at = i
	}
}

// The UIKit adapter must not drop the admitted-action context: pick-media is
// refused before the picker, and list-albums only where it would prompt.
// Runs on any OS; the Swift executable and UIKit compile need a toolchain.
func TestIOSMediaLibraryAdmittedActionGate(t *testing.T) {
	data, err := Definition().Assets.ReadFile("GofastrMediaLibrary.swift")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	policy, err := Definition().Assets.ReadFile("MediaLibraryPolicy.swift")
	if err != nil {
		t.Fatal(err)
	}

	direct := swiftBody(t, source, `static func perform\(payload: String, presenter: UIViewController\?,\s+respond:`, "    ")
	if strings.TrimSpace(direct) != "perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)" {
		t.Fatalf("perform without a context must forward as not admitted:\n%s", direct)
	}
	withContext := swiftBody(t, source,
		`static func perform\(payload: String, presenter: UIViewController\?, context: MobileServiceExtensionContext,\s+respond:`, "    ")
	ordered(t, "perform", withContext,
		"try? MediaLibraryRequest(payload)",
		"guard request.mayStart(admittedAction: context.admittedAction) else { respond(.cancelled); return }",
		"guard active == nil else",
		"UIApplication.shared.applicationState == .active",
		"MediaLibraryTask(request, context: context, respond: respond)",
		"task.start(presenter)")

	mayStart := swiftBody(t, string(policy), `func mayStart\(admittedAction: Bool\) -> Bool`, "    ")
	if want := "if case .pick = self { return admittedAction }\n        return true"; strings.TrimSpace(mayStart) != want {
		t.Fatalf("mayStart must refuse only pick-media without admission:\n%s", mayStart)
	}

	start := swiftBody(t, source, `func start\(_ presenter: UIViewController\?\)`, "    ")
	// Listing with access already granted needs no admitted action.
	ordered(t, "list-albums prompt", start,
		"case .albums:\n            if MediaLibraryAccess.current == .none {",
		`finish(.unsupported("Photo library access is not configured."))`,
		"guard context.canPresent else { finish(.cancelled); return }\n                PHPhotoLibrary.requestAuthorization(",
		"} else { readLibrary() }",
		"case .browse:")
	ordered(t, "pick-media picker", start,
		"case let .pick(kind, count, _, _):",
		"guard context.canPresent, let presenter,",
		"presenter.present(controller, animated: true)",
		"case let .release(id):")
	for _, call := range []string{"requestAuthorization(", ".present(", "PHPickerViewController(configuration",
		"context.admittedAction"} {
		if n := strings.Count(source, call); n != 1 {
			t.Fatalf("want one %s call behind the gate, found %d", call, n)
		}
	}
	if n := strings.Count(source, "context.canPresent"); n != 2 {
		t.Fatalf("want context.canPresent only before the prompt and the picker, found %d", n)
	}
}
