// Package extension defines compiled, versioned mobile renderer extensions.
//
// A library ships one of three kinds of extension: a file acquisition
// (FileKind), a keyed rendering component (ComponentKind) or a device service
// with a typed request and result (ServiceKind). Its manifest declares the
// native adapter API it was written for in "api"; see APIVersion.
package extension

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

// ManifestName is the file every extension package embeds beside its Go code.
const ManifestName = "gofastr-native.extension.json"

// MaxPayload bounds a file or service operation's JSON payload.
const MaxPayload = 8192

// MaxComponentPayload bounds one component snapshot's JSON payload.
const MaxComponentPayload = 2 << 20

// MaxServiceResult bounds the JSON a service adapter returns to Go.
const MaxServiceResult = 64 << 10

// APIVersion is the native adapter API that this module's renderers
// implement: the Java ExtensionHost and factory interfaces, the Swift
// factory protocols and the WebView registration contract. A manifest names
// the version it was written for in "api".
const APIVersion = 2

// MinAPIVersion is the oldest adapter API this module still compiles.
// Libraries written for an older API must be updated before they build.
const MinAPIVersion = 2

// Kind selects which contract an extension implements.
type Kind string

const (
	FileKind      Kind = "file"
	ComponentKind Kind = "component"
	ServiceKind   Kind = "service"
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,79}/v[1-9][0-9]{0,2}$`)
var factoryPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,99}$`)
var bindPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}(/[a-z][a-z0-9_]{0,39}){0,3}$`)
var permissionPattern = regexp.MustCompile(`^android\.permission\.(?:health\.)?[A-Z][A-Z_]{0,63}$`)

// foregroundServiceTypes are the manifest types a library may declare.
var foregroundServiceTypes = map[string]bool{"camera": true, "location": true, "microphone": true, "dataSync": true, "mediaPlayback": true, "connectedDevice": true}

// FileOperation carries bounded JSON as a string so every renderer can decode it
// without introducing an untyped object tree into the shared wire contract.
type FileOperation struct {
	Name    string `json:"name"`
	Payload string `json:"payload"`
}

// ServiceOperation asks a service extension to do one bounded piece of
// device work. Payload is a JSON object of at most MaxPayload bytes; the
// adapter's result is a JSON object of at most MaxServiceResult bytes.
type ServiceOperation struct {
	Name    string `json:"name"`
	Payload string `json:"payload"`
}

// Manifest identifies library-owned adapters compiled into the application.
type Manifest struct {
	Name string `json:"name"`
	// API is the native adapter API the library's Swift, Java and
	// JavaScript were written for. It must be between MinAPIVersion and
	// APIVersion. An omitted value means API 1.
	API          int      `json:"api,omitempty"`
	Kind         Kind     `json:"kind,omitempty"`
	Capabilities []string `json:"capabilities"`
	// Replaces lists core capabilities, such as scanner/v1, that the library
	// intentionally serves in place of a renderer's built-in support. Every
	// entry must also appear in Capabilities.
	Replaces []string `json:"replaces,omitempty"`
	IOS      IOS      `json:"ios,omitzero"`
	Android  *Android `json:"android,omitempty"`
	WebView  WebView  `json:"webview,omitzero"`
}

// IOS names ordinary Swift sources and their compiled factory type. A zero IOS
// means the library has no UIKit adapter: iOS builds leave it out and the
// renderer reports its capabilities as missing.
type IOS struct {
	Factory string   `json:"factory"`
	Sources []string `json:"sources"`
	// Bind lists package-relative Go packages included in the native host's
	// gomobile framework. The host supplies binding closures to Swift adapters.
	Bind []string `json:"bind,omitempty"`
	// BonjourServices lists DNS-SD service types, such as _example._tcp, that
	// the adapter browses or advertises. iOS builds merge them into the
	// app's NSBonjourServices. At most MaxIOSBonjourServices.
	BonjourServices []string `json:"bonjourServices,omitempty"`
	// UsageDescriptions maps an Info.plist purpose key from IOSUsageKeys to
	// the text iOS shows when the adapter asks for that permission. iOS builds
	// add each key the app does not already supply, except camera and
	// microphone, which require app-supplied text. At most len(IOSUsageKeys)
	// entries of at most MaxIOSUsageBytes.
	UsageDescriptions map[string]string `json:"usageDescriptions,omitempty"`
	// Frameworks lists Apple system frameworks, such as CoreNFC or HealthKit,
	// that the adapter's Swift imports. iOS builds link each with -framework.
	// At most MaxIOSFrameworks.
	Frameworks []string `json:"frameworks,omitempty"`
	// WeakFrameworks lists Apple system frameworks that may be missing at run
	// time, such as one newer than the app's minimum iOS version. iOS builds
	// link each with -weak_framework; the adapter must check availability
	// before using it. At most MaxIOSFrameworks.
	WeakFrameworks []string `json:"weakFrameworks,omitempty"`
}

// MaxIOSFrameworks bounds IOS.Frameworks and IOS.WeakFrameworks.
const MaxIOSFrameworks = 16

// frameworkPattern matches an Apple framework name: an identifier that starts
// with a capital letter, such as CoreNFC or AuthenticationServices.
var frameworkPattern = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]{0,63}$`)

