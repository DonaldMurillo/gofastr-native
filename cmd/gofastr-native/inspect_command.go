package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
	"github.com/DonaldMurillo/gofastr-native/device/storereview"
	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

//go:embed inspect_harness.txt
var inspectHarnessSource string

const inspectUsage = `usage: gofastr-native inspect --pkg <import path> [flags]

Opens every reachable screen of a native-renderer app under synthetic
renderer profiles and reports which screens open and which refuse. It
builds a throwaway harness with go build -overlay and -mod=readonly (or
-mod=vendor), so nothing is written into the module. The app's Start runs
against an empty temporary data directory that is removed afterwards.

App code still runs: inspect is not a sandbox. Start, render functions and
close hooks execute with your permissions and can have side effects.

The harness sends only hello, open and close. It never runs actions,
checkpoints, effect receipts or device services.

The report is redacted. Screens are opaque IDs (s1, s2, ...) shared by every
profile in one report. It never prints titles, text, field values, row
content, concrete routes, query strings, raw IDs, file paths or app output.
Route patterns and registered action IDs appear only when the package
exports InspectApp() *nativeui.App, optionally behind the gofastr_inspect
build tag.

  --pkg          package exporting Start, Stop, Root and Command (required)
  --profile      ` + inspectProfileNames + ` (default all)
  --route        first route to open (default: the app's Root)
  --depth        how many row/tab hops to follow (default 4)
  --max-screens  screens to open per profile (default 200)
  --timeout      limit for build and walk (default 3m)
  --json         print JSON instead of text
  --dry-run      print the plan; build and run nothing
`

const inspectProfileNames = "uikit, android, webview, android-webview, minimal, appkit, win32, gtk, gpu, windows-gpu, linux-gpu-portal or all"

// inspectTag is passed to go list and go build so an app can keep its
// InspectApp export out of gomobile and release builds.
const inspectTag = "gofastr_inspect"

const nativeuiImportPath = "github.com/DonaldMurillo/gofastr-native/nativeui"

// inspectProfile records the renderer facts used in a synthetic Hello.
type inspectProfile struct {
	Name       string              `json:"name"`
	Renderer   string              `json:"renderer"`
	Caps       map[string]string   `json:"capabilities"`
	Operations map[string][]string `json:"operations,omitempty"`
}

