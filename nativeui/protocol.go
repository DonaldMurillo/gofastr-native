package nativeui

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/motion"
	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/video"
)

// ProtocolVersion identifies the compiled mobile command contract, not an app release.
const ProtocolVersion = 1

// Capability names a versioned presentation service, not a permission grant.
type Capability string

const (
	CapabilityNetwork         Capability = "network/v1"
	CapabilityLifecycle       Capability = "lifecycle/v1"
	CapabilityNavigation      Capability = "navigation/v1"
	CapabilityEditor          Capability = "editor/v1"
	CapabilityNumberField     Capability = "number-field/v1"
	CapabilityGrid            Capability = "grid/v1"
	CapabilityRichText        Capability = "rich-text/v1"
	CapabilitySecureTextField Capability = "secure-text-field/v1"
	CapabilitySectionedList   Capability = "sectioned-list/v1"
	CapabilitySlider          Capability = "slider/v1"
	CapabilityListReorder     Capability = "list-reorder/v1"
	CapabilityTable           Capability = "table/v1"
	CapabilityDrafts          Capability = "drafts/v1"
	CapabilityShare           Capability = "share/v1"
	CapabilityHaptics         Capability = "haptics/v1"
	CapabilitySheets          Capability = "sheets/v1"
	CapabilityAnnouncement    Capability = "announcement/v1"
	CapabilityPresentation    Capability = "presentation/v1"
	CapabilityFiles           Capability = "files/v1"
	CapabilityPDFPreview      Capability = "pdf-preview/v1"
	CapabilityPrint           Capability = "print/v1"
	CapabilityPhotos          Capability = "photos/v1"
	CapabilityCamera          Capability = "camera/v1"
	CapabilityNotifications   Capability = "notifications/v1"
	CapabilitySharing         Capability = "sharing/v1"
	CapabilityBluetoothLE     Capability = "bluetooth-le/v1"
	CapabilityNFC             Capability = "nfc/v1"
	// CapabilityBluetoothLEGATT confirms peer support for GATT under CapabilityBluetoothLE.
	CapabilityBluetoothLEGATT Capability = "bluetooth-le-gatt/v1"
	CapabilityBrowser         Capability = "browser/v1"
	CapabilityClipboard       Capability = "clipboard/v1"
	CapabilityDeviceInfo      Capability = "deviceinfo/v1"
	CapabilityOpenURL         Capability = "open-url/v1"
	CapabilitySystemHandoff   Capability = "system-handoff/v1"
	CapabilityAppSettings     Capability = "app-settings/v1"
	CapabilityKeepAwake       Capability = "keep-awake/v1"
	CapabilityAudio           Capability = "audio/v1"
	CapabilityMediaControls   Capability = "media-controls/v1"
	CapabilityLive            Capability = "live/v1"
	CapabilityMotion          Capability = "motion/v1"
	CapabilityProgress        Capability = "progress/v1"
	CapabilityStatusBar       Capability = "status-bar/v1"
	CapabilityIncomingShares  Capability = "incoming-shares/v1"
	CapabilitySecureStorage   Capability = "secure-storage/v1"
	CapabilityLocation        Capability = "location/v1"
	CapabilityWidgets         Capability = "widgets/v1"
	CapabilityWidgetActions   Capability = "widget-actions/v1"
	CapabilityQuickActions    Capability = "quick-actions/v1"
	CapabilitySpotlight       Capability = "spotlight/v1"
	CapabilityContacts        Capability = "contacts/v1"
	CapabilityScanner         Capability = "scanner/v1"
	CapabilityOCR             Capability = "ocr/v1"
	CapabilityAR              Capability = "ar/v1"
	CapabilityIAP             Capability = "iap/v1"
	CapabilityPrivacy         Capability = "privacy/v1"
	CapabilitySignInWithApple Capability = "sign-in-with-apple/v1"
	CapabilityOAuthWebLogin   Capability = "oauth-web-login/v1"
	CapabilityPasskeys        Capability = "passkeys/v1"
	CapabilityCalendar        Capability = "calendar/v1"
	// CapabilityBackgroundRefresh schedules periodic work while the app is closed.
	CapabilityBackgroundRefresh Capability = "background-refresh/v1"
	// CapabilityBackgroundJobs schedules independently named work.
	CapabilityBackgroundJobs Capability = "background-jobs/v1"
	CapabilityPush           Capability = "push/v1"
)

// CapabilityRepeatingNotifications supports opt-in schedules with a fixed repeat interval.
const CapabilityRepeatingNotifications Capability = "repeating-notifications/v1"