// ValidIOSFramework reports whether name can be an Apple system framework
// identifier passed to -framework: no paths, flags or spaces.
func ValidIOSFramework(name string) bool { return frameworkPattern.MatchString(name) }

// MaxIOSBonjourServices bounds IOS.BonjourServices.
const MaxIOSBonjourServices = 8

// MaxIOSUsageBytes bounds one IOS.UsageDescriptions value.
const MaxIOSUsageBytes = 256

// IOSUsageKeys are the Info.plist purpose keys an extension may declare in
// IOS.UsageDescriptions.
var IOSUsageKeys = []string{
	"NFCReaderUsageDescription",
	"NSAppleMusicUsageDescription",
	"NSBluetoothAlwaysUsageDescription",
	"NSBluetoothPeripheralUsageDescription",
	"NSCalendarsFullAccessUsageDescription",
	"NSCalendarsUsageDescription",
	"NSCalendarsWriteOnlyAccessUsageDescription",
	"NSCameraUsageDescription",
	"NSContactsUsageDescription",
	"NSFaceIDUsageDescription",
	"NSFallDetectionUsageDescription",
	"NSFinancialDataUsageDescription",
	"NSFocusStatusUsageDescription",
	"NSGKFriendListUsageDescription",
	"NSHealthClinicalHealthRecordsShareUsageDescription",
	"NSHealthShareUsageDescription",
	"NSHealthUpdateUsageDescription",
	"NSHomeKitUsageDescription",
	"NSIdentityUsageDescription",
	"NSLocalNetworkUsageDescription",
	"NSLocationAlwaysAndWhenInUseUsageDescription",
	"NSLocationWhenInUseUsageDescription",
	"NSMicrophoneUsageDescription",
	"NSMotionUsageDescription",
	"NSNearbyInteractionUsageDescription",
	"NSPhotoLibraryAddUsageDescription",
	"NSPhotoLibraryUsageDescription",
	"NSRemindersFullAccessUsageDescription",
	"NSRemindersUsageDescription",
	"NSSiriUsageDescription",
	"NSSpeechRecognitionUsageDescription",
	"NSUserTrackingUsageDescription",
	"NSVideoSubscriberAccountUsageDescription",
}

// bonjourPattern matches an RFC 6335 service name (1 to 15 letters, digits
// and single inner hyphens) with a _tcp or _udp protocol label.
var bonjourPattern = regexp.MustCompile(`^_[A-Za-z0-9](?:-?[A-Za-z0-9]){0,14}\._(?:tcp|udp)$`)

// ValidBonjourService reports whether service is a DNS-SD service type such
// as _example._tcp: an RFC 6335 name with at least one letter, then _tcp or
// _udp.
func ValidBonjourService(service string) bool {
	if !bonjourPattern.MatchString(service) {
		return false
	}
	name := service[1:strings.IndexByte(service, '.')]
	return len(name) <= 15 && strings.IndexFunc(name, func(r rune) bool { return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' }) >= 0
}

// ValidIOSUsageDescription reports whether text can be an Info.plist purpose
// string: non-blank UTF-8 of at most MaxIOSUsageBytes with no control
// characters, so it renders as one escaped XML string.
func ValidIOSUsageDescription(text string) bool {
	if strings.TrimSpace(text) == "" || len(text) > MaxIOSUsageBytes || !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) || r == '\uFFFE' || r == '\uFFFF' {
			return false
		}
	}
	return true
}

