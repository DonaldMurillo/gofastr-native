package nativeui

import (
	"slices"
)

// VerificationTier states the minimum environment required to verify a
// capability before treating it as passing.
type VerificationTier string

const (
	// VerifyUnit covers pure protocol or state capabilities that Go unit tests can prove.
	VerifyUnit VerificationTier = "unit"
	// VerifyEmulator covers UI and host capabilities verifiable in a simulator, emulator, or headless browser.
	VerifyEmulator VerificationTier = "simulator-or-emulator"
	// VerifyRealDevice marks hardware or OS capabilities that stay pending until checked on a physical device.
	VerifyRealDevice VerificationTier = "real-device-required"
)

// CapabilitySpec records which renderers implement a built-in capability and
// whether unit/simulator checks are sufficient or physical hardware is required.
type CapabilitySpec struct {
	Capability       Capability       `json:"capability"`
	Renderers        []string         `json:"renderers"`
	Verification     VerificationTier `json:"verification"`
	RealDeviceReason string           `json:"realDeviceReason,omitempty"`
}

var (
	allRenderers        = []string{"android", "appkit", "gpu", "gtk", "tui", "uikit", "webview", "win32"}
	guiRenderers        = []string{"android", "appkit", "gpu", "gtk", "uikit", "webview", "win32"}
	viewRenderers       = []string{"android", "gpu", "uikit", "webview"}
	mobileRenderers     = []string{"android", "uikit"}
	mobileWebRenderers  = []string{"android", "uikit", "webview"}
	desktopWinRenderers = []string{"appkit", "gpu", "gtk", "win32"}
)