// CapabilityNotificationActions supports bounded action buttons on local reminders.
const CapabilityNotificationActions Capability = "notification-actions/v1"

// CapabilityScreenOrientation allows the foreground screen to request an app orientation.
const CapabilityScreenOrientation Capability = "screen-orientation/v1"

const (
	CapabilityTextToSpeech      Capability = "text-to-speech/v1"
	CapabilitySpeechRecognition Capability = "speech-recognition/v1"
	CapabilitySpeechPolicy      Capability = "speech-policy/v1"
	CapabilityWindowBrightness  Capability = "window-brightness/v1"
	CapabilityVideo             Capability = "video/v1"
)

// CapabilitySecondaryWindows lets a screen open a declared route in another window.
const CapabilitySecondaryWindows Capability = "secondary-windows/v1"

// CapabilityViewport identifies renderers that report the logical size and
// layout class of the window showing their screens. Once negotiated, renderers
// send a Viewport with open and open-collection, and a "viewport" command when
// the window is resized or rotated. Hello.Viewport is retained for callers
// that send an initial viewport with hello.
const CapabilityViewport Capability = "viewport/v1"

// CapabilityStoreReview hands off a review request for the running app to the OS or store.
const CapabilityStoreReview Capability = "store-review/v1"

// Support distinguishes a service from an explicitly disclosed fallback.
type Support string

const (
	SupportAvailable   Support = "available"
	SupportFallback    Support = "fallback"
	SupportUnavailable Support = "unavailable"
)

// Requirement makes a screen's nonoptional presentation needs explicit.
type Requirement struct {
	Capability    Capability `json:"capability"`
	AllowFallback bool       `json:"allowFallback,omitempty"`
}

// Hello advertises facts supplied by a compiled renderer at startup.
type Hello struct {
	Minimum      int                    `json:"minimum"`
	Maximum      int                    `json:"maximum"`
	Renderer     string                 `json:"renderer"`
	Capabilities map[Capability]Support `json:"capabilities"`
	// Operations lists the operations or modes implemented for each reported
	// capability. A missing entry means the renderer gave no operation details.
	Operations map[Capability][]string `json:"operations,omitempty"`
	// Components names compiled rendering adapters. A runtime negotiates
	// only the adapters whose component libraries the app registers.
	Components []string `json:"components,omitempty"`
	// Viewport is the window's size when the renderer connects. It
	// requires CapabilityViewport.
	Viewport *Viewport `json:"viewport,omitempty"`
}

// Contract records the negotiated version and renderer services for one connection.
type Contract struct {
	Version      int                    `json:"version"`
	Renderer     string                 `json:"renderer"`
	Capabilities map[Capability]Support `json:"capabilities"`
	// Operations contains the renderer's optional operation and mode details.
	Operations map[Capability][]string `json:"operations,omitempty"`
}

// maxHelloCapabilities bounds a renderer's hello. It leaves room for every
// built-in capability plus those that compiled extensions add.
const maxHelloCapabilities = 128

// Negotiate rejects incompatible compiled peers instead of silently changing renderers.
func Negotiate(hello Hello) (Contract, error) {
	return negotiate(hello, knownCapability)
}

