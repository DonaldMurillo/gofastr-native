package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/handoff"
	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/jobs"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
	"github.com/DonaldMurillo/gofastr-native/device/passkeys"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/device/refresh"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharein"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
	"github.com/DonaldMurillo/gofastr-native/device/storereview"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// ServiceRequest is one immutable, explicitly initiated device operation.
type ServiceRequest struct {
	Network        *network.Request             `json:"network,omitempty"`
	DeviceInfo     *deviceinfo.Request          `json:"deviceInfo,omitempty"`
	Brightness     *brightness.Request          `json:"brightness,omitempty"`
	Push           *push.Request                `json:"push,omitempty"`
	BluetoothLE    *bluetoothle.Request         `json:"bluetoothLE,omitempty"`
	NFC            *nfc.Request                 `json:"nfc,omitempty"`
	Browser        *browser.Request             `json:"browser,omitempty"`
	Contacts       *contacts.Request            `json:"contacts,omitempty"`
	ID             string                       `json:"id"`
	Notification   *notifications.Request       `json:"notification,omitempty"`
	Share          *sharing.Request             `json:"share,omitempty"`
	Print          *PrintRequest                `json:"print,omitempty"`
	SavePhoto      *photos.SaveRequest          `json:"savePhoto,omitempty"`
	Clipboard      *sharing.Clipboard           `json:"clipboard,omitempty"`
	OpenURL        *links.Open                  `json:"openURL,omitempty"`
	Handoff        *handoff.Request             `json:"handoff,omitempty"`
	AppSettings    *settings.Request            `json:"appSettings,omitempty"`
	KeepAwake      *keepawake.Request           `json:"keepAwake,omitempty"`
	Audio          *audio.Request               `json:"audio,omitempty"`
	AudioRoute     *audio.RouteSelectionRequest `json:"audioRoute,omitempty"`
	MediaControls  *mediacontrols.Request       `json:"mediaControls,omitempty"`
	Speech         *speech.Request              `json:"speech,omitempty"`
	StatusBar      *statusbar.Request           `json:"statusBar,omitempty"`
	StoreReview    *storereview.Request         `json:"storeReview,omitempty"`
	Orientation    *orientation.Request         `json:"orientation,omitempty"`
	IncomingShare  *sharein.Request             `json:"incomingShare,omitempty"`
	Calendar       *calendar.Request            `json:"calendar,omitempty"`
	SecureStorage  *securestore.Request         `json:"secureStorage,omitempty"`
	Location       *location.Request            `json:"location,omitempty"`
	Widget         *widgets.Request             `json:"widget,omitempty"`
	Scan           *scanner.Request             `json:"scan,omitempty"`
	OCR            *ocr.Request                 `json:"ocr,omitempty"`
	AR             *ar.Request                  `json:"ar,omitempty"`
	Authentication *authentication.Request      `json:"authentication,omitempty"`
	Passkey        *passkeys.Request            `json:"passkey,omitempty"`
	Refresh        *refresh.Request             `json:"refresh,omitempty"`
	BackgroundJob  *jobs.Request                `json:"backgroundJob,omitempty"`
	IAP            *iap.Request                 `json:"iap,omitempty"`
	// Extension asks a registered service extension to do its work. The
	// library's typed Go helper builds the operation; see extension.ServiceKind.
	Extension *extension.ServiceOperation `json:"extension,omitempty"`
	Commit    bool                        `json:"commit,omitempty"`
}