func inspectProfiles() []inspectProfile {
	setSupport := func(caps map[string]string, support string, names ...string) {
		for _, name := range names {
			caps[name+"/v1"] = support
		}
	}
	available := func(names ...string) map[string]string {
		caps := map[string]string{}
		setSupport(caps, "available", names...)
		return caps
	}
	// UIKit on iOS 16+, with no opt-ins, camera or extensions.
	uikit := available("navigation", "editor", "drafts", "number-field", "secure-text-field", "slider", "progress", "share", "haptics", "sheets", "announcement", "presentation", "files", "pdf-preview", "live", "privacy", "lifecycle",
		"table", "grid", "rich-text", "view", "view-patch", "sectioned-list", "list-reorder", "photos",
		"browser", "open-url", "contacts", "notifications", "notification-actions", "sharing", "clipboard", "iap", "oauth-web-login", "network", "deviceinfo", "audio", "text-to-speech", "ar", "print", "store-review", "viewport")
	setSupport(uikit, "unavailable", "background-refresh", "calendar", "incoming-shares", "location", "passkeys", "push", "scanner", "secure-storage", "sign-in-with-apple", "speech-recognition", "system-handoff", "widgets")
	// Android without opt-ins, optional providers or compiled extensions.
	android := available("navigation", "editor", "drafts", "share", "haptics", "sheets", "announcement", "presentation", "files", "pdf-preview", "print", "photos", "sharing", "clipboard", "live", "notifications", "repeating-notifications", "notification-actions", "privacy", "lifecycle", "calendar", "deviceinfo", "audio", "open-url", "keep-awake", "window-brightness", "app-settings", "number-field", "secure-text-field", "slider", "progress", "rich-text", "grid", "table", "view", "view-patch", "viewport")
	setSupport(android, "available", "screen-orientation", "sectioned-list", "list-reorder")
	android[string(nativeui.CapabilityStatusBar)] = "available"
	android[string(nativeui.CapabilityVideo)] = "available"
	for _, caps := range []map[string]string{android, uikit} {
		caps[string(nativeui.CapabilitySpeechPolicy)] = "available"
	}
	setSupport(android, "unavailable", "ar", "background-jobs", "background-refresh", "bluetooth-le", "browser", "contacts", "iap", "incoming-shares", "location", "nfc", "media-controls", "oauth-web-login", "passkeys", "push",
		"scanner", "secure-storage", "sign-in-with-apple", "speech-recognition", "store-review", "text-to-speech", "widgets", "widget-actions")
	// WebView with the bundled file adapter and no host or optional browser APIs.
	webview := available("navigation", "editor", "drafts", "announcement", "presentation", "live",
		"number-field", "secure-text-field", "slider", "progress", "rich-text", "table", "grid", "view", "view-patch", "sectioned-list", "list-reorder", "viewport")
	setSupport(webview, "fallback", "files", "share", "sheets")
	setSupport(webview, "unavailable", "audio", "browser", "calendar", "camera", "clipboard", "contacts", "haptics", "iap", "notifications", "photos", "sharing")
	// Trusted Android WebView on API 29+ with handlers and network status enabled.
	androidWebView := maps.Clone(webview)
	androidWebViewOperations := map[string][]string{
		string(nativeui.CapabilityNetwork):       {network.Status},
		string(nativeui.CapabilityDeviceInfo):    {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale), string(deviceinfo.ReadThermal)},
		string(nativeui.CapabilityContacts):      {"single-phone"},
		string(nativeui.CapabilityNotifications): {"status", "schedule", "cancel"},
		string(nativeui.CapabilityClipboard):     {sharing.ClipboardRead, sharing.ClipboardWrite},
		string(nativeui.CapabilitySharing):       {sharing.ShareText},
		string(nativeui.CapabilityOpenURL):       {links.OpenOperation},
		string(nativeui.CapabilityBrowser):       {"open"},
		string(nativeui.CapabilityAppSettings):   {settings.OpenApp},
	}
	for capability := range androidWebViewOperations {
		androidWebView[capability] = "available"
	}
	profiles := []inspectProfile{
		{Name: "uikit", Renderer: "uikit", Caps: uikit, Operations: map[string][]string{
			string(nativeui.CapabilityAR):            {string(ar.Check)},
			string(nativeui.CapabilityAudio):         {audio.SelectRoute},
			string(nativeui.CapabilityClipboard):     {sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles},
			string(nativeui.CapabilityFiles):         {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileBookmarkOperation, nativeui.FileFolderImportOperation},
			string(nativeui.CapabilityPhotos):        {photos.PickMedia},
			string(nativeui.CapabilityNetwork):       {network.Status},
			string(nativeui.CapabilityNotifications): {"status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"},
			string(nativeui.CapabilityDeviceInfo):    {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery)},
			string(nativeui.CapabilityPrint):         {nativeui.PrintPDFOperation},
			string(nativeui.CapabilityTextToSpeech):  {string(speech.Speak)},
			string(nativeui.CapabilityStoreReview):   {storereview.RequestReview},
		}},
		{Name: "android", Renderer: "android", Caps: android, Operations: map[string][]string{
			string(nativeui.CapabilityNotifications):     {"status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"},
			string(nativeui.CapabilityAudio):             {audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute},
			string(nativeui.CapabilityCalendar):          {string(calendar.Edit)},
			string(nativeui.CapabilityClipboard):         {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles},
			string(nativeui.CapabilityDeviceInfo):        {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale), deviceinfo.ObserveBattery, deviceinfo.ObserveLocale},
			string(nativeui.CapabilityFiles):             {nativeui.FileStreamOperation, nativeui.FileBookmarkOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
			string(nativeui.CapabilityPrint):             {nativeui.PrintPDFOperation},
			string(nativeui.CapabilityWindowBrightness):  {string(brightness.Set), string(brightness.Reset)},
			string(nativeui.CapabilityKeepAwake):         {keepawake.Set},
			string(nativeui.CapabilityPhotos):            {photos.Save, photos.PickMedia},
			string(nativeui.CapabilitySharing):           {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
			string(nativeui.CapabilityScreenOrientation): {string(orientation.Portrait), string(orientation.Landscape), string(orientation.Reset)},
			string(nativeui.CapabilityStatusBar):         {string(statusbar.LightIcons), string(statusbar.DarkIcons), string(statusbar.Reset)},
			string(nativeui.CapabilityVideo):             {video.PlayLocal, video.PlayStream, video.Seek},
			string(nativeui.CapabilityAppSettings):       {settings.OpenApp},
		}},
		{Name: "webview", Renderer: "webview", Caps: webview},
		{Name: "android-webview", Renderer: "webview", Caps: androidWebView, Operations: androidWebViewOperations},
		{Name: "minimal", Renderer: "webview", Caps: available("navigation", "editor")},
	}
	for _, name := range []string{"appkit", "win32", "gtk", "gpu", "windows-gpu", "linux-gpu-portal"} {
		renderer := name
		if name == "windows-gpu" || name == "linux-gpu-portal" {
			renderer = "gpu"
		}
		caps := available("navigation", "editor", "drafts", "announcement", "presentation", "sheets")
		if renderer == "appkit" {
			setSupport(caps, "available", "files", "pdf-preview", "clipboard", "open-url", "sharing", "print", "secondary-windows", "sectioned-list", "list-reorder", "grid", "rich-text", "number-field", "secure-text-field", "slider", "progress", "table")
		} else {
			setSupport(caps, "available", "live")
		}
		if renderer == "gpu" {
			setSupport(caps, "available", "view", "view-patch", "viewport")
		}
		profile := inspectProfile{Name: name, Renderer: renderer, Caps: caps}
		if renderer == "appkit" {
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles):     {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileBookmarkOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
				string(nativeui.CapabilityClipboard): {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles},
				string(nativeui.CapabilityOpenURL):   {links.OpenOperation},
				string(nativeui.CapabilitySharing):   {sharing.ShareText, sharing.ShareFiles},
				string(nativeui.CapabilityPrint):     {nativeui.PrintPDFOperation},
			}
		}
		if renderer == "gtk" {
			// This synthetic profile represents GTK on Wayland.
			setSupport(caps, "available", "clipboard", "open-url", "files", "secondary-windows")
			setSupport(caps, "available", "number-field", "progress", "slider", "secure-text-field")
			setSupport(caps, "available", "rich-text", "grid", "table")
			setSupport(caps, "available", "sectioned-list", "list-reorder")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityClipboard): {sharing.ClipboardRead, sharing.ClipboardWrite},
				string(nativeui.CapabilityOpenURL):   {links.OpenOperation},
				string(nativeui.CapabilityFiles):     {nativeui.FileStreamOperation, nativeui.FileDropOperation},
			}
		}
		if renderer == "win32" || name == "windows-gpu" {
			setSupport(caps, "available", "files", "secondary-windows", "clipboard", "deviceinfo", "keep-awake", "open-url", "sharing", "number-field", "progress", "slider", "sectioned-list", "secure-text-field", "list-reorder", "rich-text", "grid", "table")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles):      {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation, nativeui.FileBookmarkOperation},
				string(nativeui.CapabilityClipboard):  {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles},
				string(nativeui.CapabilityOpenURL):    {links.OpenOperation},
				string(nativeui.CapabilitySharing):    {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
				string(nativeui.CapabilityKeepAwake):  {keepawake.Set},
				string(nativeui.CapabilityDeviceInfo): {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale)},
			}
			setSupport(caps, "available", "print")
			profile.Operations[string(nativeui.CapabilityPrint)] = []string{nativeui.PrintPDFOperation}
			setSupport(caps, "available", "text-to-speech")
			profile.Operations[string(nativeui.CapabilityTextToSpeech)] = []string{string(speech.Speak)}
			setSupport(caps, "available", "network")
			profile.Operations[string(nativeui.CapabilityNetwork)] = []string{network.Status}
			setSupport(caps, "available", "media-controls")
			profile.Operations[string(nativeui.CapabilityMediaControls)] = []string{string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls}
			// Assume a Windows OCR recognizer is installed for this profile.
			setSupport(caps, "available", "ocr")
			profile.Operations[string(nativeui.CapabilityOCR)] = []string{ocr.Recognize}
		}
		if name == "linux-gpu-portal" {
			setSupport(caps, "available", "files")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles): {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
			}
		}
		profiles = append(profiles, profile)
	}
	return profiles
}

