package ios

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	webhost "github.com/DonaldMurillo/gofastr-native/mobilehost/ios"
)

func TestWKWebViewServicesMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_UIKIT_DEVICE to an iOS Simulator ID")
	}
	runMountedUIKitTests(t, device, "YES", writeWebViewHost, "testdata/WebViewTests.swift", "testdata/WebView.plist")
}

func writeWebViewHost(t *testing.T, directory string) {
	t.Helper()
	swiftDirectorySources(t, directory, webhost.Sources)
	app := readSource(t, os.DirFS("../../cmd/gofastr-native/templates/ios"), "App.swift.tmpl")
	start := strings.Index(app, "final class GoWebViewController:")
	end := strings.Index(app, "final class GoSchemeHandler:")
	if start < 0 || end <= start {
		t.Fatal("missing iOS WebView controller or bridge")
	}
	controller, err := template.New("controller").Parse(app[start:end])
	if err != nil {
		t.Fatal(err)
	}
	var source strings.Builder
	source.WriteString("import UIKit\nimport WebKit\n")
	if err := controller.Execute(&source, map[string]any{"Prefix": "Fixture", "Scheme": "gofastr"}); err != nil {
		t.Fatal(err)
	}
	source.WriteString("\nlet webViewScripts = ###\"\"\"\n")
	for _, name := range []string{"components.js", "foreground.js", "services.js"} {
		source.WriteString(readSource(t, os.DirFS("../webview"), name))
		source.WriteString("\n")
	}
	source.WriteString("\"\"\"###\n")
	if err := os.WriteFile(filepath.Join(directory, "WebViewHost.swift"), []byte(source.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}
