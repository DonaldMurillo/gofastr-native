package inspectcmd

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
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
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/motion"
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

const (
	inspectProfileNames = "uikit, android, webview, android-webview, ios-webview, minimal, appkit, win32, gtk, gpu, macos-gpu, windows-gpu, linux-gpu-portal, tui or all"
	InspectTag          = "gofastr_inspect"
	nativeuiImportPath  = "github.com/DonaldMurillo/gofastr-native/nativeui"
)

type InspectProfile struct {
	Name       string              `json:"name"`
	Renderer   string              `json:"renderer"`
	Caps       map[string]string   `json:"capabilities"`
	Operations map[string][]string `json:"operations,omitempty"`
}

func InspectProfiles() []InspectProfile {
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
	controls := []string{"number-field", "secure-text-field", "slider", "progress", "rich-text", "table", "grid", "sectioned-list", "list-reorder"}
	viewCaps := []string{"view", "view-patch", "viewport"}
	clipAll := []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles}
	notifOps := []string{"status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"}

	uikit := available(slices.Concat([]string{"navigation", "editor", "drafts", "share", "haptics", "sheets", "announcement", "presentation", "files", "pdf-preview", "live", "privacy", "lifecycle",
		"photos", "browser", "open-url", "app-settings", "keep-awake", "screen-orientation", "status-bar", "window-brightness", "motion", "media-controls", "contacts", "notifications", "repeating-notifications", "notification-actions", "quick-actions", "spotlight", "sharing", "clipboard", "iap", "oauth-web-login", "network", "deviceinfo", "audio", "text-to-speech", "ar", "print", "store-review", "video"}, controls, viewCaps)...)
	setSupport(uikit, "unavailable", "background-jobs", "background-refresh", "bluetooth-le", "calendar", "incoming-shares", "location", "nfc", "passkeys", "push", "scanner", "secure-storage", "sign-in-with-apple", "speech-recognition", "system-handoff", "widgets", "widget-actions")

	android := available(slices.Concat([]string{"navigation", "editor", "drafts", "share", "haptics", "sheets", "announcement", "presentation", "files", "pdf-preview", "print", "photos", "sharing", "clipboard", "live",
		"notifications", "repeating-notifications", "notification-actions", "quick-actions", "privacy", "lifecycle", "calendar", "deviceinfo", "audio", "open-url", "keep-awake", "window-brightness", "app-settings", "screen-orientation"}, controls, viewCaps)...)
	android[string(nativeui.CapabilityStatusBar)], android[string(nativeui.CapabilityVideo)] = "available", "available"
	uikit[string(nativeui.CapabilitySpeechPolicy)], android[string(nativeui.CapabilitySpeechPolicy)] = "available", "available"
	setSupport(android, "unavailable", "ar", "background-jobs", "background-refresh", "bluetooth-le", "browser", "contacts", "iap", "incoming-shares", "location", "nfc", "media-controls", "oauth-web-login", "passkeys", "push",
		"scanner", "secure-storage", "sign-in-with-apple", "speech-recognition", "store-review", "text-to-speech", "widgets", "widget-actions")

	webview := available(slices.Concat([]string{"navigation", "editor", "drafts", "announcement", "presentation", "live"}, controls, viewCaps)...)
	setSupport(webview, "fallback", "files", "share", "sheets")
	setSupport(webview, "unavailable", "audio", "browser", "calendar", "camera", "clipboard", "contacts", "haptics", "iap", "notifications", "photos", "sharing")

	// The trusted iOS bridge exposes a subset of UIKit services. Assume
	// the default build without location, calendar or microphone opt-ins.
	iosWebView := maps.Clone(webview)
	iosWebViewOps := map[string][]string{
		string(nativeui.CapabilityNetwork):       {network.Status},
		string(nativeui.CapabilityDeviceInfo):    {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery)},
		string(nativeui.CapabilityContacts):      {"single-phone", "single-email", "single-postal", "session"},
		string(nativeui.CapabilityNotifications): {"status", "schedule", "cancel"},
		string(nativeui.CapabilityClipboard):     {sharing.ClipboardWrite},
		string(nativeui.CapabilitySharing):       {sharing.ShareText, sharing.ShareFiles},
		string(nativeui.CapabilityBrowser):       {"open"},
	}
	for c := range iosWebViewOps {
		iosWebView[c] = "available"
	}
	androidWebView := maps.Clone(webview)
	androidWebViewOps := map[string][]string{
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
	for c := range androidWebViewOps {
		androidWebView[c] = "available"
	}
	profiles := []InspectProfile{
		{Name: "uikit", Renderer: "uikit", Caps: uikit, Operations: map[string][]string{
			string(nativeui.CapabilityNavigation):        {"deferred-open", "replace", "reset-tabs"},
			string(nativeui.CapabilityDrafts):            {"composer"},
			string(nativeui.CapabilityAR):                {string(ar.Check)},
			string(nativeui.CapabilityAudio):             {audio.SelectRoute},
			string(nativeui.CapabilityClipboard):         clipAll[1:],
			string(nativeui.CapabilityFiles):             {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileBookmarkOperation, nativeui.FileFolderImportOperation},
			string(nativeui.CapabilityPhotos):            {photos.PickMedia},
			string(nativeui.CapabilityNetwork):           {network.Status},
			string(nativeui.CapabilityNotifications):     notifOps,
			string(nativeui.CapabilityDeviceInfo):        {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery)},
			string(nativeui.CapabilityPrint):             {nativeui.PrintPDFOperation},
			string(nativeui.CapabilityTextToSpeech):      {string(speech.Speak)},
			string(nativeui.CapabilityStoreReview):       {storereview.RequestReview},
			string(nativeui.CapabilityAppSettings):       {settings.OpenApp},
			string(nativeui.CapabilityKeepAwake):         {keepawake.Set},
			string(nativeui.CapabilityScreenOrientation): {string(orientation.Portrait), string(orientation.Landscape), string(orientation.Reset)},
			string(nativeui.CapabilityStatusBar):         {string(statusbar.LightIcons), string(statusbar.DarkIcons), string(statusbar.Reset)},
			string(nativeui.CapabilityWindowBrightness):  {string(brightness.Set), string(brightness.Reset)},
			string(nativeui.CapabilityMotion):            {motion.Accelerometer, motion.Gyroscope, motion.Compass},
			string(nativeui.CapabilityMediaControls):     {string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls},
			string(nativeui.CapabilityVideo):             {video.PlayLocal, video.PlayStream, video.Seek},
		}},
		{Name: "android", Renderer: "android", Caps: android, Operations: map[string][]string{
			string(nativeui.CapabilityNavigation):        {"deferred-open", "replace"},
			string(nativeui.CapabilityNotifications):     notifOps,
			string(nativeui.CapabilityAudio):             {audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute},
			string(nativeui.CapabilityCalendar):          {string(calendar.Edit)},
			string(nativeui.CapabilityClipboard):         clipAll,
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
		{Name: "android-webview", Renderer: "webview", Caps: androidWebView, Operations: androidWebViewOps},
		{Name: "ios-webview", Renderer: "webview", Caps: iosWebView, Operations: iosWebViewOps},
		{Name: "minimal", Renderer: "webview", Caps: available("navigation", "editor")},
	}
	for _, name := range []string{"appkit", "win32", "gtk", "gpu", "macos-gpu", "windows-gpu", "linux-gpu-portal", "tui"} {
		renderer := name
		if name == "windows-gpu" || name == "linux-gpu-portal" || name == "macos-gpu" {
			renderer = "gpu"
		}
		caps := available("navigation", "editor", "drafts", "announcement", "presentation", "sheets")
		setSupport(caps, "available", controls...)
		if renderer != "appkit" {
			setSupport(caps, "available", "live")
		}
		if renderer == "gpu" {
			setSupport(caps, "available", viewCaps...)
		}
		profile := InspectProfile{Name: name, Renderer: renderer, Caps: caps}
		switch {
		case renderer == "tui":
			delete(caps, string(nativeui.CapabilityGrid))
		case name == "macos-gpu":
			setSupport(caps, "available", "files", "clipboard", "open-url", "sharing")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles):     {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
				string(nativeui.CapabilityClipboard): {sharing.ClipboardRead, sharing.ClipboardWrite},
				string(nativeui.CapabilityOpenURL):   {links.OpenOperation},
				string(nativeui.CapabilitySharing):   {sharing.ShareText, sharing.ShareFiles},
			}
		case renderer == "appkit":
			setSupport(caps, "available", "files", "pdf-preview", "clipboard", "open-url", "sharing", "print", "secondary-windows")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles):     {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileBookmarkOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
				string(nativeui.CapabilityClipboard): clipAll,
				string(nativeui.CapabilityOpenURL):   {links.OpenOperation},
				string(nativeui.CapabilitySharing):   {sharing.ShareText, sharing.ShareFiles},
				string(nativeui.CapabilityPrint):     {nativeui.PrintPDFOperation},
			}
		case renderer == "gtk":
			setSupport(caps, "available", "clipboard", "open-url", "files", "sharing", "secondary-windows")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityClipboard): {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
				string(nativeui.CapabilityOpenURL):   {links.OpenOperation},
				string(nativeui.CapabilityFiles):     {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
				string(nativeui.CapabilitySharing):   {sharing.ShareFiles},
			}
		case renderer == "win32" || name == "windows-gpu":
			setSupport(caps, "available", "files", "secondary-windows", "clipboard", "deviceinfo", "keep-awake", "open-url", "sharing", "print", "text-to-speech", "network", "media-controls", "ocr")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles):         {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation, nativeui.FileBookmarkOperation},
				string(nativeui.CapabilityClipboard):     clipAll,
				string(nativeui.CapabilityOpenURL):       {links.OpenOperation},
				string(nativeui.CapabilitySharing):       {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
				string(nativeui.CapabilityKeepAwake):     {keepawake.Set},
				string(nativeui.CapabilityDeviceInfo):    {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale)},
				string(nativeui.CapabilityPrint):         {nativeui.PrintPDFOperation},
				string(nativeui.CapabilityTextToSpeech):  {string(speech.Speak)},
				string(nativeui.CapabilityNetwork):       {network.Status},
				string(nativeui.CapabilityMediaControls): {string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls},
				string(nativeui.CapabilityOCR):           {ocr.Recognize},
			}
		case name == "linux-gpu-portal":
			setSupport(caps, "available", "files")
			profile.Operations = map[string][]string{
				string(nativeui.CapabilityFiles): {nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation},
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
	InspectCapabilities = func() []string {
		var names []string
		for _, c := range nativeui.BuiltinCapabilities() {
			names = append(names, string(c))
		}
		return names
	}()
	inspectCodes = []string{"protocol", "busy", "expired", "unsupported", "pending", "superseded", "stale", "invalid_request", "internal", "unknown",
		"conflict", "validation", "not_found", "forbidden", "draft", "cancelled", "unsaved_changes", "save_pending", "save_unknown", "stale_completion", "invalid_outcome"}
	InspectFieldKinds = []string{"text", "multiline", "toggle", "date", "time", "select", "number", "slider", nativeui.FieldSecureText}
	inspectPhases     = []string{"start", "inspect-app", "root", "hello", "open", "close", "stop", "harness", "result"}
)

