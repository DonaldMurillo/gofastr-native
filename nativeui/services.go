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
	"github.com/DonaldMurillo/gofastr-native/device/quickactions"
	"github.com/DonaldMurillo/gofastr-native/device/refresh"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharein"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/device/spotlight"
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
	QuickActions   *quickactions.Request        `json:"quickActions,omitempty"`
	Spotlight      *spotlight.Request           `json:"spotlight,omitempty"`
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
	QuickActions   *quickactions.State         `json:"quickActions,omitempty"`
	Spotlight      *spotlight.State            `json:"spotlight,omitempty"`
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
	MediaControlsID    string               `json:"mediaControlsId,omitempty"`
	SpeechCapabilities *speech.Capabilities `json:"speechCapabilities,omitempty"`
}

// ServiceRespond receives every validated outcome, including cancellation.
// Only completed results may carry device content. Incoming shares remain in
// their inbox until a separate explicit acknowledgement.
type ServiceRespond func(context.Context, Request, ServiceResult) (Result, error)

func validateNonCommit(commit bool, msg string, validate func() error) error {
	if commit {
		return errors.New(msg)
	}
	return validate()
}

func acceptRequired[T any](val *T, missing string, accept func(T) error) error {
	if val == nil {
		return errors.New(missing)
	}
	return accept(*val)
}