// The only capability names, reply codes and field kinds a report may
// echo. They mirror nativeui's built-in capabilities, the codes its trace
// accepts and the field kinds validateFields accepts. Anything else becomes
// "other" or is dropped.
var (
	inspectCapabilities = func() []string {
		var names []string
		for _, capability := range nativeui.BuiltinCapabilities() {
			names = append(names, string(capability))
		}
		return names
	}()
	inspectCodes = []string{"protocol", "busy", "expired", "unsupported", "pending", "superseded", "stale", "invalid_request", "internal", "unknown",
		"conflict", "validation", "not_found", "forbidden", "draft", "cancelled", "unsaved_changes", "save_pending", "save_unknown", "stale_completion", "invalid_outcome"}
	inspectFieldKinds = []string{"text", "multiline", "toggle", "date", "time", "select", "number", "slider", nativeui.FieldSecureText}
	inspectPhases     = []string{"start", "inspect-app", "root", "hello", "open", "close", "stop", "harness", "result"}
)

type inspectRequirement struct {
	Capability    string `json:"capability"`
	AllowFallback bool   `json:"allowFallback,omitempty"`
}

type inspectComponent struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// inspectOutline is a screen's structure: kinds, counts, flags and opaque
// screen IDs. Without InspectApp it holds no author strings at all. With it,
// ActionIDs, RowActionIDs, ComponentNames and Destinations hold only names
// and patterns the app registered, as nativeui.Outline reports them. Field
// and list keys are never included; they are not registered anywhere.
type inspectOutline struct {
	Content        string               `json:"content"`
	Protected      bool                 `json:"protected,omitempty"`
	Live           bool                 `json:"live,omitempty"`
	Draft          bool                 `json:"draft,omitempty"`
	Requires       []inspectRequirement `json:"requires,omitempty"`
	Actions        int                  `json:"actions,omitempty"`
	ActionIDs      []string             `json:"actionIds,omitempty"`
	Fields         map[string]int       `json:"fields,omitempty"`
	RequiredFields int                  `json:"requiredFields,omitempty"`
	Rows           int                  `json:"rows,omitempty"`
	DisabledRows   int                  `json:"disabledRows,omitempty"`
	RowActionIDs   []string             `json:"rowActionIds,omitempty"`
	Search         bool                 `json:"search,omitempty"`
	Filters        int                  `json:"filters,omitempty"`
	Selection      bool                 `json:"selection,omitempty"`
	Paging         bool                 `json:"paging,omitempty"`
	Refreshable    bool                 `json:"refreshable,omitempty"`
	Tabs           int                  `json:"tabs,omitempty"`
	Components     int                  `json:"components,omitempty"`
	ComponentNames []inspectComponent   `json:"componentNames,omitempty"`
	Images         int                  `json:"images,omitempty"`
	Attachments    int                  `json:"attachments,omitempty"`
	Progress       bool                 `json:"progress,omitempty"`
	Video          bool                 `json:"video,omitempty"`
	Destinations   []string             `json:"destinations,omitempty"`
	Links          []string             `json:"links,omitempty"`
	LinksOmitted   int                  `json:"linksOmitted,omitempty"`
}