type InspectRequirement struct {
	Capability    string `json:"capability"`
	AllowFallback bool   `json:"allowFallback,omitempty"`
}

type inspectComponent struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type InspectOutline struct {
	Content        string               `json:"content"`
	Protected      bool                 `json:"protected,omitempty"`
	Live           bool                 `json:"live,omitempty"`
	Draft          bool                 `json:"draft,omitempty"`
	Requires       []InspectRequirement `json:"requires,omitempty"`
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

type InspectScreen struct {
	ID         string          `json:"id"`
	Pattern    string          `json:"pattern,omitempty"`
	Parent     string          `json:"parent,omitempty"`
	Depth      int             `json:"depth"`
	Status     string          `json:"status"`
	Code       string          `json:"code,omitempty"`
	Capability string          `json:"capability,omitempty"`
	Outline    *InspectOutline `json:"outline,omitempty"`
}

type inspectResult struct {
	Profile   string          `json:"profile"`
	Renderer  string          `json:"renderer"`
	Connected bool            `json:"connected"`
	Code      string          `json:"code,omitempty"`
	Screens   []InspectScreen `json:"screens"`
	Unvisited int             `json:"unvisited"`
}

type inspectFailure struct {
	Phase   string `json:"phase"`
	Profile string `json:"profile,omitempty"`
	Screen  string `json:"screen,omitempty"`
	Cause   string `json:"cause"`
}

type RealDeviceCheck struct {
	Capability string `json:"capability"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
}

type InspectReport struct {
	Package                 string            `json:"package"`
	Synthetic               string            `json:"synthetic"`
	Redaction               string            `json:"redaction"`
	RoutePatterns           bool              `json:"routePatterns"`
	Profiles                []InspectProfile  `json:"profiles"`
	Results                 []inspectResult   `json:"results,omitempty"`
	PendingRealDeviceChecks []RealDeviceCheck `json:"pendingRealDeviceChecks,omitempty"`
	Failure                 *inspectFailure   `json:"failure,omitempty"`
	DryRun                  bool              `json:"dryRun,omitempty"`
}

const (
	InspectSyntheticNote  = "Capability profiles are assumptions taken from renderer source, not measurements from a device."
	InspectOpaqueNote     = "Screens are opaque IDs shared by every profile in this report. Route patterns need an InspectApp() *nativeui.App export (docs/debugging.md)."
	InspectRegistryNote   = "Screens are opaque IDs shared by every profile in this report. Route patterns and action IDs come from the app's InspectApp registry."
	inspectMaxDiagnostics = 64 << 10
	inspectMaxResult      = 32 << 20
	inspectMaxLinks       = 64
)

var importPathRe = regexp.MustCompile(`^(\./)?[A-Za-z0-9][A-Za-z0-9._~/-]*$`)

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

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := cmdflags.NewCmdFlagSet("inspect", inspectUsage, stderr)
	pkg := fs.String("pkg", "", "")
	profileName := fs.String("profile", "all", "")
	route := fs.String("route", "", "")
	depth := fs.Int("depth", 4, "")
	maxScreens := fs.Int("max-screens", 200, "")
	timeout := fs.Duration("timeout", 3*time.Minute, "")
	asJSON := fs.Bool("json", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	if code, done := cmdflags.ParseCmdFlags(fs, args, stderr, false); done {
		return code
	}
	usageErr := func(format string, a ...any) int { fmt.Fprintf(stderr, "inspect: "+format+"\n", a...); return 2 }
	switch {
	case fs.NArg() != 0:
		return usageErr("unexpected arguments %q", fs.Args())
	case *pkg == "":
		return usageErr("--pkg is required")
	case !importPathRe.MatchString(*pkg) || strings.Contains(*pkg, ".."):
		return usageErr("--pkg %q: want an import path such as ./examples/gallery/gallerynative or example.com/app/mobile", *pkg)
	case *depth < 0 || *maxScreens < 1 || *timeout <= 0:
		return usageErr("--depth must be >= 0, --max-screens >= 1 and --timeout positive")
	case *route != "" && !strings.HasPrefix(*route, "/"):
		return usageErr("--route must start with /")
	}
	var profiles []InspectProfile
	for _, candidate := range InspectProfiles() {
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
	report := InspectReport{Package: target.info.ImportPath, Synthetic: InspectSyntheticNote, Redaction: InspectOpaqueNote,
		RoutePatterns: target.registry, Profiles: profiles, DryRun: *dryRun}
	if target.registry {
		report.Redaction = InspectRegistryNote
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
	report.PendingRealDeviceChecks = pendingRealDeviceChecks(results)
	if code := inspectPrint(report, *asJSON, stdout, stderr); code != 0 {
		return code
	}
	if failure != nil {
		fmt.Fprintf(stderr, "inspect: harness stopped: %s\n", failure.describe())
		return 1
	}
	return 0
}

func (f *inspectFailure) describe() string {
	text := "phase " + f.Phase
	if f.Profile != "" {
		text += ", profile " + f.Profile
	}
	if f.Screen != "" {
		text += ", screen " + f.Screen
	}
	return text + ", cause " + f.Cause
}

type inspectTarget struct {
	info     inspectPackage
	mod      string
	registry bool
}

func inspectModFlag(ctx context.Context) string { return projectfs.ReadOnlyModuleFlag(ctx, "") }

// listInspectPackage runs `go list -mod=... -tags gofastr_inspect -json <pkg>`
// and decodes the resulting package metadata.
func ListInspectPackage(ctx context.Context, dir, pkg string, diagLimit int) (inspectPackage, string, string, error) {
	mod := projectfs.ReadOnlyModuleFlag(ctx, dir)
	list := exec.CommandContext(ctx, "go", "list", mod, "-tags", InspectTag, "-json", pkg)
	list.Dir = dir
	var out bytes.Buffer
	errs := &boundedBuffer{limit: diagLimit}
	list.Stdout, list.Stderr = &out, errs
	if err := list.Run(); err != nil {
		return inspectPackage{}, mod, errs.String(), err
	}
	var info inspectPackage
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		return inspectPackage{}, mod, "", fmt.Errorf("decode go list output: %w", err)
	}
	return info, mod, "", nil
}

// scanPackageExports parses goFiles in dir and returns top-level function names
// (optionally exported only) plus InspectApp validity ("", "ok", or "invalid").
func ScanPackageExports(dir string, goFiles []string, exportedOnly bool) (map[string]bool, string, error) {
	exports, inspectApp := map[string]bool{}, ""
	files := token.NewFileSet()
	for _, name := range goFiles {
		if name == "" {
			continue
		}
		parsed, err := parser.ParseFile(files, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, "", err
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || (exportedOnly && !fn.Name.IsExported()) {
				continue
			}
			exports[fn.Name.Name] = true
			if fn.Name.Name == "InspectApp" {
				inspectApp = "invalid"
				if returnsNativeApp(parsed, fn) {
					inspectApp = "ok"
				}
			}
		}
	}
	return exports, inspectApp, nil
}

func inspectResolve(ctx context.Context, pkg string, stderr io.Writer) (inspectTarget, int) {
	info, mod, diag, err := ListInspectPackage(ctx, "", pkg, inspectMaxDiagnostics)
	target := inspectTarget{info: info, mod: mod}
	if err != nil {
		if diag != "" || !strings.HasPrefix(err.Error(), "decode go list output:") {
			fmt.Fprintf(stderr, "inspect: go list %s %s failed: %v\n%s", mod, pkg, err, diag)
		} else {
			fmt.Fprintln(stderr, "inspect:", err)
		}
		return target, 1
	}
	if info.Error != nil || len(info.DepsErrors) > 0 {
		fmt.Fprintf(stderr, "inspect: go list %s %s reported errors; inspect never updates go.mod or go.sum, so fix the module first:\n", mod, pkg)
		for _, problem := range append([]*inspectListError{info.Error}, info.DepsErrors...) {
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
	exports, inspectApp, err := ScanPackageExports(info.Dir, info.GoFiles, false)
	if err != nil {
		fmt.Fprintln(stderr, "inspect:", err)
		return target, 1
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

func returnsNativeApp(file *ast.File, function *ast.FuncDecl) bool {
	sig := function.Type
	if sig.TypeParams != nil && len(sig.TypeParams.List) != 0 || len(sig.Params.List) != 0 ||
		sig.Results == nil || len(sig.Results.List) != 1 || len(sig.Results.List[0].Names) > 1 {
		return false
	}
	star, ok := sig.Results.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "App" {
		return false
	}
	qual, ok := sel.X.(*ast.Ident)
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
		if name == qual.Name {
			return true
		}
	}
	return false
}

type inspectBuildError struct{ diagnostics string }

func (err *inspectBuildError) Error() string { return "harness build failed" }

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

func inspectRun(ctx context.Context, target inspectTarget, profiles []InspectProfile, route string, depth, maxScreens int) (results []inspectResult, stopped *inspectFailure, failure error) {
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
	binary := filepath.Join(work, projectfs.ExecutableName("harness"))
	build := exec.CommandContext(ctx, "go", "build", target.mod, "-tags", InspectTag, "-overlay", overlayPath, "-o", binary, "."+string(filepath.Separator)+filepath.Base(virtual))
	build.Dir = info.Module.Dir
	diagnostics := &boundedBuffer{limit: inspectMaxDiagnostics}
	build.Stderr = diagnostics
	if err := build.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("stopped: %w", ctx.Err())
		}
		text := diagnostics.String()
		for _, p := range []string{virtual, work, filepath.ToSlash(virtual), filepath.ToSlash(work)} {
			text = strings.ReplaceAll(text, p, "<harness>")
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
		Capabilities: InspectCapabilities, Codes: inspectCodes, FieldKinds: InspectFieldKinds}
	for _, profile := range profiles {
		hello := map[string]any{"minimum": 1, "maximum": 1, "renderer": profile.Renderer, "capabilities": profile.Caps}
		if len(profile.Operations) != 0 {
			hello["operations"] = profile.Operations
		}
		plan.Profiles = append(plan.Profiles, planProfile{Name: profile.Name, Hello: hello})
	}
	input, err := json.Marshal(plan)
	if err != nil {
		return nil, nil, err
	}
	run := exec.CommandContext(ctx, binary)
	run.Dir, run.Stdin, run.WaitDelay = work, bytes.NewReader(input), 5*time.Second
	_ = run.Run()
	if ctx.Err() != nil {
		return nil, nil, fmt.Errorf("stopped: %w", ctx.Err())
	}
	results, stopped = InspectReadResult(resultPath, profiles, target.registry)
	return results, stopped, nil
}

// inspectReadResult reads the harness result with a size limit and checks
// every field against the redaction contract. A result that breaks it is
// discarded whole: app code shares the harness process and could have
// written the file.
func InspectReadResult(path string, profiles []InspectProfile, registry bool) ([]inspectResult, *inspectFailure) {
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
	capabilityLike  = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,63}/v[0-9]{1,4}$`)
	inspectContents = []string{"list", "form", "file-preview", "text", "rich-text", "components", "progress", "video", "none"}
)

