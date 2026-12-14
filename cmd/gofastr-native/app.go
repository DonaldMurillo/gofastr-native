package main

import (
	"bytes"
	"embed"
	"encoding/xml"
	"errors"
	"fmt"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

//go:embed templates
var templates embed.FS

// The default WebView contract: gomobile binds the package named by --pkg,
// and the WebView hosts call exactly these functions on it, so any app
// that exports them (examples/notes/notesmobile is the reference) runs:
//
//	func Start(dataDir, origin string) error
//	func Stop() error
//	func Handle(method, url, headers string, body []byte) (*Response, error)
//	func Open(method, url, headers string, body []byte) (*Stream, error)
//	type Response struct{ Status int; Headers string; Body []byte }
//	type Stream  struct{ Status int; Headers string } // + Read(max int) ([]byte, error), Close() error
//
// The native renderer instead uses Start(dataDir), Stop(), Root(),
// Render(route, values), Dispatch(route, action, values), and Command(payload). See
// docs/native-presentation.md for the Go screen-authoring contract.

const (
	iosScheme          = "gofastr"
	iosOrigin          = "gofastr://app"
	androidHost        = "appassets.androidplatform.net"
	androidOrigin      = "https://" + androidHost
	minIOS             = "16.0" // NSLock.withLock, WKWebView.isInspectable checks
	minMacOS           = "14.0" // NSApplication.activate, unified toolbar items
	minSDK             = 24
	defaultCameraUsage = "Use the camera when you choose to take a photo."
)

// app is everything the templates and steps need to know about the app.
type app struct {
	PkgPath string // import path gomobile binds
	PkgName string // Go package name

	Prefix    string // Objective-C/Swift name prefix gomobile derives (Notesmobile)
	JavaPkg   string // Java package of the bindings (notesmobile)
	JavaClass string // Java class holding the package functions (Notesmobile)

	ID      string // bundle id / application id
	Name    string // what the home screen shows
	Exe     string // iOS bundle executable
	Version string
	Build   string

	VersionCode int
	MinOS       string
	MacMinOS    string // LSMinimumSystemVersion of a macOS build
	MinSDK      int
	TargetSDK   int

	Scheme                    string
	Origin                    string
	Host                      string
	HostTemplate              string
	Icon                      string // absolute path of a square PNG app icon (macOS)
	Renderer                  string
	CameraUsage               string
	MicrophoneUsage           string
	SpeechUsage               string
	URLScheme                 string
	AppLinkHosts              []string
	ReceiveShares             bool
	SecureStorage             bool
	NetworkStatus             bool
	BluetoothLE               bool
	AndroidNFC                bool
	AndroidSteps              bool
	Calendar                  bool
	CalendarUsage             string
	BiometricUsage            string
	Location                  bool
	LocationUsage             string
	Widgets                   bool
	SignInWithApple           bool
	Push                      bool
	AndroidGeofences          bool
	AndroidBackgroundLocation bool
	Contacts                  bool
	// PhotoLibraryUsage opts into the iOS library prompt for album browsing.
	PhotoLibraryUsage string
	// PushConfig is google-services.json and PushLibraries the directory
	// push-libraries filled; both set enables FCM push on Android.
	PushConfig             string
	PushLibraries          string
	LibraryPermissions     string // merged Android library manifest entries
	LibraryComponents      string
	LibraryQueries         string
	PlayBillingConfig      string
	PlayBillingLibs        string
	PlayBilling            playBillingConfig
	ARCoreAAR              string
	AndroidMapConfig       string
	HealthRationale        string
	AndroidDocumentScan    bool
	OAuthRedirect          androidOAuthRedirect
	AndroidPasskeysRPIDs   []string
	IOSPasskeysRPIDs       []string
	IOSLocalNetworkUsage   string
	IOSBonjourServices     []string
	IOSExtensionUsage      []iosPlistString // extension purpose strings; see mergeIOSExtensionPlist
	androidMapConfig       string
	healthRationaleJava    []byte
	ARCoreComponents       string
	AppGroup               string
	AndroidBackgroundAudio bool
	PictureInPicture       bool
	// BackgroundRefresh registers a BGAppRefreshTask on iOS, or a JobScheduler
	// service on Android, that calls the bound package's
	// BackgroundRefresh(timeoutMillis int64) error, cancelled by
	// CancelBackgroundRefresh().
	BackgroundRefresh     bool
	AndroidBackgroundJobs []androidJobDeclaration
	Extensions            []compiledExtension
	// NotificationAreaIcon enables the Windows host's shell icon.
	NotificationAreaIcon bool
	// WebViewFeatures are the browser features ("camera", "geolocation")
	// that WebView adapters in the app declare. Android WebView builds only.
	WebViewFeatures []string

	// Build profile (release.go). The defaults reproduce the debug,
	// simulator output every template rendered before profiles existed.
	Profile              string   // debug or release
	Debuggable           bool     // WebView inspection hooks compiled in
	DebugTrace           bool     // opt-in tracing in instrumented debug native apps
	ABIs                 []string // Android ABIs packaged
	IOSPlatform          string   // DTPlatformName: iphonesimulator or iphoneos
	IOSSupportedPlatform string   // CFBundleSupportedPlatforms: iPhoneSimulator or iPhoneOS
	IOSDevice            bool     // physical-device Info.plist keys
}

var (
	goIdent     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	appIDRe     = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)
	appNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,29}$`)
	versionRe   = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)
	urlSchemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
)

// javaReserved are the Java keywords an application id segment may not
// be: the id doubles as the generated Activity's Java package.
var javaReserved = map[string]bool{
	"abstract": true, "assert": true, "boolean": true, "break": true, "byte": true, "case": true,
	"catch": true, "char": true, "class": true, "const": true, "continue": true, "default": true,
	"do": true, "double": true, "else": true, "enum": true, "extends": true, "final": true,
	"finally": true, "float": true, "for": true, "goto": true, "if": true, "implements": true,
	"import": true, "instanceof": true, "int": true, "interface": true, "long": true, "native": true,
	"new": true, "package": true, "private": true, "protected": true, "public": true, "return": true,
	"short": true, "static": true, "strictfp": true, "super": true, "switch": true, "synchronized": true,
	"this": true, "throw": true, "throws": true, "transient": true, "try": true, "void": true,
	"volatile": true, "true": true, "false": true, "null": true,
}

// newApp validates the inputs that land in generated source and derives
// the names gomobile will generate. Every value that reaches a template
// is checked against a grammar here, so the templates never quote.
func newApp(pkgPath, pkgName, id, name, version string) (app, error) {
	if !goIdent.MatchString(pkgName) {
		return app{}, fmt.Errorf("package name %q: gomobile needs a lowercase Go identifier", pkgName)
	}
	if id == "" {
		id = "dev.gofastr." + pkgName
	}
	if !appIDRe.MatchString(id) {
		return app{}, fmt.Errorf("--id %q: want a reverse-DNS id such as dev.example.notes (letters, digits, _; dot-separated)", id)
	}
	for _, seg := range strings.Split(id, ".") {
		if javaReserved[seg] {
			return app{}, fmt.Errorf("--id %q: segment %q is a Java keyword, and the id is the Android Activity's package", id, seg)
		}
	}
	if name == "" {
		name = strings.ToUpper(pkgName[:1]) + pkgName[1:]
	}
	if !appNameRe.MatchString(name) {
		return app{}, fmt.Errorf("--name %q: 1-30 letters, digits, spaces, . _ -", name)
	}
	if version == "" {
		version = "0.1.0"
	}
	if !versionRe.MatchString(version) {
		return app{}, fmt.Errorf("--version %q: want N, N.N or N.N.N", version)
	}
	prefix := strings.ToUpper(pkgName[:1]) + pkgName[1:]
	return app{
		PkgPath:     pkgPath,
		PkgName:     pkgName,
		Prefix:      prefix,
		JavaPkg:     pkgName,
		JavaClass:   prefix,
		ID:          id,
		Name:        name,
		Exe:         prefix,
		Version:     version,
		Build:       "1",
		VersionCode: 1,
		MinOS:       minIOS,
		MacMinOS:    minMacOS,
		MinSDK:      minSDK,
		TargetSDK:   minSDK,
		CameraUsage: defaultCameraUsage,

		Profile:              profileDebug,
		Debuggable:           true,
		ABIs:                 debugOptions().abis,
		IOSPlatform:          "iphonesimulator",
		IOSSupportedPlatform: "iPhoneSimulator",
	}, nil
}

func validateUsage(flag, value, empty string) error {
	if !uitext.Plain(value, 512) {
		return fmt.Errorf("--%s must be at most 512 UTF-8 bytes with no control characters; empty %s", flag, empty)
	}
	return nil
}

func validateURLScheme(value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 64 || !urlSchemeRe.MatchString(value) {
		return errors.New("--url-scheme must be 1-64 lowercase URI-scheme characters, starting with a letter")
	}
	switch value {
	case "http", "https", "file", "data", "javascript", "about", "blob", iosScheme:
		return errors.New("--url-scheme must be an application-specific scheme, not a web, file, or internal scheme")
	}
	return nil
}

func (a app) forIOS() app {
	a.Scheme, a.Origin, a.Host = iosScheme, iosOrigin, "app"
	return a
}

func (a app) forAndroid(targetSDK int) app {
	a.Scheme, a.Origin, a.Host = "https", androidOrigin, androidHost
	if targetSDK > a.MinSDK {
		a.TargetSDK = targetSDK
	}
	return a
}

// render fills one embedded template.
func render(path string, a app) ([]byte, error) {
	var src []byte
	var err error
	if a.HostTemplate != "" && (path == "templates/ios/App.swift.tmpl" || path == "templates/android/MainActivity.java.tmpl") {
		src, err = os.ReadFile(a.HostTemplate)
	} else if a.Renderer == "native" && path == "templates/ios/App.swift.tmpl" {
		src, err = templates.ReadFile("templates/ios/NativeApp.swift.tmpl")
	} else if a.Renderer == "native" && path == "templates/android/MainActivity.java.tmpl" {
		src, err = templates.ReadFile("templates/android/NativeActivity.java.tmpl")
	} else {
		src, err = templates.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	t, err := template.New(filepath.Base(path)).Option("missingkey=error").Funcs(template.FuncMap{
		"javaClass": extension.JavaClass,
		"xml": func(s string) (string, error) {
			var b bytes.Buffer
			if err := xml.EscapeText(&b, []byte(s)); err != nil {
				return "", err
			}
			return b.String(), nil
		},
	}).Parse(string(src))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := t.Execute(&out, a); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// writeRendered renders a template to dst, creating its directory.
func writeRendered(tmpl, dst string, a app) error {
	b, err := render(tmpl, a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return writeOwnerOnly(dst, b)
}

// writeOwnerOnly writes b to path as 0600 even when path already exists
// with a wider mode (os.WriteFile's mode applies only at create).
// It copies gofastr's internal/fileperm.WriteOwnerOnly, which a module
// outside github.com/DonaldMurillo/gofastr cannot import.
func writeOwnerOnly(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// resolvePkg asks the go tool which package --pkg names, so a relative
// directory and an import path both work.
func resolvePkg(r *runner, pkg string) (path, name string, err error) {
	// Resolved even in a dry run: it is read-only and the plan needs the
	// real names.
	dry := r.dryRun
	r.dryRun = false
	defer func() { r.dryRun = dry }()
	out, err := r.output("resolve the bind package", "", "go", "list", "-f", "{{.ImportPath}} {{.Name}}", pkg)
	if err != nil {
		return "", "", err
	}
	path, name, ok := strings.Cut(out, " ")
	if !ok || strings.Contains(out, "\n") {
		return "", "", fmt.Errorf("--pkg %q must name exactly one package (go list said %q)", pkg, out)
	}
	return path, name, nil
}

// bindExports are the functions each renderer's generated host calls.
var bindExports = map[string][]string{
	"webview": {"Start", "Stop", "Handle", "Open", "Bridge"},
	"native":  {"Start", "Stop", "Root", "Render", "Dispatch"},
	// The Windows host opens every screen through the command protocol.
	"win32": {"Start", "Stop", "Root", "Command"},
	// So do the GPU window's and the GTK host's.
	"gpu": {"Start", "Stop", "Root", "Command"},
	"gtk": {"Start", "Stop", "Root", "Command"},
}

// checkBindExports reports, before any build step, a bind package that lacks
// the functions the selected renderer's host calls, instead of letting javac
// or swiftc fail on the generated host. A custom host template is the
// caller's contract and is not checked.
// It lists the package for the target platform with cgo, as the bind does, and
// fails open: anything it cannot read lets the build continue.
func checkBindExports(r *runner, pkg, renderer, hostTemplate, goos string) error {
	if hostTemplate != "" || bindExports[renderer] == nil {
		return nil
	}
	dry := r.dryRun
	r.dryRun = false
	defer func() { r.dryRun = dry }()
	quiet := *r
	quiet.out = io.Discard
	quiet.env = append(append([]string(nil), r.env...), "GOOS="+goos, "GOARCH=arm64", "CGO_ENABLED=1")
	out, err := quiet.output("list the bind package's files", "", "go", "list", "-f", "{{.Dir}}\t{{join .GoFiles \"\\t\"}}\t{{join .CgoFiles \"\\t\"}}", pkg)
	r.step = quiet.step
	if err != nil {
		return nil // resolvePkg already reported a broken package
	}
	fields := strings.Split(out, "\t")
	exported := map[string]bool{}
	for _, name := range fields[1:] {
		if name == "" {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(fields[0], name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		for _, declaration := range file.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok && function.Recv == nil && function.Name.IsExported() {
				exported[function.Name.Name] = true
			}
		}
	}
	var missing []string
	for _, name := range bindExports[renderer] {
		if !exported[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	other := map[string]string{"webview": "native", "native": "webview"}[renderer]
	hasOther := other != ""
	for _, name := range bindExports[other] {
		hasOther = hasOther && exported[name]
	}
	message := fmt.Sprintf("--pkg %s does not export %s, which the %s renderer's host calls", pkg, strings.Join(missing, ", "), renderer)
	if hasOther {
		return fmt.Errorf("%s. It exports the %s renderer's API (%s): pass --renderer %s", message, other, strings.Join(bindExports[other], ", "), other)
	}
	return fmt.Errorf("%s. See the --pkg description in gofastr-native help", message)
}

// bootstrapGomobile builds the gomobile and gobind the module pins (the
// go.mod tool directive) into bin and puts bin first on PATH, so nothing
// is installed globally and every run uses the same version.
func bootstrapGomobile(r *runner, bin string) error {
	if err := r.do("create the tools directory", func() error { return os.MkdirAll(bin, 0o700) }); err != nil {
		return err
	}
	for _, tool := range []string{"gomobile", "gobind"} {
		if err := r.run("build "+tool+" at the version go.mod pins", "go", "build", "-o", filepath.Join(bin, executableName(tool)), "golang.org/x/mobile/cmd/"+tool); err != nil {
			return fmt.Errorf("%w\n    (the module running gofastr-native must require golang.org/x/mobile: go get -tool golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind)", err)
		}
	}
	r.env = append(r.env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return nil
}

var errUsage = errors.New("usage")