type inspectScreen struct {
	ID         string          `json:"id"`
	Pattern    string          `json:"pattern,omitempty"`
	Parent     string          `json:"parent,omitempty"`
	Depth      int             `json:"depth"`
	Status     string          `json:"status"`
	Code       string          `json:"code,omitempty"`
	Capability string          `json:"capability,omitempty"`
	Outline    *inspectOutline `json:"outline,omitempty"`
}

type inspectResult struct {
	Profile   string          `json:"profile"`
	Renderer  string          `json:"renderer"`
	Connected bool            `json:"connected"`
	Code      string          `json:"code,omitempty"`
	Screens   []inspectScreen `json:"screens"`
	Unvisited int             `json:"unvisited"`
}

// inspectFailure says where the harness stopped. Cause is "panic", a fixed
// harness word, or up to four Go type names from the error's unwrap chain.
// It never holds an error message or a panic value.
type inspectFailure struct {
	Phase   string `json:"phase"`
	Profile string `json:"profile,omitempty"`
	Screen  string `json:"screen,omitempty"`
	Cause   string `json:"cause"`
}

type inspectReport struct {
	Package       string           `json:"package"`
	Synthetic     string           `json:"synthetic"`
	Redaction     string           `json:"redaction"`
	RoutePatterns bool             `json:"routePatterns"`
	Profiles      []inspectProfile `json:"profiles"`
	Results       []inspectResult  `json:"results,omitempty"`
	Failure       *inspectFailure  `json:"failure,omitempty"`
	DryRun        bool             `json:"dryRun,omitempty"`
}

const inspectSyntheticNote = "Capability profiles are assumptions taken from renderer source, not measurements from a device."

const (
	inspectOpaqueNote   = "Screens are opaque IDs shared by every profile in this report. Route patterns need an InspectApp() *nativeui.App export (docs/debugging.md)."
	inspectRegistryNote = "Screens are opaque IDs shared by every profile in this report. Route patterns and action IDs come from the app's InspectApp registry."
)

// Limits on what inspect reads back from the toolchain and the harness.
const (
	inspectMaxDiagnostics = 64 << 10
	inspectMaxResult      = 32 << 20
	inspectMaxLinks       = 64
)

var importPathRe = regexp.MustCompile(`^(\./)?[A-Za-z0-9][A-Za-z0-9._~/-]*$`)

// inspectListError is a go list package error. Its text comes from the
// toolchain, not from app code.
type inspectListError struct{ Err string }

type inspectPackage struct {
	ImportPath string
	Name       string
	Dir        string
	GoFiles    []string
	Error      *inspectListError
	DepsErrors []*inspectListError
	Module     *struct {
		Path string
		Dir  string
		Main bool
	}
}

func inspectCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, inspectUsage) }
	pkg := fs.String("pkg", "", "")
	profileName := fs.String("profile", "all", "")
	route := fs.String("route", "", "")
	depth := fs.Int("depth", 4, "")
	maxScreens := fs.Int("max-screens", 200, "")
	timeout := fs.Duration("timeout", 3*time.Minute, "")
	asJSON := fs.Bool("json", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usageErr := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "inspect: "+format+"\n", a...)
		return 2
	}
	if fs.NArg() != 0 {
		return usageErr("unexpected arguments %q", fs.Args())
	}
	if *pkg == "" {
		return usageErr("--pkg is required")
	}
	if !importPathRe.MatchString(*pkg) || strings.Contains(*pkg, "..") {
		return usageErr("--pkg %q: want an import path such as ./examples/gallery/gallerynative or example.com/app/mobile", *pkg)
	}
	if *depth < 0 || *maxScreens < 1 || *timeout <= 0 {
		return usageErr("--depth must be >= 0, --max-screens >= 1 and --timeout positive")
	}
	if *route != "" && !strings.HasPrefix(*route, "/") {
		return usageErr("--route must start with /")
	}
	var profiles []inspectProfile
	for _, candidate := range inspectProfiles() {
		if *profileName == "all" || *profileName == candidate.Name {
			profiles = append(profiles, candidate)
		}
	}
	if len(profiles) == 0 {
		return usageErr("--profile must be " + inspectProfileNames)
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	target, code := inspectResolve(ctx, *pkg, stderr)
	if code != 0 {
		return code
	}
	report := inspectReport{Package: target.info.ImportPath, Synthetic: inspectSyntheticNote, Redaction: inspectOpaqueNote,
		RoutePatterns: target.registry, Profiles: profiles, DryRun: *dryRun}
	if target.registry {
		report.Redaction = inspectRegistryNote
	}
	if *dryRun {
		return inspectPrint(report, *asJSON, stdout, stderr)
	}
	results, failure, err := inspectRun(ctx, target, profiles, *route, *depth, *maxScreens)
	if err != nil {
		var build *inspectBuildError
		if errors.As(err, &build) {
			fmt.Fprintf(stderr, "inspect: harness build failed (toolchain output only; no app code ran):\n%s", build.diagnostics)
			return 1
		}
		fmt.Fprintln(stderr, "inspect:", err)
		return 1
	}
	report.Results, report.Failure = results, failure
	if code := inspectPrint(report, *asJSON, stdout, stderr); code != 0 {
		return code
	}
	if failure != nil {
		fmt.Fprintf(stderr, "inspect: harness stopped: %s\n", failure.describe())
		return 1
	}
	return 0
}

