package ios

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TestPDFPreviewUIKitMounted exercises the renderer in an explicitly selected simulator.
func TestPDFPreviewUIKitMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_PDF_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_PDF_UIKIT_DEVICE to an iOS Simulator ID")
	}
	runMountedUIKitTests(t, device, "NO", writePDFUIKitRouteFixture, "testdata/PDFUIKitTests.swift", "../../extension/media/GofastrMedia.swift")
}

func TestNavigationAndSheetsUIKitMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_UIKIT_DEVICE to an iOS Simulator ID")
	}
	t.Run("compact", func(t *testing.T) {
		runMountedUIKitTests(t, device, "NO", nil, "testdata/NavigationAndSheetsTests.swift")
	})
	t.Run("standard", func(t *testing.T) {
		runMountedUIKitTests(t, device, "YES", nil, "testdata/NavigationAndSheetsTests.swift")
	})
}

func runMountedUIKitTests(t *testing.T, device, launchScreen string, prepare func(*testing.T, string), files ...string) {
	t.Helper()
	requireSwift(t)
	directory := t.TempDir()
	sources := filepath.Join(directory, "Sources")
	project := filepath.Join(directory, "PDFUIKit.xcodeproj")
	host := filepath.Join(directory, "Host")
	for _, path := range []string{sources, project, host} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	swiftDirectorySources(t, sources, Sources)
	if prepare != nil {
		prepare(t, sources)
	}
	var settings []string
	for _, path := range files {
		if filepath.Ext(path) == ".plist" {
			absolute, err := filepath.Abs(path)
			if err != nil {
				t.Fatal(err)
			}
			settings = append(settings, "INFOPLIST_FILE="+absolute)
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sources, filepath.Base(path)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hostSource, err := os.ReadFile("testdata/PDFUIKitHost.swift")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host, "PDFUIKitHost.swift"), hostSource, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "project.pbxproj"), []byte(pdfUIKitProject), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"test", "-project", project, "-scheme", "PDFUIKit",
		"-destination", "platform=iOS Simulator,id=" + device, "-derivedDataPath", filepath.Join(directory, "build"),
		"-parallel-testing-enabled", "NO", "-collect-test-diagnostics", "never", "CODE_SIGNING_ALLOWED=NO",
		"INFOPLIST_KEY_UILaunchScreen_Generation=" + launchScreen}
	output, err := exec.Command("xcodebuild", append(args, settings...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("mounted UIKit tests: %v\n%s", err, output)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.HasPrefix(line, "Test Case ") && strings.Contains(line, " passed ") {
			t.Log(line)
		}
	}
}