func (adapter IOS) validatePlist() error {
	if len(adapter.BonjourServices) > MaxIOSBonjourServices {
		return fmt.Errorf("extension: at most %d iOS Bonjour services", MaxIOSBonjourServices)
	}
	seen := map[string]bool{}
	for _, service := range adapter.BonjourServices {
		if !ValidBonjourService(service) || seen[strings.ToLower(service)] {
			return fmt.Errorf("extension: invalid or duplicate iOS Bonjour service %q; use _name._tcp or _name._udp", service)
		}
		seen[strings.ToLower(service)] = true
	}
	if len(adapter.UsageDescriptions) > len(IOSUsageKeys) {
		return errors.New("extension: too many iOS usage descriptions")
	}
	for key, text := range adapter.UsageDescriptions {
		if !slices.Contains(IOSUsageKeys, key) {
			return fmt.Errorf("extension: unsupported iOS usage description key %q; use an iOS purpose key listed in extension.IOSUsageKeys, such as NSContactsUsageDescription", key)
		}
		if !ValidIOSUsageDescription(text) {
			return fmt.Errorf("extension: iOS usage description %s must be 1 to %d bytes of text without control characters", key, MaxIOSUsageBytes)
		}
	}
	if len(adapter.Frameworks) > MaxIOSFrameworks || len(adapter.WeakFrameworks) > MaxIOSFrameworks {
		return fmt.Errorf("extension: at most %d iOS frameworks and %d weak frameworks", MaxIOSFrameworks, MaxIOSFrameworks)
	}
	frameworks := map[string]bool{}
	for _, name := range slices.Concat(adapter.Frameworks, adapter.WeakFrameworks) {
		if !ValidIOSFramework(name) || frameworks[name] {
			return fmt.Errorf("extension: invalid or duplicate iOS framework %q; use a system framework name such as CoreNFC, listed once in frameworks or weakFrameworks", name)
		}
		frameworks[name] = true
	}
	return nil
}

// Android names ordinary Java (.java) and Kotlin (.kt) sources compiled with
// the host, without Gradle. One library may mix both languages: Kotlin sees
// the library's Java and the renderer, and Java sees the compiled Kotlin.
//
// Factory is either a simple class name in package dev.gofastr.nativeui or a
// fully qualified class name in the library's own package, such as
// com.example.badge.BadgeFactory. It must have a public no-argument
// constructor.
//
// Bind lists package-relative Go packages that gomobile binds beside the app
// package, so library Java can call library Go without app-written glue.
// Permissions, Services, Queries and Features are merged into the generated
// AndroidManifest.xml.
type Android struct {
	Factory     string           `json:"factory"`
	Sources     []string         `json:"sources"`
	Bind        []string         `json:"bind,omitempty"`
	Permissions []string         `json:"permissions,omitempty"`
	Services    []AndroidService `json:"services,omitempty"`
	// Queries lists the other apps the adapter looks up on Android 11 and
	// later. An entry whose last segment is upper case, such as
	// android.intent.action.SEND, is an intent action and becomes
	// <intent><action/></intent>; any other entry, such as
	// com.example.wallet, is a package name and becomes <package/>. At most
	// MaxAndroidQueries.
	Queries []string `json:"queries,omitempty"`
	// Features lists hardware or software features for <uses-feature>, such
	// as android.hardware.nfc. At most MaxAndroidFeatures.
	Features []AndroidFeature `json:"features,omitempty"`
}

// AndroidFeature is one <uses-feature> entry. Required true hides the app
// from devices without the feature in app stores; false declares that the
// adapter uses it when present.
type AndroidFeature struct {
	Name     string `json:"name"`
	Required bool   `json:"required,omitempty"`
}

// MaxAndroidQueries bounds Android.Queries.
const MaxAndroidQueries = 16

// MaxAndroidFeatures bounds Android.Features.
const MaxAndroidFeatures = 16

var (
	androidPackagePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}(\.[a-z][a-z0-9_]{0,39}){1,7}$`)
	androidActionPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}(\.[a-z][a-z0-9_]{0,39}){1,7}\.[A-Z][A-Z0-9_]{0,63}$`)
	androidFeaturePattern = regexp.MustCompile(`^android\.(hardware|software)(\.[a-z][a-z0-9_]{0,39}){1,6}$`)
)

// AndroidQueryIsAction reports whether a valid Android.Queries entry is an
// intent action rather than a package name.
func AndroidQueryIsAction(query string) bool { return androidActionPattern.MatchString(query) }

// ValidAndroidQuery reports whether query is a package name or an intent
// action that Android.Queries accepts.
func ValidAndroidQuery(query string) bool {
	return androidPackagePattern.MatchString(query) || androidActionPattern.MatchString(query)
}

// ValidAndroidFeature reports whether name is a <uses-feature> name such as
// android.hardware.nfc or android.software.leanback.
func ValidAndroidFeature(name string) bool { return androidFeaturePattern.MatchString(name) }

// HasKotlin reports whether the adapter has Kotlin sources.
func (adapter Android) HasKotlin() bool {
	return slices.ContainsFunc(adapter.Sources, func(source string) bool { return strings.HasSuffix(source, ".kt") })
}

// AndroidService declares a library-owned android.app.Service. Class is a
// simple name in package dev.gofastr.nativeui or a qualified class in the
// library's own package. ForegroundServiceType uses the manifest's
// "camera|location" syntax and may be empty for a background-only service.
type AndroidService struct {
	Class                 string `json:"class"`
	ForegroundServiceType string `json:"foregroundServiceType,omitempty"`
}