func (failure *inspectFailure) describe() string {
	text := "phase " + failure.Phase
	if failure.Profile != "" {
		text += ", profile " + failure.Profile
	}
	if failure.Screen != "" {
		text += ", screen " + failure.Screen
	}
	return text + ", cause " + failure.Cause
}

type inspectTarget struct {
	info inspectPackage
	// mod is -mod=readonly or -mod=vendor. Every go command inspect runs
	// passes it, so a GOFLAGS=-mod=mod setting cannot rewrite go.mod or go.sum.
	mod string
	// registry reports an InspectApp() *nativeui.App export.
	registry bool
}

// inspectModFlag picks a module mode that never writes go.mod or go.sum:
// vendor when the main module vendors, readonly otherwise. go env itself
// reads no module graph.
func inspectModFlag(ctx context.Context) string {
	return readOnlyModuleFlag(ctx, "")
}

// inspectResolve asks go list where the package lives and checks its
// exports from source, so a missing export is a usage error, not a build log.
// go list loads packages without running or compiling app code.
func inspectResolve(ctx context.Context, pkg string, stderr io.Writer) (inspectTarget, int) {
	target := inspectTarget{mod: inspectModFlag(ctx)}
	list := exec.CommandContext(ctx, "go", "list", target.mod, "-tags", inspectTag, "-json", pkg)
	var out bytes.Buffer
	errs := &boundedBuffer{limit: inspectMaxDiagnostics}
	list.Stdout, list.Stderr = &out, errs
	if err := list.Run(); err != nil {
		fmt.Fprintf(stderr, "inspect: go list %s %s failed: %v\n%s", target.mod, pkg, err, errs.String())
		return target, 1
	}
	info := &target.info
	if err := json.Unmarshal(out.Bytes(), info); err != nil {
		fmt.Fprintln(stderr, "inspect: decode go list output:", err)
		return target, 1
	}
	if problems := append([]*inspectListError{info.Error}, info.DepsErrors...); info.Error != nil || len(info.DepsErrors) > 0 {
		fmt.Fprintf(stderr, "inspect: go list %s %s reported errors; inspect never updates go.mod or go.sum, so fix the module first:\n", target.mod, pkg)
		for _, problem := range problems {
			if problem != nil {
				fmt.Fprintf(stderr, "  %s\n", strings.TrimSpace(problem.Err))
			}
		}
		return target, 1
	}
	if info.Name == "main" {
		fmt.Fprintf(stderr, "inspect: %s is a main package; point --pkg at the package gomobile binds\n", info.ImportPath)
		return target, 2
	}
	if info.Module == nil || !info.Module.Main || info.Module.Dir == "" {
		fmt.Fprintf(stderr, "inspect: %s is not in the current module or workspace; run inspect from the module that contains it\n", info.ImportPath)
		return target, 2
	}
	exports := map[string]bool{}
	inspectApp := ""
	files := token.NewFileSet()
	for _, name := range info.GoFiles {
		parsed, err := parser.ParseFile(files, filepath.Join(info.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			fmt.Fprintln(stderr, "inspect:", err)
			return target, 1
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv != nil {
				continue
			}
			exports[function.Name.Name] = true
			if function.Name.Name == "InspectApp" {
				inspectApp = "invalid"
				if returnsNativeApp(parsed, function) {
					inspectApp = "ok"
				}
			}
		}
	}
	if !exports["Command"] {
		fmt.Fprintf(stderr, "inspect: %s does not export Command; inspect needs the versioned Command export (see docs/native-presentation.md)\n", info.ImportPath)
		return target, 2
	}
	var missing []string
	for _, name := range []string{"Start", "Stop", "Root"} {
		if !exports[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(stderr, "inspect: %s does not export %s; inspect needs Start(dataDir), Stop, Root and Command\n", info.ImportPath, strings.Join(missing, ", "))
		return target, 2
	}
	if inspectApp == "invalid" {
		fmt.Fprintf(stderr, "inspect: %s exports InspectApp with the wrong signature; want func InspectApp() *nativeui.App\n", info.ImportPath)
		return target, 2
	}
	target.registry = inspectApp == "ok"
	return target, 0
}

// returnsNativeApp reports whether function is func InspectApp() *X.App
// with X the file's import of nativeui.
func returnsNativeApp(file *ast.File, function *ast.FuncDecl) bool {
	signature := function.Type
	if signature.TypeParams != nil && len(signature.TypeParams.List) != 0 || len(signature.Params.List) != 0 ||
		signature.Results == nil || len(signature.Results.List) != 1 || len(signature.Results.List[0].Names) > 1 {
		return false
	}
	star, ok := signature.Results.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	selector, ok := star.X.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "App" {
		return false
	}
	qualifier, ok := selector.X.(*ast.Ident)
	if !ok {
		return false
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != nativeuiImportPath {
			continue
		}
		name := "nativeui"
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == qualifier.Name {
			return true
		}
	}
	return false
}

// inspectBuildError carries go build's own diagnostics. The build runs no
// app code, so this output cannot hold runtime content. Temporary paths
// are replaced with <harness>.
type inspectBuildError struct{ diagnostics string }

func (err *inspectBuildError) Error() string { return "harness build failed" }

// boundedBuffer keeps the first limit bytes written to it and counts the
// rest, so a chatty toolchain cannot exhaust memory.
type boundedBuffer struct {
	limit   int
	buf     bytes.Buffer
	dropped int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	keep := min(len(p), b.limit-b.buf.Len())
	if keep > 0 {
		b.buf.Write(p[:keep])
	}
	b.dropped += len(p) - max(keep, 0)
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	if b.dropped > 0 {
		return b.buf.String() + fmt.Sprintf("\n[%d more bytes not shown]\n", b.dropped)
	}
	return b.buf.String()
}

func inspectRun(ctx context.Context, target inspectTarget, profiles []inspectProfile, route string, depth, maxScreens int) (results []inspectResult, stopped *inspectFailure, failure error) {
	info := target.info
	work, err := os.MkdirTemp("", "gofastr-inspect-")
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil && failure == nil {
			failure = errors.New("could not remove the temporary inspect directory")
		}
	}()
	dataDir := filepath.Join(work, "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		return nil, nil, err
	}
	var source bytes.Buffer
	harness := template.Must(template.New("harness").Delims("[[", "]]").Parse(inspectHarnessSource))
	if err := harness.Execute(&source, map[string]any{"Package": info.ImportPath, "Registry": target.registry}); err != nil {
		return nil, nil, err
	}
	sourcePath := filepath.Join(work, "main.go")
	if err := os.WriteFile(sourcePath, source.Bytes(), 0o600); err != nil {
		return nil, nil, err
	}
	// The harness directory exists only in the overlay. A random name keeps
	// two inspections apart; the module never sees a real file.
	virtual := filepath.Join(info.Module.Dir, ".gofastr-inspect-"+filepath.Base(work))
	if _, err := os.Stat(virtual); !errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.New("refusing to shadow an existing .gofastr-inspect- path in the module")
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(virtual, "main.go"): sourcePath}})
	if err != nil {
		return nil, nil, err
	}
	overlayPath := filepath.Join(work, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0o600); err != nil {
		return nil, nil, err
	}
	binary := filepath.Join(work, "harness")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", target.mod, "-tags", inspectTag, "-overlay", overlayPath, "-o", binary, "."+string(filepath.Separator)+filepath.Base(virtual))
	build.Dir = info.Module.Dir
	diagnostics := &boundedBuffer{limit: inspectMaxDiagnostics}
	build.Stderr = diagnostics
	if err := build.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("stopped: %w", ctx.Err())
		}
		text := diagnostics.String()
		for _, path := range []string{virtual, work, filepath.ToSlash(virtual), filepath.ToSlash(work)} {
			text = strings.ReplaceAll(text, path, "<harness>")
		}
		return nil, nil, &inspectBuildError{diagnostics: text}
	}

	resultPath := filepath.Join(work, "result.json")
	type planProfile struct {
		Name  string `json:"name"`
		Hello any    `json:"hello"`
	}
	plan := struct {
		DataDir      string        `json:"dataDir"`
		ResultPath   string        `json:"resultPath"`
		Start        string        `json:"start"`
		Depth        int           `json:"depth"`
		MaxScreens   int           `json:"maxScreens"`
		MaxLinks     int           `json:"maxLinks"`
		Profiles     []planProfile `json:"profiles"`
		Capabilities []string      `json:"capabilities"`
		Codes        []string      `json:"codes"`
		FieldKinds   []string      `json:"fieldKinds"`
	}{DataDir: dataDir, ResultPath: resultPath, Start: route, Depth: depth, MaxScreens: maxScreens, MaxLinks: inspectMaxLinks,
		Capabilities: inspectCapabilities, Codes: inspectCodes, FieldKinds: inspectFieldKinds}
	for _, profile := range profiles {
		hello := map[string]any{
			"minimum": 1, "maximum": 1, "renderer": profile.Renderer, "capabilities": profile.Caps,
		}
		if len(profile.Operations) != 0 {
			hello["operations"] = profile.Operations
		}
		plan.Profiles = append(plan.Profiles, planProfile{Name: profile.Name, Hello: hello})
	}
	input, err := json.Marshal(plan)
	if err != nil {
		return nil, nil, err
	}
	// The plan, including the data directory and result path, travels on
	// stdin, never in argv or the environment. Stdout and stderr go to the
	// null device: inspect never relays app output, and nothing buffers it.
	run := exec.CommandContext(ctx, binary)
	run.Dir = work
	run.Stdin = bytes.NewReader(input)
	run.WaitDelay = 5 * time.Second
	_ = run.Run()
	if ctx.Err() != nil {
		return nil, nil, fmt.Errorf("stopped: %w", ctx.Err())
	}
	results, stopped = inspectReadResult(resultPath, profiles, target.registry)
	return results, stopped, nil
}