// Validate checks the operation without invoking application or platform code.
func (r ServiceRequest) Validate() error {
	ops := 0
	for _, present := range []bool{
		r.Network != nil, r.DeviceInfo != nil, r.Brightness != nil, r.Push != nil, r.BluetoothLE != nil, r.NFC != nil,
		r.Browser != nil, r.Contacts != nil, r.Notification != nil, r.Share != nil, r.Print != nil, r.SavePhoto != nil,
		r.Clipboard != nil, r.OpenURL != nil, r.Handoff != nil, r.AppSettings != nil, r.KeepAwake != nil, r.Audio != nil,
		r.AudioRoute != nil, r.MediaControls != nil, r.Speech != nil, r.StatusBar != nil, r.StoreReview != nil,
		r.Orientation != nil, r.IncomingShare != nil, r.SecureStorage != nil, r.Widget != nil, r.QuickActions != nil, r.Spotlight != nil, r.Location != nil,
		r.Scan != nil, r.OCR != nil, r.AR != nil, r.Authentication != nil, r.Passkey != nil, r.Calendar != nil,
		r.Refresh != nil, r.BackgroundJob != nil, r.IAP != nil, r.Extension != nil,
	} {
		if present {
			ops++
		}
	}
	if !behavior.SafeToken(r.ID) || ops != 1 {
		return errors.New("nativeui: exactly one named device service is required")
	}
	switch {
	case r.Network != nil:
		return r.Network.Validate()
	case r.DeviceInfo != nil:
		return r.DeviceInfo.Validate()
	case r.Brightness != nil:
		return validateNonCommit(r.Commit, "nativeui: window brightness cannot commit editor state", r.Brightness.Validate)
	case r.BluetoothLE != nil:
		return validateNonCommit(r.Commit, "nativeui: Bluetooth LE cannot commit editor state", r.BluetoothLE.Validate)
	case r.NFC != nil:
		return validateNonCommit(r.Commit, "nativeui: NFC cannot commit editor state", r.NFC.Validate)
	case r.Browser != nil:
		return r.Browser.Validate()
	case r.Contacts != nil:
		return r.Contacts.Validate()
	case r.Scan != nil:
		return r.Scan.Validate()
	case r.OCR != nil:
		return r.OCR.Validate()
	case r.AR != nil:
		return r.AR.Validate()
	case r.Push != nil:
		return r.Push.Validate()
	case r.Notification != nil:
		return r.Notification.Validate()
	case r.Share != nil:
		return validateNonCommit(len(r.Share.StreamFiles) != 0 && r.Commit, "nativeui: streamed file sharing cannot commit editor state", r.Share.Validate)
	case r.Print != nil:
		return validateNonCommit(r.Commit, "nativeui: printing cannot commit editor state", r.Print.Validate)
	case r.SavePhoto != nil:
		return validateNonCommit(r.Commit, "nativeui: photo save cannot commit editor state", r.SavePhoto.Validate)
	case r.Clipboard != nil:
		return r.Clipboard.Validate()
	case r.OpenURL != nil:
		return r.OpenURL.Validate()
	case r.Handoff != nil:
		return validateNonCommit(r.Commit, "nativeui: a system handoff cannot commit an editor", r.Handoff.Validate)
	case r.AppSettings != nil:
		return r.AppSettings.Validate()
	case r.KeepAwake != nil:
		return nil
	case r.IncomingShare != nil:
		return r.IncomingShare.Validate()
	case r.SecureStorage != nil:
		return r.SecureStorage.Validate()
	case r.Calendar != nil:
		return r.Calendar.Validate()
	case r.Widget != nil:
		return validateNonCommit(hasWidgetActions(&r) && r.Commit, "nativeui: widget actions cannot commit editor state", r.Widget.Validate)
	case r.QuickActions != nil:
		return validateNonCommit(r.Commit, "nativeui: quick actions cannot commit editor state", r.QuickActions.Validate)
	case r.Spotlight != nil:
		return validateNonCommit(r.Commit, "nativeui: spotlight indexing cannot commit editor state", r.Spotlight.Validate)
	case r.Location != nil:
		if r.Location.IsGeofence() && r.Commit {
			return errors.New("nativeui: geofence operations cannot commit editor state")
		}
		return validateNonCommit(r.Location.IsBackground() && r.Commit, "nativeui: background location operations cannot commit editor state", r.Location.Validate)
	case r.Authentication != nil:
		return r.Authentication.Validate()
	case r.Passkey != nil:
		return validateNonCommit(r.Commit, "nativeui: passkey requests cannot commit editor state", r.Passkey.Validate)
	case r.Refresh != nil:
		return r.Refresh.Validate()
	case r.BackgroundJob != nil:
		return r.BackgroundJob.Validate()
	case r.IAP != nil:
		return r.IAP.Validate()
	case r.Speech != nil:
		return r.Speech.Validate()
	case r.StatusBar != nil:
		return validateNonCommit(r.Commit, "nativeui: status-bar appearance cannot commit editor state", r.StatusBar.Validate)
	case r.MediaControls != nil:
		return validateNonCommit(r.Commit, "nativeui: media controls cannot commit editor state", r.MediaControls.Validate)
	case r.StoreReview != nil:
		return validateNonCommit(r.Commit, "nativeui: store review cannot commit editor state", r.StoreReview.Validate)
	case r.Orientation != nil:
		return validateNonCommit(r.Commit, "nativeui: orientation cannot commit editor state", r.Orientation.Validate)
	case r.Extension != nil:
		if len(r.Extension.Payload) == 0 || len(r.Extension.Payload) > extension.MaxPayload || !json.Valid([]byte(r.Extension.Payload)) || !strings.HasPrefix(strings.TrimSpace(r.Extension.Payload), "{") {
			return errors.New("nativeui: a service extension payload must be a JSON object of at most 8 KiB")
		}
		return nil
	case r.AudioRoute != nil:
		return validateNonCommit(r.Commit, "nativeui: audio route selection cannot commit editor state", r.AudioRoute.Validate)
	default:
		return r.Audio.Validate()
	}
}