func inspectPattern(pattern string) bool {
	return len(pattern) <= 256 && strings.HasPrefix(pattern, "/") && !strings.ContainsAny(pattern, "?#\\ ") && strings.IndexFunc(pattern, unicode.IsControl) < 0
}

func validInspectOutput(results []inspectResult, failure *inspectFailure, profiles []InspectProfile, registry bool) bool {
	code := func(v string) bool { return v == "" || v == "other" || slices.Contains(inspectCodes, v) }
	id := func(v string, opt bool) bool { return opt && v == "" || inspectScreenID.MatchString(v) }
	tokens := func(values []string, check func(string) bool) bool {
		return (len(values) == 0 || registry) && !slices.ContainsFunc(values, func(v string) bool { return !check(v) })
	}
	if failure != nil {
		known := failure.Profile == "" || slices.ContainsFunc(profiles, func(p InspectProfile) bool { return failure.Profile == p.Name })
		if !slices.Contains(inspectPhases, failure.Phase) || !known || !id(failure.Screen, true) ||
			slices.ContainsFunc(strings.Split(failure.Cause, ">"), func(p string) bool { return !inspectTypeName.MatchString(p) }) {
			return false
		}
	}
	if len(results) > len(profiles) {
		return false
	}
	for i, res := range results {
		if res.Profile != profiles[i].Name || res.Renderer != profiles[i].Renderer || !code(res.Code) || res.Unvisited < 0 {
			return false
		}
		for _, screen := range res.Screens {
			if !id(screen.ID, false) || !id(screen.Parent, true) || screen.Depth < 0 || !code(screen.Code) ||
				screen.Capability != "" && !slices.Contains(InspectCapabilities, screen.Capability) ||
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
			o := screen.Outline
			if o == nil {
				continue
			}
			if !slices.Contains(inspectContents, o.Content) ||
				!tokens(o.ActionIDs, inspectToken.MatchString) || !tokens(o.RowActionIDs, inspectToken.MatchString) ||
				!tokens(o.Destinations, inspectPattern) || len(o.ComponentNames) != 0 && !registry {
				return false
			}
			for kind := range o.Fields {
				if kind != "other" && !slices.Contains(InspectFieldKinds, kind) {
					return false
				}
			}
			if slices.ContainsFunc(o.Requires, func(r InspectRequirement) bool { return !slices.Contains(InspectCapabilities, r.Capability) }) ||
				slices.ContainsFunc(o.ComponentNames, func(c inspectComponent) bool { return !capabilityLike.MatchString(c.Name) }) ||
				slices.ContainsFunc(o.Links, func(l string) bool { return !id(l, false) }) {
				return false
			}
		}
	}
	return true
}