// inspectReadResult reads the harness result with a size limit and checks
// every field against the redaction contract. A result that breaks it is
// discarded whole: app code shares the harness process and could have
// written the file.
func inspectReadResult(path string, profiles []inspectProfile, registry bool) ([]inspectResult, *inspectFailure) {
	file, err := os.Open(path)
	if err != nil {
		return nil, &inspectFailure{Phase: "harness", Cause: "exited-without-result"}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, inspectMaxResult+1))
	if err != nil || len(data) > inspectMaxResult {
		return nil, &inspectFailure{Phase: "result", Cause: "unreadable"}
	}
	var decoded struct {
		Results []inspectResult `json:"results"`
		Failure *inspectFailure `json:"failure"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&decoded) != nil || !validInspectOutput(decoded.Results, decoded.Failure, profiles, registry) {
		return nil, &inspectFailure{Phase: "result", Cause: "invalid"}
	}
	return decoded.Results, decoded.Failure
}

var (
	inspectScreenID = regexp.MustCompile(`^s[1-9][0-9]{0,6}$`)
	inspectToken    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	inspectTypeName = regexp.MustCompile(`^[A-Za-z0-9_.*\[\]/,()-]{1,200}$`)
)

func inspectPattern(pattern string) bool {
	return len(pattern) <= 256 && strings.HasPrefix(pattern, "/") && !strings.ContainsAny(pattern, "?#\\ ") && strings.IndexFunc(pattern, unicode.IsControl) < 0
}

func validInspectOutput(results []inspectResult, failure *inspectFailure, profiles []inspectProfile, registry bool) bool {
	in := func(value string, values []string) bool {
		for _, candidate := range values {
			if value == candidate {
				return true
			}
		}
		return false
	}
	code := func(value string) bool { return value == "" || value == "other" || in(value, inspectCodes) }
	id := func(value string, optional bool) bool {
		return optional && value == "" || inspectScreenID.MatchString(value)
	}
	tokens := func(values []string, check func(string) bool) bool {
		if len(values) != 0 && !registry {
			return false
		}
		for _, value := range values {
			if !check(value) {
				return false
			}
		}
		return true
	}
	if failure != nil {
		knownProfile := failure.Profile == ""
		for _, profile := range profiles {
			knownProfile = knownProfile || failure.Profile == profile.Name
		}
		if !in(failure.Phase, inspectPhases) || !knownProfile || !id(failure.Screen, true) {
			return false
		}
		for _, part := range strings.Split(failure.Cause, ">") {
			if !inspectTypeName.MatchString(part) {
				return false
			}
		}
	}
	if len(results) > len(profiles) {
		return false
	}
	for index, result := range results {
		if result.Profile != profiles[index].Name || result.Renderer != profiles[index].Renderer || !code(result.Code) || result.Unvisited < 0 {
			return false
		}
		for _, screen := range result.Screens {
			if !id(screen.ID, false) || !id(screen.Parent, true) || screen.Depth < 0 || !code(screen.Code) ||
				screen.Capability != "" && !in(screen.Capability, inspectCapabilities) ||
				screen.Pattern != "" && (!registry || !inspectPattern(screen.Pattern)) {
				return false
			}
			switch screen.Status {
			case "ok":
				if screen.Outline == nil {
					return false
				}
			case "refused", "empty":
				if screen.Outline != nil {
					return false
				}
			default:
				return false
			}
			outline := screen.Outline
			if outline == nil {
				continue
			}
			if !in(outline.Content, []string{"list", "form", "file-preview", "text", "rich-text", "components", "progress", "video", "none"}) ||
				!tokens(outline.ActionIDs, inspectToken.MatchString) || !tokens(outline.RowActionIDs, inspectToken.MatchString) ||
				!tokens(outline.Destinations, inspectPattern) || len(outline.ComponentNames) != 0 && !registry {
				return false
			}
			for kind := range outline.Fields {
				if kind != "other" && !in(kind, inspectFieldKinds) {
					return false
				}
			}
			for _, need := range outline.Requires {
				if !in(need.Capability, inspectCapabilities) {
					return false
				}
			}
			for _, named := range outline.ComponentNames {
				if !capabilityLike.MatchString(named.Name) {
					return false
				}
			}
			for _, link := range outline.Links {
				if !id(link, false) {
					return false
				}
			}
		}
	}
	return true
}

var capabilityLike = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,63}/v[0-9]{1,4}$`)

