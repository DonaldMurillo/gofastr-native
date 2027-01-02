//gofastr:test-reads render/ios/

package medialibrary

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
)

func TestIOSMediaLibraryCompile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skipf("no iOS SDK: %v", err)
	}
	dir := t.TempDir()
	host := swiftcheck.SourcesFromGlob(t, filepath.Join("..", "..", "render", "ios", "*.swift"))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(host))
	mustErrf(t, err, "compile media library with UIKit")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, Definition().Manifest.IOS.Sources...); err != nil {
		t.Fatalf("compile media library with UIKit: %v", err)
	}
}