func inspectPrint(report InspectReport, asJSON bool, stdout, stderr io.Writer) int {
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintln(stderr, "inspect:", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "package %s\n%s\n%s\n", report.Package, report.Synthetic, report.Redaction)
	if report.DryRun {
		fmt.Fprintln(stdout, "dry run: nothing built, started or written")
		for _, p := range report.Profiles {
			names := make([]string, 0, len(p.Caps))
			for k, v := range p.Caps {
				names = append(names, k+"="+v)
			}
			sort.Strings(names)
			fmt.Fprintf(stdout, "profile %s (renderer %s): %s\n", p.Name, p.Renderer, strings.Join(names, " "))
			inspectPrintOperations(stdout, p.Operations)
		}
		return 0
	}
	for i, res := range report.Results {
		fmt.Fprintf(stdout, "\nprofile %s (renderer %s, assumed)\n", res.Profile, res.Renderer)
		inspectPrintOperations(stdout, report.Profiles[i].Operations)
		if !res.Connected {
			fmt.Fprintf(stdout, "  hello refused: %s\n", res.Code)
			continue
		}
		opened, refused := 0, 0
		for _, s := range res.Screens {
			name, where, detail := s.ID, fmt.Sprintf("depth %d", s.Depth), ""
			if s.Pattern != "" {
				name += " " + s.Pattern
			}
			if s.Parent != "" {
				where += " from " + s.Parent
			}
			switch s.Status {
			case "refused":
				refused++
				detail = s.Code
				if s.Capability != "" {
					detail += ", needs " + s.Capability
				}
			case "ok":
				opened++
				detail = s.Outline.summary()
			}
			fmt.Fprintf(stdout, "  %-8s %s  %s  %s\n", s.Status, name, where, detail)
		}
		fmt.Fprintf(stdout, "  %d opened, %d refused", opened, refused)
		if res.Unvisited > 0 {
			fmt.Fprintf(stdout, ", %d not visited (--max-screens)", res.Unvisited)
		}
		fmt.Fprintln(stdout)
	}
	inspectPrintPendingRealDevice(stdout, report.PendingRealDeviceChecks)
	if report.Failure != nil {
		fmt.Fprintf(stdout, "\nstopped: %s\n", report.Failure.describe())
	}
	return 0
}