func inspectPrint(report inspectReport, asJSON bool, stdout, stderr io.Writer) int {
	if asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			fmt.Fprintln(stderr, "inspect:", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "package %s\n%s\n%s\n", report.Package, report.Synthetic, report.Redaction)
	if report.DryRun {
		fmt.Fprintln(stdout, "dry run: nothing built, started or written")
		for _, profile := range report.Profiles {
			names := make([]string, 0, len(profile.Caps))
			for name, support := range profile.Caps {
				names = append(names, name+"="+support)
			}
			sort.Strings(names)
			fmt.Fprintf(stdout, "profile %s (renderer %s): %s\n", profile.Name, profile.Renderer, strings.Join(names, " "))
			inspectPrintOperations(stdout, profile.Operations)
		}
		return 0
	}
	for i, result := range report.Results {
		fmt.Fprintf(stdout, "\nprofile %s (renderer %s, assumed)\n", result.Profile, result.Renderer)
		inspectPrintOperations(stdout, report.Profiles[i].Operations)
		if !result.Connected {
			fmt.Fprintf(stdout, "  hello refused: %s\n", result.Code)
			continue
		}
		opened, refused := 0, 0
		for _, screen := range result.Screens {
			name := screen.ID
			if screen.Pattern != "" {
				name += " " + screen.Pattern
			}
			where := fmt.Sprintf("depth %d", screen.Depth)
			if screen.Parent != "" {
				where += " from " + screen.Parent
			}
			detail := ""
			switch screen.Status {
			case "refused":
				refused++
				detail = screen.Code
				if screen.Capability != "" {
					detail += ", needs " + screen.Capability
				}
			case "ok":
				opened++
				detail = screen.Outline.summary()
			}
			fmt.Fprintf(stdout, "  %-8s %s  %s  %s\n", screen.Status, name, where, detail)
		}
		fmt.Fprintf(stdout, "  %d opened, %d refused", opened, refused)
		if result.Unvisited > 0 {
			fmt.Fprintf(stdout, ", %d not visited (--max-screens)", result.Unvisited)
		}
		fmt.Fprintln(stdout)
	}
	if report.Failure != nil {
		fmt.Fprintf(stdout, "\nstopped: %s\n", report.Failure.describe())
	}
	return 0
}