// WebView names a bundled adapter, never a remote script URL. A zero WebView
// means the library has no WebView adapter.
//
// Permissions lists the browser features the adapter asks for: "camera" and
// "geolocation". The Android WebView shell declares the matching Android
// permissions and grants them to the app's own pages. Microphone access stays
// the app's choice through --microphone-usage.
type WebView struct {
	Script      string   `json:"script"`
	Permissions []string `json:"permissions,omitempty"`
}

// WebViewPermissions are the feature names WebView.Permissions accepts.
var WebViewPermissions = []string{"camera", "geolocation"}

// Definition binds typed request/result validation to bundled renderer assets.
// Each kind supplies its own callbacks and leaves the others nil:
//
//   - FileKind: Validate returns one of the manifest's capabilities for the
//     request, and Accept checks the returned document.
//   - ComponentKind: ValidateComponent checks a component snapshot.
//   - ServiceKind: ValidateService checks a request and AcceptService checks a
//     completed result. A service library that only replaces a core
//     capability (see Manifest.Replaces) and does not list its own name as a
//     capability leaves both nil.
//
// Callbacks must be bounded, safe for concurrent use and free of network or
// OS work; they may run while the runtime holds a session lock.
type Definition struct {
	Manifest               Manifest
	Assets                 fs.ReadFileFS
	Validate               func(FileOperation) (string, error)
	Accept                 func(FileOperation, files.Document) error
	ValidateComponent      func(Component) error
	ValidateService        func(ServiceOperation) error
	AcceptService          func(operation ServiceOperation, result string) error
	RequiresExplicitAction func(ServiceOperation) bool
}

// Decode rejects unknown fields and extra JSON values in a bounded payload.
func Decode(payload string, target any) error {
	return decode(payload, target, MaxPayload)
}

func decode(payload string, target any, maximum int) error {
	if len(payload) == 0 || len(payload) > maximum {
		return errors.New("extension: invalid payload size")
	}
	decoder := json.NewDecoder(strings.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("extension: trailing payload content")
	}
	return nil
}

// ParseManifest strictly decodes and validates a manifest.
func ParseManifest(content []byte) (Manifest, error) {
	var manifest Manifest
	if err := Decode(string(content), &manifest); err != nil {
		return manifest, err
	}
	return manifest, manifest.Validate()
}

// Validate checks names and package-relative asset paths, not OS permissions.
func (manifest Manifest) Validate() error {
	if manifest.Android != nil {
		if err := manifest.Android.validate(); err != nil {
			return err
		}
	}
	if api := manifest.APIVersion(); api < MinAPIVersion || api > APIVersion {
		return &APIError{Name: manifest.Name, API: api}
	}
	hasIOS, hasWebView := manifest.HasIOS(), manifest.HasWebView()
	if !hasIOS && !hasWebView && manifest.Android == nil {
		return errors.New("extension: declare at least one platform adapter")
	}
	if manifest.Kind != "" && manifest.Kind != FileKind && manifest.Kind != ComponentKind && manifest.Kind != ServiceKind {
		return fmt.Errorf("extension: unknown adapter kind %q; use file, component or service", manifest.Kind)
	}
	if manifest.Kind == ComponentKind && (len(manifest.Capabilities) != 1 || manifest.Capabilities[0] != manifest.Name) {
		return errors.New("extension: components must declare their namespaced rendering capability")
	}
	if len(manifest.Replaces) > 8 {
		return errors.New("extension: too many replaced capabilities")
	}
	for index, replaced := range manifest.Replaces {
		if !slices.Contains(manifest.Capabilities, replaced) || replaced == manifest.Name || slices.Contains(manifest.Replaces[:index], replaced) {
			return fmt.Errorf("extension: replaced capability %q must be listed once in capabilities and differ from the extension name", replaced)
		}
	}
	if manifest.Kind == ServiceKind {
		for _, capability := range manifest.Capabilities {
			if capability != manifest.Name && !slices.Contains(manifest.Replaces, capability) {
				return fmt.Errorf("extension: service capability %q must be the extension name or listed in replaces", capability)
			}
		}
	}
	if !namePattern.MatchString(manifest.Name) || len(manifest.Capabilities) == 0 || len(manifest.Capabilities) > 8 ||
		hasIOS && (!factoryPattern.MatchString(manifest.IOS.Factory) || len(manifest.IOS.Sources) == 0 || len(manifest.IOS.Sources) > 16) {
		return errors.New("extension: invalid manifest")
	}
	seen := map[string]bool{}
	for _, capability := range manifest.Capabilities {
		if !namePattern.MatchString(capability) || seen[capability] {
			return errors.New("extension: invalid or duplicate capability")
		}
		seen[capability] = true
	}
	seen = map[string]bool{}
	for _, source := range manifest.IOS.Sources {
		if !strings.HasSuffix(source, ".swift") {
			return errors.New("extension: iOS assets must be Swift sources")
		}
	}
	if err := validateBind("iOS", manifest.IOS.Bind); err != nil {
		return err
	}
	if err := manifest.IOS.validatePlist(); err != nil {
		return err
	}
	if hasWebView && !strings.HasSuffix(manifest.WebView.Script, ".js") {
		return errors.New("extension: WebView asset must be JavaScript")
	}
	if len(manifest.WebView.Permissions) > 0 && !hasWebView {
		return errors.New("extension: WebView permissions need a WebView adapter")
	}
	for _, permission := range manifest.WebView.Permissions {
		if !slices.Contains(WebViewPermissions, permission) || seen["webview:"+permission] {
			return fmt.Errorf("extension: unsupported or duplicate WebView permission %q", permission)
		}
		seen["webview:"+permission] = true
	}
	for _, source := range manifest.sharedAssets() {
		if !fs.ValidPath(source) || strings.Contains(source, "\\") || seen[source] ||
			!(strings.HasSuffix(source, ".swift") || source == manifest.WebView.Script && strings.HasSuffix(source, ".js")) {
			return errors.New("extension: invalid or duplicate asset path")
		}
		seen[source] = true
	}
	return nil
}