func (r ServiceRequest) capability() Capability {
	for _, entry := range []struct {
		match bool
		cap   Capability
	}{
		{r.Network != nil, CapabilityNetwork}, {r.DeviceInfo != nil, CapabilityDeviceInfo}, {r.Brightness != nil, CapabilityWindowBrightness},
		{r.BluetoothLE != nil, CapabilityBluetoothLE}, {r.NFC != nil, CapabilityNFC}, {r.Browser != nil, CapabilityBrowser},
		{r.Contacts != nil, CapabilityContacts}, {r.Scan != nil, CapabilityScanner}, {r.OCR != nil, CapabilityOCR},
		{r.AR != nil, CapabilityAR}, {r.Push != nil, CapabilityPush}, {r.Share != nil, CapabilitySharing},
		{r.Print != nil, CapabilityPrint}, {r.SavePhoto != nil, CapabilityPhotos}, {r.Orientation != nil, CapabilityScreenOrientation},
		{r.Clipboard != nil, CapabilityClipboard}, {r.OpenURL != nil, CapabilityOpenURL}, {r.Handoff != nil, CapabilitySystemHandoff},
		{r.AppSettings != nil, CapabilityAppSettings}, {r.KeepAwake != nil, CapabilityKeepAwake}, {r.IncomingShare != nil, CapabilityIncomingShares},
		{r.SecureStorage != nil, CapabilitySecureStorage}, {r.Calendar != nil, CapabilityCalendar}, {r.Location != nil, CapabilityLocation},
		{r.QuickActions != nil, CapabilityQuickActions}, {r.Spotlight != nil, CapabilitySpotlight},
		{r.Passkey != nil, CapabilityPasskeys}, {r.Refresh != nil, CapabilityBackgroundRefresh}, {r.BackgroundJob != nil, CapabilityBackgroundJobs},
		{r.IAP != nil, CapabilityIAP}, {r.StatusBar != nil, CapabilityStatusBar}, {r.MediaControls != nil, CapabilityMediaControls},
		{r.StoreReview != nil, CapabilityStoreReview}, {r.AudioRoute != nil, CapabilityAudio},
	} {
		if entry.match {
			return entry.cap
		}
	}
	switch {
	case r.Notification != nil:
		if len(r.Notification.Actions) > 0 {
			return CapabilityNotificationActions
		}
		if r.Notification.Repeat != "" {
			return CapabilityRepeatingNotifications
		}
		return CapabilityNotifications
	case r.Widget != nil:
		if hasWidgetActions(&r) {
			return CapabilityWidgetActions
		}
		return CapabilityWidgets
	case r.Authentication != nil:
		if r.Authentication.Operation == authentication.Apple {
			return CapabilitySignInWithApple
		}
		return CapabilityOAuthWebLogin
	case r.Speech != nil:
		if r.Speech.IsStatus() {
			return CapabilitySpeechPolicy
		}
		if r.Speech.Operation == speech.Speak {
			return CapabilityTextToSpeech
		}
		return CapabilitySpeechRecognition
	case r.Extension != nil:
		return Capability(r.Extension.Name)
	default:
		return CapabilityAudio
	}
}