func negotiate(hello Hello, allowed func(Capability) bool) (Contract, error) {
	if hello.Minimum < 1 || hello.Maximum < hello.Minimum || hello.Minimum > ProtocolVersion || hello.Maximum < ProtocolVersion {
		return Contract{}, errors.New("nativeui: incompatible mobile protocol")
	}
	if !knownRenderer(hello.Renderer) {
		return Contract{}, errors.New("nativeui: unknown renderer")
	}
	if len(hello.Capabilities) > maxHelloCapabilities {
		return Contract{}, errors.New("nativeui: too many capabilities")
	}
	contract := Contract{Version: ProtocolVersion, Renderer: hello.Renderer, Capabilities: make(map[Capability]Support)}
	for capability, support := range hello.Capabilities {
		if !allowed(capability) || (support != SupportAvailable && support != SupportFallback && support != SupportUnavailable) {
			return Contract{}, fmt.Errorf("nativeui: invalid capability %q", capability)
		}
		contract.Capabilities[capability] = support
	}
	if len(hello.Operations) > len(contract.Capabilities) {
		return Contract{}, errors.New("nativeui: too many operation groups")
	}
	if len(hello.Operations) > 0 {
		contract.Operations = make(map[Capability][]string, len(hello.Operations))
	}
	for _, capability := range slices.Sorted(maps.Keys(hello.Operations)) {
		operations := hello.Operations[capability]
		support := contract.Capabilities[capability]
		if (support != SupportAvailable && support != SupportFallback) || len(operations) == 0 || len(operations) > 32 {
			return Contract{}, fmt.Errorf("nativeui: invalid operations for capability %q", capability)
		}
		seen := make(map[string]bool, len(operations))
		for _, operation := range operations {
			if !validOperationName(operation) || seen[operation] {
				return Contract{}, fmt.Errorf("nativeui: invalid operation for capability %q", capability)
			}
			seen[operation] = true
		}
		if capability == CapabilityBluetoothLE && contract.Capabilities[CapabilityBluetoothLEGATT] != SupportAvailable {
			if seen[bluetoothle.Scan] {
				contract.Operations[capability] = []string{bluetoothle.Scan}
			}
		} else {
			contract.Operations[capability] = slices.Clone(operations)
		}
	}
	if contract.OperationSupport(CapabilityFiles, FileDropOperation) != SupportUnavailable &&
		contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		return Contract{}, errors.New("nativeui: file drop requires streamed files")
	}
	if contract.OperationSupport(CapabilityFiles, FileMultiImportOperation) != SupportUnavailable &&
		contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		return Contract{}, errors.New("nativeui: multi-file import requires streamed files")
	}
	if contract.OperationSupport(CapabilityFiles, FileBookmarkOperation) != SupportUnavailable &&
		contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		return Contract{}, errors.New("nativeui: document bookmarks require streamed files")
	}
	if contract.OperationSupport(CapabilityFiles, FileDocumentScanOperation) != SupportUnavailable &&
		contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		return Contract{}, errors.New("nativeui: document scanning requires streamed files")
	}
	if ops := contract.Operations[CapabilityMediaControls]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case "publish", "clear", "observe-controls":
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityMediaControls)
			}
		}
	}
	if ops := contract.Operations[CapabilityVideo]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case video.PlayLocal, video.PlayStream, video.Seek, video.PictureInPicture:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityVideo)
			}
		}
	}
	if ops := contract.Operations[CapabilityMotion]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case motion.Accelerometer, motion.Gyroscope, motion.Compass, motion.Barometer, motion.Steps:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityMotion)
			}
		}
	}
	if ops := contract.Operations[CapabilityLocation]; len(ops) > 0 {
		for _, operation := range ops {
			switch location.Operation(operation) {
			case location.Status, location.Authorize, location.Current, location.Track,
				location.RegisterGeofence, location.RemoveGeofence, location.ListGeofences, location.ObserveGeofences,
				location.AuthorizeBackground, location.StartBackground, location.StopBackground, location.ObserveBackground:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityLocation)
			}
		}
	}
	if ops := contract.Operations[CapabilitySharing]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilitySharing)
			}
		}
	}
	if ops := contract.Operations[CapabilityNFC]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case nfc.ReadNDEF, nfc.WriteNDEF:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityNFC)
			}
		}
	}
	if ops := contract.Operations[CapabilityPhotos]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case photos.PickLibrary, photos.Save, photos.PickMedia:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityPhotos)
			}
		}
	}
	if contract.OperationSupport(CapabilityPhotos, photos.PickMedia) != SupportUnavailable &&
		contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		return Contract{}, errors.New("nativeui: media pick requires streamed files")
	}
	if ops := contract.Operations[CapabilityAudio]; len(ops) > 0 {
		for _, operation := range ops {
			switch operation {
			case audio.Record, audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute:
			default:
				return Contract{}, fmt.Errorf("nativeui: invalid operation %q for capability %q", operation, CapabilityAudio)
			}
		}
	}
	if contract.OperationSupport(CapabilityFiles, FileFolderImportOperation) != SupportUnavailable &&
		contract.OperationSupport(CapabilityFiles, FileStreamOperation) != SupportAvailable {
		return Contract{}, errors.New("nativeui: folder import requires streamed files")
	}
	if err := contract.Check([]Requirement{{Capability: CapabilityNavigation}, {Capability: CapabilityEditor}}); err != nil {
		return Contract{}, err
	}
	return contract, nil
}