// ServiceResult is an observed OS outcome, not permission to repeat an operation.
type ServiceResult struct {
	Network        *network.Result             `json:"network,omitempty"`
	DeviceInfo     *deviceinfo.Result          `json:"deviceInfo,omitempty"`
	Push           *push.State                 `json:"push,omitempty"`
	BluetoothLE    *bluetoothle.Result         `json:"bluetoothLE,omitempty"`
	NFC            *nfc.Result                 `json:"nfc,omitempty"`
	Contacts       *contacts.Selection         `json:"contacts,omitempty"`
	Status         EffectStatus                `json:"status"`
	Message        string                      `json:"message,omitempty"`
	Permission     string                      `json:"permission,omitempty"`
	AppSettings    *settings.Result            `json:"appSettings,omitempty"`
	Identifier     string                      `json:"identifier,omitempty"`
	File           *files.Document             `json:"file,omitempty"`
	DurationMillis int                         `json:"durationMillis,omitempty"`
	Transcript     string                      `json:"transcript,omitempty"`
	IncomingShare  *sharein.Item               `json:"incomingShare,omitempty"`
	Calendar       *calendar.Result            `json:"calendar,omitempty"`
	SecureStorage  *securestore.Result         `json:"secureStorage,omitempty"`
	Location       *location.Result            `json:"location,omitempty"`
	Widget         *widgets.State              `json:"widget,omitempty"`
	Scan           *scanner.Result             `json:"scan,omitempty"`
	OCR            *ocr.Result                 `json:"ocr,omitempty"`
	AR             *ar.Result                  `json:"ar,omitempty"`
	Authentication *authentication.Result      `json:"authentication,omitempty"`
	Passkey        *passkeys.Result            `json:"passkey,omitempty"`
	Refresh        *refresh.State              `json:"refresh,omitempty"`
	BackgroundJob  *jobs.State                 `json:"backgroundJob,omitempty"`
	IAP            *iap.Result                 `json:"iap,omitempty"`
	StoreReview    *storereview.Result         `json:"storeReview,omitempty"`
	AudioRoute     *audio.RouteSelectionResult `json:"audioRoute,omitempty"`
	// Extension is a completed service extension's JSON result, already
	// checked by the library's AcceptService. Decode it with the library's
	// typed helper.
	Extension string `json:"extension,omitempty"`

	// Clipboard is present only after a completed read.
	Clipboard *sharing.ClipboardResult `json:"clipboard,omitempty"`
	// SavePhoto is present only after a completed photo-library save.
	SavePhoto *photos.SaveResult `json:"savePhoto,omitempty"`

	// MediaControls is available after a supported background publication completes.
	MediaControls *MediaControlsPublication `json:"-"`
	// MediaControlsID is the renderer's opaque session identifier.
	MediaControlsID string `json:"mediaControlsId,omitempty"`

	SpeechCapabilities *speech.Capabilities `json:"speechCapabilities,omitempty"`
}

// ServiceRespond receives every validated outcome, including cancellation.
// Only completed results may carry device content. Incoming shares remain in
// their inbox until a separate explicit acknowledgement.
type ServiceRespond func(context.Context, Request, ServiceResult) (Result, error)

