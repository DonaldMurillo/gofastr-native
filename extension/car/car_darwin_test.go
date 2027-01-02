package car_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/car"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSCarCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	def := car.Definition()
	catalog := filepath.Join(dir, "CarCatalog.swift")
	mustErr(t, os.WriteFile(catalog, []byte("import CarPlay\n"+
		"import UIKit\n\n"+
		"@MainActor\n"+
		"func installCar(controller: CPInterfaceController) {\n"+
		"    MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self])\n"+
		"    let delegate = GofastrCarPlaySceneDelegate()\n"+
		"    _ = delegate\n"+
		"    GofastrCar.installGridImageProvider { _, _ in nil }\n"+
		"    GofastrCar.didConnect(interfaceController: controller)\n"+
		"    GofastrCar.sceneWillEnterForeground()\n"+
		"    GofastrCar.sceneDidEnterBackground()\n"+
		"    GofastrCar.didDisconnect(interfaceController: controller)\n"+
		"    GofastrCar.teardown()\n"+
		"}\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile CarPlay adapter with UIKit host")
	extras := append([]string{catalog}, def.Manifest.IOS.Sources...)
	_, output, err := pre.CompileExtrasOutput(t.Context(), dir, true, nil, extras...)
	mustErrf(t, err, "compile CarPlay adapter with UIKit host")
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, src := range def.Manifest.IOS.Sources {
			mustErrIf(t, strings.Contains(line, src+":"), "unexpected compiler warning in %s:\n%s", src, line)
		}
	}
}