// ValidName reports whether name is a valid versioned extension identity,
// such as example.documents/v1.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// APIVersion reports the adapter API the manifest declares; zero means 1.
func (manifest Manifest) APIVersion() int {
	if manifest.API == 0 {
		return 1
	}
	return manifest.API
}

// APIError reports a library written for an adapter API this module does not
// compile.
type APIError struct {
	Name string
	API  int
}

func (err *APIError) Error() string {
	if err.API < MinAPIVersion {
		return fmt.Sprintf("extension: %s was written for adapter API %d; this gofastr-native compiles API %d to %d. Update the library (see docs/extension-api.md, \"Migrating\") or use an older gofastr-native", err.Name, err.API, MinAPIVersion, APIVersion)
	}
	return fmt.Sprintf("extension: %s needs adapter API %d; this gofastr-native compiles API %d to %d. Upgrade github.com/DonaldMurillo/gofastr-native", err.Name, err.API, MinAPIVersion, APIVersion)
}

// OffersService reports whether a service library takes its own requests,
// rather than only replacing a core capability.
func (manifest Manifest) OffersService() bool {
	return manifest.Kind == ServiceKind && slices.Contains(manifest.Capabilities, manifest.Name)
}

// HasIOS reports whether the library ships a UIKit adapter. Info.plist
// requirements count: they belong to an adapter, so declaring them without a
// factory and sources fails Validate.
func (manifest Manifest) HasIOS() bool {
	return manifest.IOS.Factory != "" || len(manifest.IOS.Sources) > 0 || len(manifest.IOS.Bind) > 0 ||
		len(manifest.IOS.BonjourServices) > 0 || len(manifest.IOS.UsageDescriptions) > 0 ||
		len(manifest.IOS.Frameworks) > 0 || len(manifest.IOS.WeakFrameworks) > 0
}

// HasWebView reports whether the library ships a WebView adapter.
func (manifest Manifest) HasWebView() bool { return manifest.WebView.Script != "" }

// sharedAssets lists the iOS and WebView asset paths the manifest declares.
func (manifest Manifest) sharedAssets() []string {
	assets := append([]string(nil), manifest.IOS.Sources...)
	if manifest.WebView.Script != "" {
		assets = append(assets, manifest.WebView.Script)
	}
	return assets
}