// Validate checks the operation without invoking application or platform code.
func (request ServiceRequest) Validate() error {
	operations := 0
	for _, present := range []bool{request.Network != nil, request.DeviceInfo != nil, request.Brightness != nil, request.Push != nil, request.BluetoothLE != nil, request.NFC != nil, request.Browser != nil, request.Contacts != nil, request.Notification != nil, request.Share != nil, request.Print != nil, request.SavePhoto != nil, request.Clipboard != nil, request.OpenURL != nil, request.Handoff != nil, request.AppSettings != nil, request.KeepAwake != nil, request.Audio != nil, request.AudioRoute != nil, request.MediaControls != nil, request.Speech != nil, request.StatusBar != nil, request.StoreReview != nil, request.Orientation != nil, request.IncomingShare != nil, request.SecureStorage != nil, request.Widget != nil, request.Location != nil, request.Scan != nil, request.OCR != nil, request.AR != nil, request.Authentication != nil, request.Passkey != nil, request.Calendar != nil, request.Refresh != nil, request.BackgroundJob != nil, request.IAP != nil, request.Extension != nil} {
		if present {
			operations++
		}
	}
	if !behavior.SafeToken(request.ID) || operations != 1 {
		return errors.New("nativeui: exactly one named device service is required")
	}
	switch {
	case request.Network != nil:
		return request.Network.Validate()
	case request.DeviceInfo != nil:
		return request.DeviceInfo.Validate()
	case request.Brightness != nil:
		if request.Commit {
			return errors.New("nativeui: window brightness cannot commit editor state")
		}
		return request.Brightness.Validate()
	case request.BluetoothLE != nil:
		if request.Commit {
			return errors.New("nativeui: Bluetooth LE cannot commit editor state")
		}
		return request.BluetoothLE.Validate()
	case request.NFC != nil:
		if request.Commit {
			return errors.New("nativeui: NFC cannot commit editor state")
		}
		return request.NFC.Validate()
	case request.Browser != nil:
		return request.Browser.Validate()
	case request.Contacts != nil:
		return request.Contacts.Validate()
	case request.Scan != nil:
		return request.Scan.Validate()
	case request.OCR != nil:
		return request.OCR.Validate()
	case request.AR != nil:
		return request.AR.Validate()
	case request.Push != nil:
		return request.Push.Validate()
	case request.Notification != nil:
		return request.Notification.Validate()
	case request.Share != nil:
		if len(request.Share.StreamFiles) != 0 && request.Commit {
			return errors.New("nativeui: streamed file sharing cannot commit editor state")
		}
		return request.Share.Validate()
	case request.Print != nil:
		if request.Commit {
			return errors.New("nativeui: printing cannot commit editor state")
		}
		return request.Print.Validate()
	case request.SavePhoto != nil:
		if request.Commit {
			return errors.New("nativeui: photo save cannot commit editor state")
		}
		return request.SavePhoto.Validate()
	case request.Clipboard != nil:
		return request.Clipboard.Validate()
	case request.OpenURL != nil:
		return request.OpenURL.Validate()
	case request.Handoff != nil:
		if request.Commit {
			return errors.New("nativeui: a system handoff cannot commit an editor")
		}
		return request.Handoff.Validate()
	case request.AppSettings != nil:
		return request.AppSettings.Validate()
	case request.KeepAwake != nil:
		return nil
	case request.IncomingShare != nil:
		return request.IncomingShare.Validate()
	case request.SecureStorage != nil:
		return request.SecureStorage.Validate()
	case request.Calendar != nil:
		return request.Calendar.Validate()
	case request.Widget != nil:
		if hasWidgetActions(&request) && request.Commit {
			return errors.New("nativeui: widget actions cannot commit editor state")
		}
		return request.Widget.Validate()
	case request.Location != nil:
		if request.Location.IsGeofence() && request.Commit {
			return errors.New("nativeui: geofence operations cannot commit editor state")
		}
		if request.Location.IsBackground() && request.Commit {
			return errors.New("nativeui: background location operations cannot commit editor state")
		}
		return request.Location.Validate()
	case request.Authentication != nil:
		return request.Authentication.Validate()
	case request.Passkey != nil:
		if request.Commit {
			return errors.New("nativeui: passkey requests cannot commit editor state")
		}
		return request.Passkey.Validate()
	case request.Refresh != nil:
		return request.Refresh.Validate()
	case request.BackgroundJob != nil:
		return request.BackgroundJob.Validate()
	case request.IAP != nil:
		return request.IAP.Validate()
	case request.Speech != nil:
		return request.Speech.Validate()
	case request.StatusBar != nil:
		if request.Commit {
			return errors.New("nativeui: status-bar appearance cannot commit editor state")
		}
		return request.StatusBar.Validate()
	case request.MediaControls != nil:
		if request.Commit {
			return errors.New("nativeui: media controls cannot commit editor state")
		}
		return request.MediaControls.Validate()
	case request.StoreReview != nil:
		if request.Commit {
			return errors.New("nativeui: store review cannot commit editor state")
		}
		return request.StoreReview.Validate()
	case request.Orientation != nil:
		if request.Commit {
			return errors.New("nativeui: orientation cannot commit editor state")
		}
		return request.Orientation.Validate()
	case request.Extension != nil:
		if len(request.Extension.Payload) == 0 || len(request.Extension.Payload) > extension.MaxPayload || !json.Valid([]byte(request.Extension.Payload)) || !strings.HasPrefix(strings.TrimSpace(request.Extension.Payload), "{") {
			return errors.New("nativeui: a service extension payload must be a JSON object of at most 8 KiB")
		}
		return nil
	case request.AudioRoute != nil:
		if request.Commit {
			return errors.New("nativeui: audio route selection cannot commit editor state")
		}
		return request.AudioRoute.Validate()
	default:
		return request.Audio.Validate()
	}
}