func inspectPrintOperations(out io.Writer, operations map[string][]string) {
	if len(operations) == 0 {
		return
	}
	names := make([]string, 0, len(operations))
	for capability, details := range operations {
		names = append(names, capability+"="+strings.Join(details, ","))
	}
	sort.Strings(names)
	fmt.Fprintf(out, "  operations %s\n", strings.Join(names, " "))
}

// summary prints an outline as one line of words and counts.
func (outline *inspectOutline) summary() string {
	parts := []string{outline.Content}
	count := func(name string, value int) {
		if value > 0 {
			parts = append(parts, name+"="+strconv.Itoa(value))
		}
	}
	flag := func(name string, on bool) {
		if on {
			parts = append(parts, name)
		}
	}
	list := func(name string, values []string) {
		if len(values) > 0 {
			parts = append(parts, name+"="+strings.Join(values, ","))
		}
	}
	count("rows", outline.Rows)
	count("disabled", outline.DisabledRows)
	fields := 0
	kinds := make([]string, 0, len(outline.Fields))
	for kind, n := range outline.Fields {
		fields += n
		kinds = append(kinds, kind+":"+strconv.Itoa(n))
	}
	sort.Strings(kinds)
	if fields > 0 {
		parts = append(parts, "fields="+strings.Join(kinds, ","))
	}
	count("required", outline.RequiredFields)
	count("filters", outline.Filters)
	count("actions", outline.Actions)
	count("tabs", outline.Tabs)
	count("components", outline.Components)
	count("images", outline.Images)
	count("attachments", outline.Attachments)
	flag("progress", outline.Progress && outline.Content != "progress")
	flag("protected", outline.Protected)
	flag("live", outline.Live)
	flag("draft", outline.Draft)
	flag("search", outline.Search)
	flag("selection", outline.Selection)
	flag("paging", outline.Paging)
	flag("refreshable", outline.Refreshable)
	var needs []string
	for _, need := range outline.Requires {
		text := need.Capability
		if need.AllowFallback {
			text += "~fallback"
		}
		needs = append(needs, text)
	}
	list("requires", needs)
	list("action-ids", outline.ActionIDs)
	list("row-actions", outline.RowActionIDs)
	list("destinations", outline.Destinations)
	list("links", outline.Links)
	count("links-omitted", outline.LinksOmitted)
	return strings.Join(parts, " ")
}