var capabilityMatrix = map[Capability]CapabilitySpec{
	CapabilityAnnouncement:           {Capability: CapabilityAnnouncement, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityAppSettings:            {Capability: CapabilityAppSettings, Renderers: mobileWebRenderers, Verification: VerifyEmulator},
	CapabilityAR:                     {Capability: CapabilityAR, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "AR tracking and plane placement require a physical camera and motion sensors"},
	CapabilityAudio:                  {Capability: CapabilityAudio, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "microphone capture, Bluetooth/wired headsets, audio route switching, and OS interruptions require a physical device"},
	CapabilityBackgroundJobs:         {Capability: CapabilityBackgroundJobs, Renderers: []string{"android"}, Verification: VerifyRealDevice, RealDeviceReason: "OS background job scheduling, Doze mode, and process restart require a physical device"},
	CapabilityBackgroundRefresh:      {Capability: CapabilityBackgroundRefresh, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "BGAppRefreshTask and JobScheduler execution under real OS power budgets require a physical device"},
	CapabilityBluetoothLE:            {Capability: CapabilityBluetoothLE, Renderers: []string{"android"}, Verification: VerifyRealDevice, RealDeviceReason: "Bluetooth LE scanning and permissions require physical BLE radio hardware"},
	CapabilityBluetoothLEGATT:        {Capability: CapabilityBluetoothLEGATT, Renderers: []string{"android"}, Verification: VerifyRealDevice, RealDeviceReason: "Bluetooth LE GATT connections and characteristic transfers require a physical BLE peripheral"},
	CapabilityBrowser:                {Capability: CapabilityBrowser, Renderers: mobileWebRenderers, Verification: VerifyEmulator},
	CapabilityCalendar:               {Capability: CapabilityCalendar, Renderers: mobileWebRenderers, Verification: VerifyEmulator},
	CapabilityCamera:                 {Capability: CapabilityCamera, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "live camera sensor, autofocus, flash, and capture permissions require physical camera hardware"},
	CapabilityClipboard:              {Capability: CapabilityClipboard, Renderers: guiRenderers, Verification: VerifyEmulator},
	CapabilityContacts:               {Capability: CapabilityContacts, Renderers: mobileWebRenderers, Verification: VerifyEmulator},
	CapabilityDeviceInfo:             {Capability: CapabilityDeviceInfo, Renderers: []string{"android", "gpu", "uikit", "webview", "win32"}, Verification: VerifyRealDevice, RealDeviceReason: "hardware model, real battery discharge, and thermal pressure states require a physical device"},
	CapabilityDrafts:                 {Capability: CapabilityDrafts, Renderers: allRenderers, Verification: VerifyUnit},
	CapabilityEditor:                 {Capability: CapabilityEditor, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityFiles:                  {Capability: CapabilityFiles, Renderers: guiRenderers, Verification: VerifyEmulator},
	CapabilityGrid:                   {Capability: CapabilityGrid, Renderers: guiRenderers, Verification: VerifyEmulator},
	CapabilityHaptics:                {Capability: CapabilityHaptics, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "tactile actuators do not exist in simulators or emulators"},
	CapabilityIAP:                    {Capability: CapabilityIAP, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "StoreKit and Play Billing purchase sheets and receipts require device or sandbox store verification"},
	CapabilityIncomingShares:         {Capability: CapabilityIncomingShares, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "OS share-sheet extension launches and App Group/intent handoffs require a physical device"},
	CapabilityKeepAwake:              {Capability: CapabilityKeepAwake, Renderers: []string{"android", "gpu", "uikit", "win32"}, Verification: VerifyRealDevice, RealDeviceReason: "simulators and headless runners do not enforce OS display auto-lock timers"},
	CapabilityLifecycle:              {Capability: CapabilityLifecycle, Renderers: mobileRenderers, Verification: VerifyEmulator},
	CapabilityListReorder:            {Capability: CapabilityListReorder, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityLive:                   {Capability: CapabilityLive, Renderers: []string{"android", "gpu", "gtk", "tui", "uikit", "webview", "win32"}, Verification: VerifyUnit},
	CapabilityLocation:               {Capability: CapabilityLocation, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "real GPS/cell fixes, OS authorization prompts, geofences, and background location require a physical device"},
	CapabilityMediaControls:          {Capability: CapabilityMediaControls, Renderers: []string{"android", "gpu", "uikit", "win32"}, Verification: VerifyRealDevice, RealDeviceReason: "lock-screen Now Playing transport controls and hardware media keys require a physical device"},
	CapabilityMotion:                 {Capability: CapabilityMotion, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "accelerometer, gyroscope, compass, barometer, and step-counter sensors require physical hardware"},
	CapabilityNavigation:             {Capability: CapabilityNavigation, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityNetwork:                {Capability: CapabilityNetwork, Renderers: []string{"android", "gpu", "uikit", "webview", "win32"}, Verification: VerifyRealDevice, RealDeviceReason: "Wi-Fi to cellular handoff and iOS local-network privacy prompts require a physical device"},
	CapabilityNFC:                    {Capability: CapabilityNFC, Renderers: []string{"android"}, Verification: VerifyRealDevice, RealDeviceReason: "NFC tag reading and writing require physical NFC antenna hardware"},
	CapabilityNotificationActions:    {Capability: CapabilityNotificationActions, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "lock-screen notification action buttons and inline replies require a physical device"},
	CapabilityNotifications:          {Capability: CapabilityNotifications, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "OS notification permission prompts, background delivery, and tap routing require a physical device"},
	CapabilityNumberField:            {Capability: CapabilityNumberField, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityOAuthWebLogin:          {Capability: CapabilityOAuthWebLogin, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "system auth browser sessions and Universal Link/App Link callbacks require a physical device"},
	CapabilityOCR:                    {Capability: CapabilityOCR, Renderers: []string{"gpu", "win32"}, Verification: VerifyEmulator},
	CapabilityOpenURL:                {Capability: CapabilityOpenURL, Renderers: guiRenderers, Verification: VerifyEmulator},
	CapabilityPasskeys:               {Capability: CapabilityPasskeys, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "platform passkey creation, Associated Domains/Digital Asset Links, and biometric confirmation require a physical device"},
	CapabilityPDFPreview:             {Capability: CapabilityPDFPreview, Renderers: []string{"android", "appkit", "gpu", "uikit", "win32"}, Verification: VerifyEmulator},
	CapabilityPhotos:                 {Capability: CapabilityPhotos, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "HEIC assets, photo library permission sheets, and camera-roll writes require a physical device"},
	CapabilityPresentation:           {Capability: CapabilityPresentation, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityPrint:                  {Capability: CapabilityPrint, Renderers: []string{"android", "appkit", "gpu", "uikit", "win32"}, Verification: VerifyEmulator},
	CapabilityPrivacy:                {Capability: CapabilityPrivacy, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "OS app-switcher screenshot blocking and biometric re-lock behavior require a physical device"},
	CapabilityProgress:               {Capability: CapabilityProgress, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityPush:                   {Capability: CapabilityPush, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "APNs and FCM token registration and background push delivery require a physical device"},
	CapabilityQuickActions:           {Capability: CapabilityQuickActions, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "home-screen app-icon quick actions and cold-launch shortcut routing require a physical device"},
	CapabilityRepeatingNotifications: {Capability: CapabilityRepeatingNotifications, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "OS-scheduled repeating notification triggers across Doze, Low Power Mode, and reboot require a physical device"},
	CapabilityRichText:               {Capability: CapabilityRichText, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityScanner:                {Capability: CapabilityScanner, Renderers: mobileWebRenderers, Verification: VerifyRealDevice, RealDeviceReason: "live barcode scanning and camera focus require physical camera hardware"},
	CapabilityScreenOrientation:      {Capability: CapabilityScreenOrientation, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "physical device rotation locking and sensor orientation changes require a physical device"},
	CapabilitySecondaryWindows:       {Capability: CapabilitySecondaryWindows, Renderers: desktopWinRenderers, Verification: VerifyEmulator},
	CapabilitySectionedList:          {Capability: CapabilitySectionedList, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilitySecureStorage:          {Capability: CapabilitySecureStorage, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "Secure Enclave/Keystore hardware backing, biometric enrollment invalidation, and lockout require a physical device"},
	CapabilitySecureTextField:        {Capability: CapabilitySecureTextField, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityShare:                  {Capability: CapabilityShare, Renderers: mobileWebRenderers, Verification: VerifyEmulator},
	CapabilitySharing:                {Capability: CapabilitySharing, Renderers: []string{"android", "appkit", "gpu", "gtk", "uikit", "webview", "win32"}, Verification: VerifyEmulator},
	CapabilitySheets:                 {Capability: CapabilitySheets, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilitySignInWithApple:        {Capability: CapabilitySignInWithApple, Renderers: []string{"uikit"}, Verification: VerifyRealDevice, RealDeviceReason: "Sign in with Apple authorization sheets and signed Apple ID entitlements require a physical device"},
	CapabilitySlider:                 {Capability: CapabilitySlider, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilitySpeechPolicy:           {Capability: CapabilitySpeechPolicy, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "on-device speech pack availability and offline recognition enforcement require a physical device"},
	CapabilitySpeechRecognition:      {Capability: CapabilitySpeechRecognition, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "live microphone dictation, OS speech permissions, and on-device models require a physical device"},
	CapabilitySpotlight:              {Capability: CapabilitySpotlight, Renderers: []string{"uikit"}, Verification: VerifyRealDevice, RealDeviceReason: "CoreSpotlight indexing and system search continuation require a physical device"},
	CapabilityStatusBar:              {Capability: CapabilityStatusBar, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "system status-bar icon contrast against real hardware cutouts requires a physical device"},
	CapabilityStoreReview:            {Capability: CapabilityStoreReview, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "StoreKit and Play In-App Review prompts are suppressed or throttled outside real store environments"},
	CapabilitySystemHandoff:          {Capability: CapabilitySystemHandoff, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "mail, SMS, and dialer handoffs require installed system carrier and messaging apps on a physical device"},
	CapabilityTable:                  {Capability: CapabilityTable, Renderers: allRenderers, Verification: VerifyEmulator},
	CapabilityTextToSpeech:           {Capability: CapabilityTextToSpeech, Renderers: []string{"android", "gpu", "uikit", "win32"}, Verification: VerifyRealDevice, RealDeviceReason: "audible speech output, installed OS voices, and audio focus require a physical device"},
	CapabilityVideo:                  {Capability: CapabilityVideo, Renderers: []string{"android"}, Verification: VerifyRealDevice, RealDeviceReason: "hardware video decode, picture-in-picture, and background playback require a physical device"},
	CapabilityView:                   {Capability: CapabilityView, Renderers: viewRenderers, Verification: VerifyEmulator},
	CapabilityViewPatch:              {Capability: CapabilityViewPatch, Renderers: viewRenderers, Verification: VerifyUnit},
	CapabilityViewport:               {Capability: CapabilityViewport, Renderers: viewRenderers, Verification: VerifyRealDevice, RealDeviceReason: "safe-area insets, dynamic browser/OS chrome, and virtual keyboard occlusion require a physical phone viewport"},
	CapabilityWidgetActions:          {Capability: CapabilityWidgetActions, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "home-screen launcher widget taps and process wakeups require a physical device"},
	CapabilityWidgets:                {Capability: CapabilityWidgets, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "WidgetKit and AppWidgetProvider launcher rendering and timeline reloads require a physical device"},
	CapabilityWindowBrightness:       {Capability: CapabilityWindowBrightness, Renderers: mobileRenderers, Verification: VerifyRealDevice, RealDeviceReason: "display backlight brightness overrides have no observable effect in emulators or simulators"},
}

// CapabilityMatrix returns the renderer parity and hardware verification
// metadata for every built-in capability, ordered by capability name.
func CapabilityMatrix() []CapabilitySpec {
	names := BuiltinCapabilities()
	out := make([]CapabilitySpec, 0, len(names))
	for _, name := range names {
		if spec, ok := capabilityMatrix[name]; ok {
			spec.Renderers = slices.Clone(spec.Renderers)
			out = append(out, spec)
		}
	}
	return out
}

// CapabilityInfo reports parity and verification metadata for a built-in capability.
func CapabilityInfo(capability Capability) (CapabilitySpec, bool) {
	spec, ok := capabilityMatrix[capability]
	if !ok {
		return CapabilitySpec{}, false
	}
	spec.Renderers = slices.Clone(spec.Renderers)
	return spec, true
}

// RealDeviceCapabilities returns every built-in capability that cannot be
// signed off by unit tests or simulators alone.
func RealDeviceCapabilities() []CapabilitySpec {
	var out []CapabilitySpec
	for _, spec := range CapabilityMatrix() {
		if spec.Verification == VerifyRealDevice {
			out = append(out, spec)
		}
	}
	return out
}