func (request ServiceRequest) capability() Capability {
	switch {
	case request.Network != nil:
		return CapabilityNetwork
	case request.DeviceInfo != nil:
		return CapabilityDeviceInfo
	case request.Brightness != nil:
		return CapabilityWindowBrightness
	case request.BluetoothLE != nil:
		return CapabilityBluetoothLE
	case request.NFC != nil:
		return CapabilityNFC
	case request.Browser != nil:
		return CapabilityBrowser
	case request.Contacts != nil:
		return CapabilityContacts
	case request.Scan != nil:
		return CapabilityScanner
	case request.OCR != nil:
		return CapabilityOCR
	case request.AR != nil:
		return CapabilityAR
	case request.Push != nil:
		return CapabilityPush
	case request.Notification != nil:
		if len(request.Notification.Actions) > 0 {
			return CapabilityNotificationActions
		}
		if request.Notification.Repeat != "" {
			return CapabilityRepeatingNotifications
		}
		return CapabilityNotifications
	case request.Share != nil:
		return CapabilitySharing
	case request.Print != nil:
		return CapabilityPrint
	case request.SavePhoto != nil:
		return CapabilityPhotos
	case request.Orientation != nil:
		return CapabilityScreenOrientation
	case request.Clipboard != nil:
		return CapabilityClipboard
	case request.OpenURL != nil:
		return CapabilityOpenURL
	case request.Handoff != nil:
		return CapabilitySystemHandoff
	case request.AppSettings != nil:
		return CapabilityAppSettings
	case request.KeepAwake != nil:
		return CapabilityKeepAwake
	case request.IncomingShare != nil:
		return CapabilityIncomingShares
	case request.SecureStorage != nil:
		return CapabilitySecureStorage
	case request.Calendar != nil:
		return CapabilityCalendar
	case request.Widget != nil:
		if hasWidgetActions(&request) {
			return CapabilityWidgetActions
		}
		return CapabilityWidgets
	case request.Location != nil:
		return CapabilityLocation
	case request.Authentication != nil:
		if request.Authentication.Operation == authentication.Apple {
			return CapabilitySignInWithApple
		}
		return CapabilityOAuthWebLogin
	case request.Passkey != nil:
		return CapabilityPasskeys
	case request.Refresh != nil:
		return CapabilityBackgroundRefresh
	case request.BackgroundJob != nil:
		return CapabilityBackgroundJobs
	case request.IAP != nil:
		return CapabilityIAP
	case request.Speech != nil:
		if request.Speech.IsStatus() {
			return CapabilitySpeechPolicy
		}
		if request.Speech.Operation == speech.Speak {
			return CapabilityTextToSpeech
		}
		return CapabilitySpeechRecognition
	case request.StatusBar != nil:
		return CapabilityStatusBar
	case request.MediaControls != nil:
		return CapabilityMediaControls
	case request.StoreReview != nil:
		return CapabilityStoreReview
	case request.Extension != nil:
		return Capability(request.Extension.Name)
	case request.AudioRoute != nil:
		return CapabilityAudio
	default:
		return CapabilityAudio
	}
}