func validOperationName(name string) bool {
	if len(name) == 0 || len(name) > 64 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, c := range name {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// OperationSupport reports support for an advertised operation or mode.
// An unlisted operation returns SupportUnavailable, including with older
// renderers that advertise the capability alone. Use Operations to tell if a
// renderer supplied details. Permission and OS outcomes are reported by the
// service when it runs.
func (contract Contract) OperationSupport(capability Capability, operation string) Support {
	if support := contract.Capabilities[capability]; (support == SupportAvailable || support == SupportFallback) && slices.Contains(contract.Operations[capability], operation) {
		return support
	}
	return SupportUnavailable
}

func (contract Contract) clone() Contract {
	contract.Capabilities = maps.Clone(contract.Capabilities)
	contract.Operations = maps.Clone(contract.Operations)
	for capability, operations := range contract.Operations {
		contract.Operations[capability] = slices.Clone(operations)
	}
	return contract
}

// Check verifies required services before mounting a screen.
func (contract Contract) Check(requirements []Requirement) error {
	for _, requirement := range requirements {
		support := contract.Capabilities[requirement.Capability]
		if support != SupportAvailable && !(support == SupportFallback && requirement.AllowFallback) {
			return fmt.Errorf("nativeui: required capability %q is unavailable", requirement.Capability)
		}
	}
	return nil
}

func knownCapability(capability Capability) bool {
	return builtinCapabilities[capability]
}

// BuiltinCapabilities returns the protocol's built-in capability names in
// alphabetical order. An app may also register names through extensions.
func BuiltinCapabilities() []Capability {
	return slices.Sorted(maps.Keys(builtinCapabilities))
}

var builtinCapabilities = map[Capability]bool{
	CapabilitySpeechPolicy: true,
	CapabilityAnnouncement: true, CapabilityAppSettings: true, CapabilityAR: true, CapabilityAudio: true, CapabilityBackgroundRefresh: true, CapabilityBackgroundJobs: true,
	CapabilityBluetoothLE: true, CapabilityBluetoothLEGATT: true, CapabilityBrowser: true, CapabilityCalendar: true, CapabilityCamera: true, CapabilityClipboard: true,
	CapabilityContacts: true, CapabilityDeviceInfo: true, CapabilityDrafts: true, CapabilityEditor: true,
	CapabilityFiles: true, CapabilityGrid: true, CapabilityHaptics: true, CapabilityIAP: true, CapabilityIncomingShares: true, CapabilityKeepAwake: true,
	CapabilityLifecycle: true, CapabilityLive: true, CapabilityLocation: true, CapabilityMediaControls: true, CapabilityMotion: true, CapabilityNavigation: true, CapabilityNetwork: true, CapabilityNFC: true,
	CapabilityListReorder:   true,
	CapabilityNotifications: true, CapabilityNotificationActions: true, CapabilityNumberField: true, CapabilitySectionedList: true, CapabilityOAuthWebLogin: true, CapabilityOCR: true, CapabilityOpenURL: true, CapabilityPasskeys: true, CapabilityPhotos: true,
	CapabilityPDFPreview: true, CapabilityPresentation: true, CapabilityPrint: true, CapabilityPrivacy: true, CapabilityProgress: true, CapabilityPush: true, CapabilityQuickActions: true, CapabilityRepeatingNotifications: true, CapabilityRichText: true, CapabilityScanner: true,
	CapabilityScreenOrientation: true, CapabilitySecondaryWindows: true, CapabilitySecureStorage: true, CapabilitySecureTextField: true, CapabilityShare: true, CapabilitySharing: true, CapabilitySheets: true,
	CapabilitySignInWithApple: true, CapabilitySlider: true, CapabilitySpeechRecognition: true, CapabilitySpotlight: true, CapabilityStatusBar: true, CapabilityStoreReview: true, CapabilitySystemHandoff: true, CapabilityTable: true, CapabilityTextToSpeech: true, CapabilityVideo: true, CapabilityView: true, CapabilityViewPatch: true, CapabilityViewport: true, CapabilityWidgets: true, CapabilityWidgetActions: true,
	CapabilityWindowBrightness: true,
}

// EffectStatus describes an observed platform outcome, including user cancellation.
type EffectStatus string

const (
	EffectCompleted   EffectStatus = "completed"
	EffectCancelled   EffectStatus = "cancelled"
	EffectUnsupported EffectStatus = "unsupported"
	EffectDenied      EffectStatus = "denied"
	EffectFailed      EffectStatus = "failed"
)

// EffectReceipt acknowledges a local effect. It does not promise exactly-once OS delivery.
type EffectReceipt struct {
	ID         string       `json:"id"`
	Capability Capability   `json:"capability"`
	Status     EffectStatus `json:"status"`
	Message    string       `json:"message,omitempty"`
}

// knownRenderer names the compiled renderers that speak this protocol:
// UIKit on iOS, Android, the WebView host, AppKit on macOS, Win32 on
// Windows, GTK on Linux, the GPU desktop window (render/desktop) and the
// terminal renderer (render/tui).
func knownRenderer(renderer string) bool {
	switch renderer {
	case "uikit", "android", "webview", "appkit", "win32", "gtk", "gpu", "tui":
		return true
	}
	return false
}
