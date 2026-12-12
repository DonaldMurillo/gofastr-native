package ios

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPDFPreviewUIKitMounted exercises the renderer in an explicitly selected simulator.
func TestPDFPreviewUIKitMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_PDF_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_PDF_UIKIT_DEVICE to an iOS Simulator ID")
	}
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
	for _, path := range []string{"testdata/PDFUIKitTests.swift", "../../extension/media/GofastrMedia.swift"} {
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
	output, err := exec.Command("xcodebuild", "test", "-project", project, "-scheme", "PDFUIKit",
		"-destination", "platform=iOS Simulator,id="+device, "-derivedDataPath", filepath.Join(directory, "build"),
		"-parallel-testing-enabled", "NO", "-collect-test-diagnostics", "never", "CODE_SIGNING_ALLOWED=NO").CombinedOutput()
	if err != nil {
		t.Fatalf("mounted UIKit PDF tests: %v\n%s", err, output)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.HasPrefix(line, "Test Case ") && strings.Contains(line, " passed ") {
			t.Log(line)
		}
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