// javaClassPattern matches a qualified Java class in a library's own package.
var javaClassPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}(\.[a-z][a-z0-9_]{0,39}){1,7}\.[A-Z][A-Za-z0-9_]{0,99}$`)

// ValidJavaClass reports whether name is a simple class name (package
// dev.gofastr.nativeui) or a qualified class name in another package.
func ValidJavaClass(name string) bool {
	if factoryPattern.MatchString(name) {
		return true
	}
	if !javaClassPattern.MatchString(name) {
		return false
	}
	for _, reserved := range []string{"java.", "javax.", "android.", "androidx.", "kotlin.", "dalvik.", "dev.gofastr.nativeui."} {
		if strings.HasPrefix(name, reserved) {
			return false
		}
	}
	return true
}

// JavaClass returns the fully qualified name of a factory or service class.
func JavaClass(name string) string {
	if strings.Contains(name, ".") {
		return name
	}
	return "dev.gofastr.nativeui." + name
}

func (adapter *Android) validate() error {
	if !ValidJavaClass(adapter.Factory) || len(adapter.Sources) == 0 || len(adapter.Sources) > 16 ||
		len(adapter.Permissions) > 16 || len(adapter.Services) > 4 {
		return errors.New("extension: invalid Android adapter")
	}
	seen := map[string]bool{}
	for _, source := range adapter.Sources {
		if !fs.ValidPath(source) || strings.Contains(source, "\\") || !(strings.HasSuffix(source, ".java") || strings.HasSuffix(source, ".kt")) || seen[source] {
			return errors.New("extension: invalid Android source; use package-relative .java or .kt files, each listed once")
		}
		seen[source] = true
	}
	if err := validateBind("Android", adapter.Bind); err != nil {
		return err
	}
	for _, permission := range adapter.Permissions {
		if !permissionPattern.MatchString(permission) || seen[permission] {
			return errors.New("extension: invalid Android permission")
		}
		seen[permission] = true
	}
	for _, service := range adapter.Services {
		if !ValidJavaClass(service.Class) || seen["service:"+service.Class] {
			return errors.New("extension: invalid Android service")
		}
		seen["service:"+service.Class] = true
		if service.ForegroundServiceType == "" {
			continue
		}
		for _, kind := range strings.Split(service.ForegroundServiceType, "|") {
			if !foregroundServiceTypes[kind] {
				return fmt.Errorf("extension: unsupported foreground service type %q", kind)
			}
		}
	}
	if len(adapter.Queries) > MaxAndroidQueries || len(adapter.Features) > MaxAndroidFeatures {
		return fmt.Errorf("extension: at most %d Android queries and %d features", MaxAndroidQueries, MaxAndroidFeatures)
	}
	for _, query := range adapter.Queries {
		if !ValidAndroidQuery(query) || seen["query:"+query] {
			return fmt.Errorf("extension: invalid or duplicate Android query %q; use a package name such as com.example.app or an intent action such as android.intent.action.SEND", query)
		}
		seen["query:"+query] = true
	}
	for _, feature := range adapter.Features {
		if !ValidAndroidFeature(feature.Name) || seen["feature:"+feature.Name] {
			return fmt.Errorf("extension: invalid or duplicate Android feature %q; use a name such as android.hardware.nfc", feature.Name)
		}
		seen["feature:"+feature.Name] = true
	}
	return nil
}

func validateBind(platform string, packages []string) error {
	if len(packages) > 4 {
		return fmt.Errorf("extension: too many %s bind packages", platform)
	}
	seen := map[string]bool{}
	for _, path := range packages {
		if !bindPattern.MatchString(path) || seen[path] {
			return fmt.Errorf("extension: invalid %s bind package", platform)
		}
		seen[path] = true
	}
	return nil
}

// complete reports whether definition supplies exactly its kind's callbacks.
func complete(definition Definition) bool {
	file := definition.Validate != nil && definition.Accept != nil
	noFile := definition.Validate == nil && definition.Accept == nil
	service := definition.ValidateService != nil && definition.AcceptService != nil
	noService := definition.ValidateService == nil && definition.AcceptService == nil
	noExplicitAction := definition.RequiresExplicitAction == nil
	switch definition.Manifest.Kind {
	case ComponentKind:
		return definition.ValidateComponent != nil && noFile && noService && noExplicitAction
	case ServiceKind:
		return definition.ValidateComponent == nil && noFile && (service && definition.Manifest.OffersService() || noService && noExplicitAction && !definition.Manifest.OffersService())
	default:
		return file && definition.ValidateComponent == nil && noService && noExplicitAction
	}
}

// Registry is an immutable per-application allowlist, not a global plugin loader.
type Registry struct {
	definitions map[string]Definition
	ordered     []Definition
}

func New(definitions ...Definition) (*Registry, error) {
	if len(definitions) > 16 {
		return nil, errors.New("extension: too many compiled definitions")
	}
	registry := &Registry{definitions: map[string]Definition{}}
	capabilities := map[string]bool{}
	for _, definition := range definitions {
		manifest := definition.Manifest
		if err := manifest.Validate(); err != nil {
			return nil, err
		}
		if _, duplicate := registry.definitions[manifest.Name]; duplicate {
			return nil, fmt.Errorf("extension: %s is registered twice", manifest.Name)
		}
		if definition.Assets == nil {
			return nil, fmt.Errorf("extension: %s has no embedded assets", manifest.Name)
		}
		if !complete(definition) {
			return nil, fmt.Errorf("extension: %s supplies the wrong callbacks for its %s kind; see extension.Definition", manifest.Name, manifest.EffectiveKind())
		}
		for _, capability := range manifest.Capabilities {
			if capabilities[capability] {
				return nil, fmt.Errorf("extension: capability %q has more than one owner (%s)", capability, manifest.Name)
			}
			capabilities[capability] = true
		}
		stored, err := definition.Assets.ReadFile(ManifestName)
		if err != nil {
			return nil, err
		}
		encoded, _ := json.Marshal(manifest)
		parsed, err := ParseManifest(stored)
		actual, _ := json.Marshal(parsed)
		if err != nil || !bytes.Equal(encoded, actual) {
			return nil, fmt.Errorf("extension: %s: embedded %s does not match the definition's manifest", manifest.Name, ManifestName)
		}
		assets := make(assetFiles)
		paths := manifest.sharedAssets()
		if manifest.Android != nil {
			paths = append(paths, manifest.Android.Sources...)
		}
		for _, path := range paths {
			content, err := definition.Assets.ReadFile(path)
			if err != nil || len(content) == 0 || len(content) > 512*1024 {
				return nil, fmt.Errorf("extension: missing or oversized asset %q", path)
			}
			assets[path] = bytes.Clone(content)
		}
		assets[ManifestName] = bytes.Clone(stored)
		definition.Manifest.Capabilities = append([]string(nil), manifest.Capabilities...)
		definition.Manifest.Replaces = append([]string(nil), manifest.Replaces...)
		definition.Manifest.IOS.Sources = append([]string(nil), manifest.IOS.Sources...)
		definition.Manifest.IOS.Bind = slices.Clone(manifest.IOS.Bind)
		definition.Manifest.IOS.BonjourServices = slices.Clone(manifest.IOS.BonjourServices)
		definition.Manifest.IOS.UsageDescriptions = maps.Clone(manifest.IOS.UsageDescriptions)
		definition.Manifest.IOS.Frameworks = slices.Clone(manifest.IOS.Frameworks)
		definition.Manifest.IOS.WeakFrameworks = slices.Clone(manifest.IOS.WeakFrameworks)
		definition.Manifest.WebView.Permissions = append([]string(nil), manifest.WebView.Permissions...)
		if manifest.Android != nil {
			adapter := *manifest.Android
			adapter.Sources = append([]string(nil), adapter.Sources...)
			adapter.Bind = append([]string(nil), adapter.Bind...)
			adapter.Permissions = append([]string(nil), adapter.Permissions...)
			adapter.Services = append([]AndroidService(nil), adapter.Services...)
			adapter.Queries = slices.Clone(adapter.Queries)
			adapter.Features = slices.Clone(adapter.Features)
			definition.Manifest.Android = &adapter
		}
		definition.Assets = assets
		registry.definitions[manifest.Name] = definition
		registry.ordered = append(registry.ordered, definition)
	}
	return registry, nil
}

type assetFiles map[string][]byte

func (assets assetFiles) Open(name string) (fs.File, error) {
	content, err := assets.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &assetFile{Reader: bytes.NewReader(content), name: name}, nil
}

type assetFile struct {
	*bytes.Reader
	name string
}

func (file *assetFile) Close() error { return nil }
func (file *assetFile) Stat() (fs.FileInfo, error) {
	return assetInfo{path.Base(file.name), file.Size()}, nil
}

type assetInfo struct {
	name string
	size int64
}

func (info assetInfo) Name() string  { return info.name }
func (info assetInfo) Size() int64   { return info.size }
func (assetInfo) Mode() fs.FileMode  { return 0444 }
func (assetInfo) ModTime() time.Time { return time.Time{} }
func (assetInfo) IsDir() bool        { return false }
func (assetInfo) Sys() any           { return nil }
func (assets assetFiles) ReadFile(path string) ([]byte, error) {
	content, exists := assets[path]
	if !exists {
		return nil, fs.ErrNotExist
	}
	return bytes.Clone(content), nil
}

// Definitions returns copies of the registered definitions in order.
func (registry *Registry) Definitions() []Definition {
	result := append([]Definition(nil), registry.ordered...)
	for index := range result {
		result[index].Manifest.Capabilities = append([]string(nil), result[index].Manifest.Capabilities...)
		result[index].Manifest.Replaces = append([]string(nil), result[index].Manifest.Replaces...)
		result[index].Manifest.WebView.Permissions = append([]string(nil), result[index].Manifest.WebView.Permissions...)
		if android := result[index].Manifest.Android; android != nil {
			copied := *android
			copied.Sources = append([]string(nil), android.Sources...)
			copied.Bind = append([]string(nil), android.Bind...)
			copied.Permissions = append([]string(nil), android.Permissions...)
			copied.Services = append([]AndroidService(nil), android.Services...)
			copied.Queries = slices.Clone(android.Queries)
			copied.Features = slices.Clone(android.Features)
			result[index].Manifest.Android = &copied
		}
		result[index].Manifest.IOS.Sources = append([]string(nil), result[index].Manifest.IOS.Sources...)
		result[index].Manifest.IOS.Bind = slices.Clone(result[index].Manifest.IOS.Bind)
		result[index].Manifest.IOS.BonjourServices = slices.Clone(result[index].Manifest.IOS.BonjourServices)
		result[index].Manifest.IOS.UsageDescriptions = maps.Clone(result[index].Manifest.IOS.UsageDescriptions)
		result[index].Manifest.IOS.Frameworks = slices.Clone(result[index].Manifest.IOS.Frameworks)
		result[index].Manifest.IOS.WeakFrameworks = slices.Clone(result[index].Manifest.IOS.WeakFrameworks)
	}
	return result
}

// Registered reports whether a definition named name is registered. A nil
// registry has none.
func (registry *Registry) Registered(name string) bool {
	if registry == nil {
		return false
	}
	_, exists := registry.definitions[name]
	return exists
}

// Allows reports whether a registered definition declares capability.
func (registry *Registry) Allows(capability string) bool {
	for _, definition := range registry.ordered {
		for _, declared := range definition.Manifest.Capabilities {
			if declared == capability {
				return true
			}
		}
	}
	return false
}

// Validate checks a file operation and returns the capability it needs.
func (registry *Registry) Validate(operation FileOperation) (string, error) {
	definition, exists := registry.definitions[operation.Name]
	if !exists || definition.Manifest.Kind == ComponentKind || definition.Manifest.Kind == ServiceKind || len(operation.Payload) == 0 || len(operation.Payload) > MaxPayload || !json.Valid([]byte(operation.Payload)) {
		return "", errors.New("extension: unregistered operation or invalid payload")
	}
	capability, err := definition.Validate(operation)
	if err != nil {
		return "", err
	}
	for _, declared := range definition.Manifest.Capabilities {
		if declared == capability {
			return capability, nil
		}
	}
	return "", errors.New("extension: validator returned undeclared capability")
}

// Accept checks a completed file operation's document.
func (registry *Registry) Accept(operation FileOperation, document files.Document) error {
	if _, err := registry.Validate(operation); err != nil {
		return err
	}
	if err := document.Validate(); err != nil {
		return err
	}
	return registry.definitions[operation.Name].Accept(operation, document)
}

// EffectiveKind returns the manifest kind, treating an omitted kind as FileKind.
func (manifest Manifest) EffectiveKind() Kind {
	if manifest.Kind == "" {
		return FileKind
	}
	return manifest.Kind
}

// ValidateService checks a service operation against its registered library.
func (registry *Registry) ValidateService(operation ServiceOperation) error {
	definition, exists := registry.definitions[operation.Name]
	if !exists || !definition.Manifest.OffersService() {
		return fmt.Errorf("extension: no registered service extension %q", operation.Name)
	}
	if len(operation.Payload) == 0 || len(operation.Payload) > MaxPayload || !jsonObject(operation.Payload) {
		return fmt.Errorf("extension: service payload for %q must be a JSON object of at most %d bytes", operation.Name, MaxPayload)
	}
	return definition.ValidateService(operation)
}

// AcceptService checks a completed service result against its library.
func (registry *Registry) AcceptService(operation ServiceOperation, result string) error {
	if err := registry.ValidateService(operation); err != nil {
		return err
	}
	if len(result) == 0 || len(result) > MaxServiceResult || !jsonObject(result) {
		return fmt.Errorf("extension: service result for %q must be a JSON object of at most %d bytes", operation.Name, MaxServiceResult)
	}
	return registry.definitions[operation.Name].AcceptService(operation, result)
}

// RequiresExplicitAction reports whether a registered service operation must
// originate from a direct user screen action rather than a continuation or
// file-drop reply.
func (registry *Registry) RequiresExplicitAction(operation ServiceOperation) bool {
	if registry == nil {
		return false
	}
	definition, exists := registry.definitions[operation.Name]
	if !exists || !definition.Manifest.OffersService() || definition.RequiresExplicitAction == nil {
		return false
	}
	return definition.RequiresExplicitAction(operation)
}

// jsonObject reports whether text is one valid JSON object, which every
// renderer can decode.
func jsonObject(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "{") && json.Valid([]byte(text))
}

// DecodeResult strictly decodes a bounded service result.
func DecodeResult(result string, target any) error {
	return decode(result, target, MaxServiceResult)
}