func writePDFUIKitRouteFixture(t *testing.T, directory string) {
	t.Helper()
	const route = "/requires-drafts"
	app, err := nativeui.New(route, nativeui.Route{Path: route, Screen: func(_ context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Drafts", Text: "Draft recovery.", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityDrafts}}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := runtime.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityDrafts:     nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityHaptics:    nativeui.SupportFallback,
		},
	}})
	if hello.Error != nil || hello.Contract == nil || hello.Contract.Capabilities[nativeui.CapabilityDrafts] != nativeui.SupportUnavailable {
		t.Fatalf("hello without a draft store: %+v", hello)
	}
	opened := runtime.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: route})
	if opened.Error == nil || opened.Error.Code != "unsupported" {
		t.Fatalf("open route requiring drafts without a draft store: %+v", opened)
	}
	reply, err := json.Marshal(hello)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := app.RenderJSON(t.Context(), route, "{}")
	if err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf(`enum PDFUIKitRouteFixture {
    static let hello = #"%s"#
    static let draftRoute = #"%s"#
}
`, reply, rendered)
	if err := os.WriteFile(filepath.Join(directory, "PDFUIKitRouteFixture.swift"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}

const pdfUIKitProject = `// !$*UTF8*$!
{
 archiveVersion = 1; objectVersion = 77; objects = {
  A00000000000000000000001 = {isa = PBXProject; buildConfigurationList = A00000000000000000000002; mainGroup = A00000000000000000000003; targets = (A00000000000000000000004,A00000000000000000000011,); };
  A00000000000000000000002 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000005,); defaultConfigurationName = Debug; };
  A00000000000000000000003 = {isa = PBXGroup; children = (A00000000000000000000006,A00000000000000000000007,A00000000000000000000012,A00000000000000000000013,); sourceTree = "<group>"; };
  A00000000000000000000004 = {isa = PBXNativeTarget; name = PDFUIKit; productName = PDFUIKit; productReference = A00000000000000000000007; productType = "com.apple.product-type.bundle.unit-test"; buildConfigurationList = A00000000000000000000008; buildPhases = (A00000000000000000000009,); dependencies = (A00000000000000000000017,); fileSystemSynchronizedGroups = (A00000000000000000000006,); };
  A00000000000000000000005 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {SDKROOT = iphonesimulator; IPHONEOS_DEPLOYMENT_TARGET = 17.0; ALWAYS_SEARCH_USER_PATHS = NO; }; };
  A00000000000000000000006 = {isa = PBXFileSystemSynchronizedRootGroup; path = Sources; sourceTree = "<group>"; };
  A00000000000000000000007 = {isa = PBXFileReference; path = PDFUIKit.xctest; sourceTree = BUILT_PRODUCTS_DIR; explicitFileType = wrapper.cfbundle; };
  A00000000000000000000008 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000010,); defaultConfigurationName = Debug; };
  A00000000000000000000009 = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (); runOnlyForDeploymentPostprocessing = 0; };
  A00000000000000000000010 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {TEST_HOST = "$(BUILT_PRODUCTS_DIR)/PDFUIKitHost.app/PDFUIKitHost"; BUNDLE_LOADER = "$(TEST_HOST)"; PRODUCT_BUNDLE_IDENTIFIER = dev.gofastr.pdfuikittests; PRODUCT_NAME = "$(TARGET_NAME)"; GENERATE_INFOPLIST_FILE = YES; SWIFT_VERSION = 5.0; TARGETED_DEVICE_FAMILY = "1,2"; }; };
  A00000000000000000000011 = {isa = PBXNativeTarget; name = PDFUIKitHost; productName = PDFUIKitHost; productReference = A00000000000000000000013; productType = "com.apple.product-type.application"; buildConfigurationList = A00000000000000000000014; buildPhases = (A00000000000000000000015,); fileSystemSynchronizedGroups = (A00000000000000000000012,); };
  A00000000000000000000012 = {isa = PBXFileSystemSynchronizedRootGroup; path = Host; sourceTree = "<group>"; };
  A00000000000000000000013 = {isa = PBXFileReference; path = PDFUIKitHost.app; sourceTree = BUILT_PRODUCTS_DIR; explicitFileType = wrapper.application; };
  A00000000000000000000014 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000016,); defaultConfigurationName = Debug; };
  A00000000000000000000015 = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (); runOnlyForDeploymentPostprocessing = 0; };
  A00000000000000000000016 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = dev.gofastr.pdfuikit; PRODUCT_NAME = "$(TARGET_NAME)"; GENERATE_INFOPLIST_FILE = YES; INFOPLIST_KEY_UIApplicationSceneManifest_Generation = YES; SWIFT_VERSION = 5.0; TARGETED_DEVICE_FAMILY = "1,2"; }; };
  A00000000000000000000017 = {isa = PBXTargetDependency; target = A00000000000000000000011; targetProxy = A00000000000000000000018; };
  A00000000000000000000018 = {isa = PBXContainerItemProxy; containerPortal = A00000000000000000000001; proxyType = 1; remoteGlobalIDString = A00000000000000000000011; remoteInfo = PDFUIKitHost; };
 };
 rootObject = A00000000000000000000001;
}
`