func (r ServiceRequest) accept(o ServiceResult) error {
	if o.Permission != "" {
		for _, chk := range []struct {
			bad bool
			msg string
		}{
			{r.Orientation != nil, "nativeui: orientation outcomes cannot report permission"},
			{r.Brightness != nil, "nativeui: window brightness has no permission result"},
			{r.Passkey != nil, "nativeui: passkey outcomes cannot report permission"},
			{r.MediaControls != nil, "nativeui: media controls cannot report permission"},
			{r.StoreReview != nil, "nativeui: store review outcomes cannot report permission"},
			{r.AudioRoute != nil, "nativeui: audio route selection outcomes cannot report permission"},
			{r.AppSettings != nil, "nativeui: opening app settings cannot report a permission state"},
			{r.NFC != nil, "nativeui: NFC outcomes cannot report permission"},
			{r.Handoff != nil, "nativeui: a system handoff does not report permission state"},
			{r.QuickActions != nil, "nativeui: quick actions outcomes cannot report permission"},
			{r.Spotlight != nil, "nativeui: spotlight outcomes cannot report permission"},
			{r.Location != nil && !location.ValidPermission(location.Permission(o.Permission)), "nativeui: invalid location permission"},
		} {
			if chk.bad {
				return errors.New(chk.msg)
			}
		}
	}
	if o.MediaControlsID != "" && (r.MediaControls == nil || r.MediaControls.Operation != mediacontrols.Publish || r.MediaControls.State == mediacontrols.StateStopped || o.Status != EffectCompleted || !uitext.Plain(o.MediaControlsID, 64)) {
		return errors.New("nativeui: unexpected media controls publication")
	}
	clipboardRead := r.Clipboard != nil && r.Clipboard.IsRead()
	completed := o.Status == EffectCompleted
	for _, g := range []struct {
		has, allow bool
		msg        string
	}{
		{o.StoreReview != nil, r.StoreReview != nil && completed, "nativeui: unexpected store review content"},
		{o.AudioRoute != nil, r.AudioRoute != nil && completed, "nativeui: unexpected audio route selection content"},
		{o.BackgroundJob != nil, r.BackgroundJob != nil && completed, "nativeui: unexpected background job content"},
		{o.Clipboard != nil, clipboardRead && completed, "nativeui: only a completed clipboard read may return content"},
		{o.SavePhoto != nil, r.SavePhoto != nil && completed, "nativeui: unexpected photo save content"},
		{o.AppSettings != nil, r.AppSettings != nil && completed, "nativeui: unexpected app settings handoff"},
		{o.SpeechCapabilities != nil, r.Speech != nil && completed, "nativeui: unrelated or unsuccessful speech capabilities"},
		{o.Transcript != "", r.Speech != nil && completed, "nativeui: only successful speech recognition may return a transcript"},
		{o.Extension != "", r.Extension != nil && completed, "nativeui: only a completed service extension may return a result"},
		{o.Network != nil, r.Network != nil && completed, "nativeui: unrelated or unsuccessful network content"},
		{o.Location != nil, r.Location != nil && completed, "nativeui: unexpected location content"},
		{o.Scan != nil, r.Scan != nil && completed, "nativeui: unexpected scanner content"},
		{o.BluetoothLE != nil, r.BluetoothLE != nil && completed, "nativeui: unexpected Bluetooth LE content"},
		{o.NFC != nil, r.NFC != nil && completed, "nativeui: unexpected NFC content"},
		{o.OCR != nil, r.OCR != nil && completed, "nativeui: unexpected recognized text"},
		{o.AR != nil, r.AR != nil && completed, "nativeui: unexpected AR content"},
	} {
		if g.has && !g.allow {
			return errors.New(g.msg)
		}
	}
	for _, pair := range [][2]bool{
		{o.DeviceInfo != nil, r.DeviceInfo != nil}, {o.Push != nil, r.Push != nil}, {o.Calendar != nil, r.Calendar != nil},
		{o.Contacts != nil, r.Contacts != nil}, {o.IncomingShare != nil, r.IncomingShare != nil}, {o.SecureStorage != nil, r.SecureStorage != nil},
		{o.Widget != nil, r.Widget != nil}, {o.QuickActions != nil, r.QuickActions != nil}, {o.Spotlight != nil, r.Spotlight != nil}, {o.Authentication != nil, r.Authentication != nil}, {o.Passkey != nil, r.Passkey != nil},
		{o.Refresh != nil, r.Refresh != nil}, {o.IAP != nil, r.IAP != nil},
	} {
		if pair[0] && !pair[1] {
			return errors.New("nativeui: service result contains unrelated device content")
		}
		if pair[0] && !completed {
			return errors.New("nativeui: unsuccessful service cannot return device content")
		}
	}
	for _, text := range []string{o.Message, o.Permission, o.Identifier} {
		if !uitext.Plain(text, 512) {
			return errors.New("nativeui: invalid service outcome text")
		}
	}
	if o.Identifier != "" && (r.Notification == nil || o.Identifier != r.Notification.Identifier) {
		return errors.New("nativeui: service result has a different reminder identifier")
	}
	switch o.Status {
	case EffectCompleted:
		if err := r.acceptCompleted(o, clipboardRead); err != nil {
			return err
		}
		if r.Audio != nil {
			return nil
		}
	case EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed:
	default:
		return errors.New("nativeui: unknown service outcome")
	}
	if o.File != nil || o.DurationMillis != 0 {
		return errors.New("nativeui: only successful audio may return bytes or duration")
	}
	return nil
}