func (request ServiceRequest) accept(outcome ServiceResult) error {
	if request.Orientation != nil && outcome.Permission != "" {
		return errors.New("nativeui: orientation outcomes cannot report permission")
	}
	if request.Brightness != nil && outcome.Permission != "" {
		return errors.New("nativeui: window brightness has no permission result")
	}
	if request.Passkey != nil && outcome.Permission != "" {
		return errors.New("nativeui: passkey outcomes cannot report permission")
	}
	if request.MediaControls != nil && outcome.Permission != "" {
		return errors.New("nativeui: media controls cannot report permission")
	}
	if outcome.MediaControlsID != "" && (request.MediaControls == nil ||
		request.MediaControls.Operation != mediacontrols.Publish || !request.MediaControls.BackgroundAudio ||
		request.MediaControls.State == mediacontrols.StateStopped || outcome.Status != EffectCompleted ||
		!uitext.Plain(outcome.MediaControlsID, 64)) {
		return errors.New("nativeui: unexpected media controls publication")
	}
	if request.StoreReview != nil && outcome.Permission != "" {
		return errors.New("nativeui: store review outcomes cannot report permission")
	}
	if outcome.StoreReview != nil && (request.StoreReview == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected store review content")
	}
	if request.AudioRoute != nil && outcome.Permission != "" {
		return errors.New("nativeui: audio route selection outcomes cannot report permission")
	}
	if outcome.AudioRoute != nil && (request.AudioRoute == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected audio route selection content")
	}
	if outcome.BackgroundJob != nil && (request.BackgroundJob == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected background job content")
	}
	clipboardRead := request.Clipboard != nil && request.Clipboard.IsRead()
	if outcome.Clipboard != nil && (!clipboardRead || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: only a completed clipboard read may return content")
	}
	if outcome.SavePhoto != nil && (request.SavePhoto == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected photo save content")
	}
	if outcome.AppSettings != nil && (request.AppSettings == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected app settings handoff")
	}
	if request.AppSettings != nil && outcome.Permission != "" {
		return errors.New("nativeui: opening app settings cannot report a permission state")
	}
	if outcome.SpeechCapabilities != nil && (request.Speech == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unrelated or unsuccessful speech capabilities")
	}
	if outcome.Transcript != "" && (request.Speech == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: only successful speech recognition may return a transcript")
	}
	if outcome.Extension != "" && (request.Extension == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: only a completed service extension may return a result")
	}
	if outcome.Network != nil && (request.Network == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unrelated or unsuccessful network content")
	}
	if outcome.DeviceInfo != nil && request.DeviceInfo == nil {
		return errors.New("nativeui: service result contains unrelated device content")
	}
	if outcome.DeviceInfo != nil && outcome.Status != EffectCompleted {
		return errors.New("nativeui: unsuccessful service cannot return device content")
	}
	if outcome.Location != nil && (request.Location == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected location content")
	}
	if request.Location != nil && outcome.Permission != "" && !location.ValidPermission(location.Permission(outcome.Permission)) {
		return errors.New("nativeui: invalid location permission")
	}
	if outcome.Scan != nil && (request.Scan == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected scanner content")
	}
	if outcome.BluetoothLE != nil && (request.BluetoothLE == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected Bluetooth LE content")
	}
	if outcome.NFC != nil && (request.NFC == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected NFC content")
	}
	if request.NFC != nil && outcome.Permission != "" {
		return errors.New("nativeui: NFC outcomes cannot report permission")
	}
	if outcome.OCR != nil && (request.OCR == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected recognized text")
	}
	if outcome.AR != nil && (request.AR == nil || outcome.Status != EffectCompleted) {
		return errors.New("nativeui: unexpected AR content")
	}
	if outcome.Push != nil && request.Push == nil {
		return errors.New("nativeui: service result contains unrelated device content")
	}
	if outcome.Push != nil && outcome.Status != EffectCompleted {
		return errors.New("nativeui: unsuccessful service cannot return device content")
	}
	if (outcome.Calendar != nil && request.Calendar == nil) || (outcome.Contacts != nil && request.Contacts == nil) || (outcome.IncomingShare != nil && request.IncomingShare == nil) || (outcome.SecureStorage != nil && request.SecureStorage == nil) || (outcome.Widget != nil && request.Widget == nil) || (outcome.Authentication != nil && request.Authentication == nil) || (outcome.Passkey != nil && request.Passkey == nil) || (outcome.Refresh != nil && request.Refresh == nil) || (outcome.IAP != nil && request.IAP == nil) {
		return errors.New("nativeui: service result contains unrelated device content")
	}
	if outcome.Status != EffectCompleted && (outcome.Contacts != nil || outcome.IncomingShare != nil || outcome.SecureStorage != nil || outcome.Widget != nil || outcome.Authentication != nil || outcome.Passkey != nil || outcome.Calendar != nil || outcome.Refresh != nil || outcome.IAP != nil) {
		return errors.New("nativeui: unsuccessful service cannot return device content")
	}
	for _, text := range []string{outcome.Message, outcome.Permission, outcome.Identifier} {
		if !uitext.Plain(text, 512) {
			return errors.New("nativeui: invalid service outcome text")
		}
	}
	if outcome.Identifier != "" && (request.Notification == nil || outcome.Identifier != request.Notification.Identifier) {
		return errors.New("nativeui: service result has a different reminder identifier")
	}
	if request.Handoff != nil && outcome.Permission != "" {
		return errors.New("nativeui: a system handoff does not report permission state")
	}
	switch outcome.Status {
	case EffectCompleted:
		if request.AppSettings != nil && (outcome.AppSettings == nil || !outcome.AppSettings.HandedOff) {
			return errors.New("nativeui: a completed app settings request requires handoff confirmation")
		}
		if clipboardRead {
			if outcome.Clipboard == nil {
				return errors.New("nativeui: a completed clipboard read requires content")
			}
			if err := request.Clipboard.Accept(*outcome.Clipboard); err != nil {
				return err
			}
		}
		if request.Extension != nil && outcome.Extension == "" {
			return errors.New("nativeui: a completed service extension must return a result")
		}
		if request.Network != nil {
			if outcome.Network == nil {
				return errors.New("nativeui: network result is required")
			}
			if err := request.Network.Accept(*outcome.Network); err != nil {
				return err
			}
		}
		if request.DeviceInfo != nil {
			if outcome.DeviceInfo == nil {
				return errors.New("nativeui: device info result is required")
			}
			if err := request.DeviceInfo.Accept(*outcome.DeviceInfo); err != nil {
				return err
			}
		}
		if request.Contacts != nil {
			if err := request.Contacts.Accept(outcome.Contacts); err != nil {
				return err
			}
		}
		if request.Location != nil {
			if outcome.Location == nil {
				return errors.New("nativeui: location result is required")
			}
			if err := request.Location.Accept(*outcome.Location); err != nil {
				return err
			}
		}
		if request.Scan != nil {
			if outcome.Scan == nil {
				return errors.New("nativeui: scanner result is required")
			}
			if err := request.Scan.Accept(*outcome.Scan); err != nil {
				return err
			}
		}
		if request.BluetoothLE != nil {
			result := outcome.BluetoothLE
			if result == nil && (request.BluetoothLE.Operation == bluetoothle.Disconnect || request.BluetoothLE.Operation == bluetoothle.Write) {
				result = &bluetoothle.Result{}
			}
			if result == nil {
				return errors.New("nativeui: Bluetooth LE result is required")
			}
			if err := request.BluetoothLE.Accept(*result); err != nil {
				return err
			}
		}
		if request.NFC != nil {
			if outcome.NFC == nil {
				return errors.New("nativeui: NFC result is required")
			}
			if err := request.NFC.Accept(*outcome.NFC); err != nil {
				return err
			}
		}
		if request.OCR != nil {
			if outcome.OCR == nil {
				return errors.New("nativeui: a completed OCR request requires a text result")
			}
			if err := outcome.OCR.Validate(); err != nil {
				return err
			}
		}
		if request.AR != nil {
			if outcome.AR == nil {
				return errors.New("nativeui: AR result is required")
			}
			if err := request.AR.Accept(*outcome.AR); err != nil {
				return err
			}
		}
		if request.Calendar != nil {
			result := outcome.Calendar
			if result == nil && request.Calendar.Operation == calendar.Edit {
				// The editor reports only that it closed.
				result = &calendar.Result{}
			}
			if result == nil {
				return errors.New("nativeui: calendar result required")
			}
			if err := request.Calendar.Accept(*result); err != nil {
				return err
			}
		}
		if request.Push != nil {
			if outcome.Push == nil {
				return errors.New("nativeui: push result is required")
			}
			if err := request.Push.Accept(*outcome.Push); err != nil {
				return err
			}
		}
		if request.IncomingShare != nil {
			if err := request.IncomingShare.Accept(outcome.IncomingShare); err != nil {
				return err
			}
		}
		if request.SecureStorage != nil {
			if outcome.SecureStorage == nil {
				return errors.New("nativeui: secure storage result is required")
			}
			if err := request.SecureStorage.Accept(*outcome.SecureStorage); err != nil {
				return err
			}
		}
		if request.Widget != nil {
			if outcome.Widget == nil {
				return errors.New("nativeui: widget result is required")
			}
			if err := request.Widget.Accept(*outcome.Widget); err != nil {
				return err
			}
		}
		if request.Authentication != nil {
			if err := request.Authentication.Accept(outcome.Authentication); err != nil {
				return err
			}
		}
		if request.Passkey != nil {
			if err := request.Passkey.Accept(outcome.Passkey); err != nil {
				return err
			}
		}
		if request.Refresh != nil {
			if outcome.Refresh == nil {
				return errors.New("nativeui: background refresh result is required")
			}
			if err := request.Refresh.Accept(*outcome.Refresh); err != nil {
				return err
			}
		}
		if request.BackgroundJob != nil {
			if outcome.BackgroundJob == nil {
				return errors.New("nativeui: background job result is required")
			}
			if err := request.BackgroundJob.Accept(*outcome.BackgroundJob); err != nil {
				return err
			}
		}
		if request.IAP != nil {
			if outcome.IAP == nil {
				return errors.New("nativeui: in-app purchase result is required")
			}
			if err := request.IAP.Accept(*outcome.IAP); err != nil {
				return err
			}
		}
		if request.SavePhoto != nil {
			if outcome.SavePhoto == nil {
				return errors.New("nativeui: photo save result is required")
			}
			if err := request.SavePhoto.Accept(*outcome.SavePhoto); err != nil {
				return err
			}
		}
		if request.StoreReview != nil {
			if outcome.StoreReview == nil {
				return errors.New("nativeui: store review result is required")
			}
			if err := request.StoreReview.Accept(*outcome.StoreReview); err != nil {
				return err
			}
		}
		if request.Audio != nil {
			if outcome.File == nil {
				return errors.New("nativeui: successful recording requires audio content")
			}
			return request.Audio.Accept(*outcome.File, outcome.DurationMillis)
		}
		if request.AudioRoute != nil {
			if outcome.AudioRoute == nil {
				return errors.New("nativeui: audio route selection result is required")
			}
			if err := request.AudioRoute.Accept(*outcome.AudioRoute); err != nil {
				return err
			}
		}
		if request.Speech != nil {
			if err := request.Speech.AcceptCapabilities(outcome.SpeechCapabilities); err != nil {
				return err
			}
			if err := request.Speech.Accept(outcome.Transcript); err != nil {
				return err
			}
		}
	case EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed:
	default:
		return errors.New("nativeui: unknown service outcome")
	}
	if outcome.File != nil || outcome.DurationMillis != 0 {
		return errors.New("nativeui: only successful audio may return bytes or duration")
	}
	return nil
}

func hasWidgetActions(request *ServiceRequest) bool {
	return request != nil && request.Widget != nil && request.Widget.Snapshot != nil && len(request.Widget.Snapshot.Actions) > 0
}

func cloneService(request *ServiceRequest) *ServiceRequest {
	if request == nil {
		return nil
	}
	encoded, _ := json.Marshal(request)
	var clone ServiceRequest
	_ = json.Unmarshal(encoded, &clone)
	return &clone
}