func inspectPrintPendingRealDevice(out io.Writer, checks []RealDeviceCheck) {
	if len(checks) == 0 {
		return
	}
	fmt.Fprintln(out, "\npending real-device checks (unit/simulator runs cannot verify):")
	for _, check := range checks {
		fmt.Fprintf(out, "  %s: %s (%s)\n", check.Capability, check.Status, check.Reason)
	}
}

func pendingRealDeviceChecks(results []inspectResult) []RealDeviceCheck {
	seen := map[nativeui.Capability]bool{}
	for _, res := range results {
		for _, s := range res.Screens {
			if s.Capability != "" {
				seen[nativeui.Capability(s.Capability)] = true
			}
			if s.Outline != nil {
				for _, req := range s.Outline.Requires {
					seen[nativeui.Capability(req.Capability)] = true
				}
			}
		}
	}
	var out []RealDeviceCheck
	for _, capName := range slices.Sorted(maps.Keys(seen)) {
		spec, ok := nativeui.CapabilityInfo(capName)
		if !ok || spec.Verification != nativeui.VerifyRealDevice {
			continue
		}
		out = append(out, RealDeviceCheck{
			Capability: string(spec.Capability),
			Status:     "Pending real-device check",
			Reason:     spec.RealDeviceReason,
		})
	}
	return out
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

func (o *InspectOutline) summary() string {
	parts := []string{o.Content}
	count := func(name string, v int) {
		if v > 0 {
			parts = append(parts, name+"="+strconv.Itoa(v))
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
	count("rows", o.Rows)
	count("disabled", o.DisabledRows)
	fields := 0
	kinds := make([]string, 0, len(o.Fields))
	for kind, n := range o.Fields {
		fields += n
		kinds = append(kinds, kind+":"+strconv.Itoa(n))
	}
	sort.Strings(kinds)
	if fields > 0 {
		parts = append(parts, "fields="+strings.Join(kinds, ","))
	}
	for _, c := range []struct {
		k string
		v int
	}{{"required", o.RequiredFields}, {"filters", o.Filters}, {"actions", o.Actions}, {"tabs", o.Tabs}, {"components", o.Components}, {"images", o.Images}, {"attachments", o.Attachments}} {
		count(c.k, c.v)
	}
	for _, f := range []struct {
		k  string
		on bool
	}{{"progress", o.Progress && o.Content != "progress"}, {"protected", o.Protected}, {"live", o.Live}, {"draft", o.Draft}, {"search", o.Search}, {"selection", o.Selection}, {"paging", o.Paging}, {"refreshable", o.Refreshable}} {
		flag(f.k, f.on)
	}
	var needs []string
	for _, need := range o.Requires {
		text := need.Capability
		if need.AllowFallback {
			text += "~fallback"
		}
		needs = append(needs, text)
	}
	list("requires", needs)
	list("action-ids", o.ActionIDs)
	list("row-actions", o.RowActionIDs)
	list("destinations", o.Destinations)
	list("links", o.Links)
	count("links-omitted", o.LinksOmitted)
	return strings.Join(parts, " ")
}