func (r ServiceRequest) acceptCompleted(o ServiceResult, clipboardRead bool) error {
	switch {
	case r.AppSettings != nil:
		if o.AppSettings == nil || !o.AppSettings.HandedOff {
			return errors.New("nativeui: a completed app settings request requires handoff confirmation")
		}
	case clipboardRead:
		return acceptRequired(o.Clipboard, "nativeui: a completed clipboard read requires content", r.Clipboard.Accept)
	case r.Extension != nil:
		if o.Extension == "" {
			return errors.New("nativeui: a completed service extension must return a result")
		}
	case r.Network != nil:
		return acceptRequired(o.Network, "nativeui: network result is required", r.Network.Accept)
	case r.DeviceInfo != nil:
		return acceptRequired(o.DeviceInfo, "nativeui: device info result is required", r.DeviceInfo.Accept)
	case r.Contacts != nil:
		return r.Contacts.Accept(o.Contacts)
	case r.Location != nil:
		return acceptRequired(o.Location, "nativeui: location result is required", r.Location.Accept)
	case r.Scan != nil:
		return acceptRequired(o.Scan, "nativeui: scanner result is required", r.Scan.Accept)
	case r.BluetoothLE != nil:
		res := o.BluetoothLE
		if res == nil && (r.BluetoothLE.Operation == bluetoothle.Disconnect || r.BluetoothLE.Operation == bluetoothle.Write) {
			res = &bluetoothle.Result{}
		}
		return acceptRequired(res, "nativeui: Bluetooth LE result is required", r.BluetoothLE.Accept)
	case r.NFC != nil:
		return acceptRequired(o.NFC, "nativeui: NFC result is required", r.NFC.Accept)
	case r.OCR != nil:
		return acceptRequired(o.OCR, "nativeui: a completed OCR request requires a text result", func(v ocr.Result) error { return v.Validate() })
	case r.AR != nil:
		return acceptRequired(o.AR, "nativeui: AR result is required", r.AR.Accept)
	case r.Calendar != nil:
		res := o.Calendar
		if res == nil && r.Calendar.Operation == calendar.Edit {
			res = &calendar.Result{}
		}
		return acceptRequired(res, "nativeui: calendar result required", r.Calendar.Accept)
	case r.Push != nil:
		return acceptRequired(o.Push, "nativeui: push result is required", r.Push.Accept)
	case r.IncomingShare != nil:
		return r.IncomingShare.Accept(o.IncomingShare)
	case r.SecureStorage != nil:
		return acceptRequired(o.SecureStorage, "nativeui: secure storage result is required", r.SecureStorage.Accept)
	case r.Widget != nil:
		return acceptRequired(o.Widget, "nativeui: widget result is required", r.Widget.Accept)
	case r.QuickActions != nil:
		return acceptRequired(o.QuickActions, "nativeui: quick actions result is required", r.QuickActions.Accept)
	case r.Spotlight != nil:
		return acceptRequired(o.Spotlight, "nativeui: spotlight result is required", r.Spotlight.Accept)
	case r.Authentication != nil:
		return r.Authentication.Accept(o.Authentication)
	case r.Passkey != nil:
		return r.Passkey.Accept(o.Passkey)
	case r.Refresh != nil:
		return acceptRequired(o.Refresh, "nativeui: background refresh result is required", r.Refresh.Accept)
	case r.BackgroundJob != nil:
		return acceptRequired(o.BackgroundJob, "nativeui: background job result is required", r.BackgroundJob.Accept)
	case r.IAP != nil:
		return acceptRequired(o.IAP, "nativeui: in-app purchase result is required", r.IAP.Accept)
	case r.SavePhoto != nil:
		return acceptRequired(o.SavePhoto, "nativeui: photo save result is required", r.SavePhoto.Accept)
	case r.StoreReview != nil:
		return acceptRequired(o.StoreReview, "nativeui: store review result is required", r.StoreReview.Accept)
	case r.Audio != nil:
		if o.File == nil {
			return errors.New("nativeui: successful recording requires audio content")
		}
		return r.Audio.Accept(*o.File, o.DurationMillis)
	case r.AudioRoute != nil:
		return acceptRequired(o.AudioRoute, "nativeui: audio route selection result is required", r.AudioRoute.Accept)
	case r.Speech != nil:
		if err := r.Speech.AcceptCapabilities(o.SpeechCapabilities); err != nil {
			return err
		}
		return r.Speech.Accept(o.Transcript)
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
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil
	}
	var clone ServiceRequest
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return nil
	}
	return &clone
}
