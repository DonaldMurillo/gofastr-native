package nativeui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/internal/ocrbridge"
	"github.com/DonaldMurillo/gofastr-native/internal/sharebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type runtimeService struct {
	id         string
	definition ServiceRequest
	resolved   bool
	action     string
	values     map[string]string
}

// Keep binary writes and file reads behind complete. A legacy clipboard
// handler could interpret an unknown read operation as an empty text write.
func withholdClipboard(request *ServiceRequest) bool {
	if request == nil || request.Clipboard == nil {
		return false
	}
	clip := request.Clipboard
	return clip.Image != nil || clip.Files != nil || clip.Operation == sharing.ClipboardReadFiles
}

// Keep notification attachment bytes behind complete until contract admission
// succeeds or refuses the request.
func withholdNotificationAttachment(request *ServiceRequest) bool {
	return request != nil && request.Notification != nil && request.Notification.Attachment != nil
}

// Keep NFC write record payloads behind complete until contract admission
// succeeds or refuses the request.
func withholdNFCWrite(request *ServiceRequest) bool {
	return request != nil && request.NFC != nil && request.NFC.Operation == nfc.WriteNDEF
}

// Keep background location requests behind complete until contract admission
// checks the negotiated renderer and explicit screen action policy.
func withholdBackgroundLocation(request *ServiceRequest) bool {
	return request != nil && request.Location != nil && request.Location.IsBackground()
}

// Keep streamed file share requests behind complete until contract admission
// and snapshot ownership checks succeed or refuse the request.
func withholdStreamShare(request *ServiceRequest) bool {
	return request != nil && request.Share != nil && len(request.Share.StreamFiles) != 0
}

func (runtime *Runtime) presentService(ctx context.Context, session *runtimeSession, record *runtimeAction, command Command, reply *Reply) {
	definition := record.response.Service
	if definition == nil && record.serviceID == "" {
		return
	}
	reply.Response.Service = nil
	if reply.Error != nil {
		return
	}
	if record.serviceID != "" {
		if session.service != nil && session.service.id == record.serviceID && !session.service.resolved {
			reply.ServiceID, reply.Response.Service = record.serviceID, cloneService(&session.service.definition)
		}
		return
	}
	if definition.Print != nil {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Printing requires an explicit screen action.")
			return
		}
		if session.contract.OperationSupport(CapabilityPrint, PrintPDFOperation) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "PDF printing is unavailable in this window.")
			return
		}
	}
	if definition.SavePhoto != nil {
		// Never retain raw image bytes on the action record after admission or refusal.
		defer func() {
			record.response.Service = nil
		}()
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Saving a photo requires an explicit screen action.")
			return
		}
		if session.contract.OperationSupport(CapabilityPhotos, photos.Save) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Saving photos to the photo library is unavailable in this renderer.")
			return
		}
	}
	if appearance := definition.StatusBar; appearance != nil && (session.contract.Renderer != "android" || session.contract.OperationSupport(CapabilityStatusBar, string(appearance.Operation)) != SupportAvailable) {
		reply.Error = commandFailure("unsupported", "Status-bar appearance is unavailable in this window.")
		return
	}
	if passkey := definition.Passkey; passkey != nil {
		if record.resolves != "" || record.dropRevision != nil {
			record.response.Service = nil
			reply.Error = commandFailure("invalid_request", "Passkey requests require an explicit screen action.")
			return
		}
		if (session.contract.Renderer != "android" && session.contract.Renderer != "uikit") ||
			session.contract.OperationSupport(CapabilityPasskeys, string(passkey.Operation)) != SupportAvailable {
			record.response.Service = nil
			reply.Error = commandFailure("unsupported", "Passkeys are unavailable in this window.")
			return
		}
	}
	if controls := definition.MediaControls; controls != nil {
		if (session.contract.Renderer != "android" && session.contract.Renderer != "win32" && session.contract.Renderer != "gpu") ||
			session.contract.OperationSupport(CapabilityMediaControls, string(controls.Operation)) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Media controls are unavailable in this window.")
			return
		}
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Choose a screen action to update media controls.")
			return
		}
	}
	if definition.Contacts != nil && (record.resolves != "" || record.dropRevision != nil) {
		reply.Error = commandFailure("invalid_request", "Contact selection requires an explicit screen action.")
		return
	}
	if review := definition.StoreReview; review != nil {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Store review requests require an explicit screen action.")
			return
		}
		if (session.contract.Renderer != "android" && session.contract.Renderer != "uikit") ||
			session.contract.OperationSupport(CapabilityStoreReview, review.Operation) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Store review is unavailable in this window.")
			return
		}
	}
	if orientation := definition.Orientation; orientation != nil && (session.contract.Renderer != "android" ||
		session.contract.OperationSupport(CapabilityScreenOrientation, string(orientation.Operation)) != SupportAvailable) {
		reply.Error = commandFailure("unsupported", "This screen cannot request an app orientation.")
		return
	}
	// Hello strips locale reads from renderers that cannot provide a snapshot.
	if request := definition.DeviceInfo; request != nil && request.Operation == deviceinfo.ReadLocale &&
		session.contract.OperationSupport(CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) != SupportAvailable {
		reply.Error = commandFailure("unsupported", "Locale and time zone snapshots are unavailable in this window.")
		return
	}
	if share := definition.Share; share != nil && len(share.StreamFiles) != 0 {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Streamed file sharing requires an explicit screen action.")
			return
		}
		if (session.contract.Renderer != "android" && session.contract.Renderer != "win32" && session.contract.Renderer != "gpu") ||
			session.contract.OperationSupport(CapabilitySharing, sharing.ShareStreamFiles) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Streamed file sharing is unavailable in this window.")
			return
		}
		if err := share.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return
		}
		if err := session.ownsStreamFiles(share.StreamFiles); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return
		}
	}
	if share := definition.Share; share != nil && session.contract.Renderer == "appkit" {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("unsupported", "Choose a Share action to open the AppKit sharing chooser.")
			return
		}
		if len(share.Files) != 0 {
			if session.contract.OperationSupport(CapabilitySharing, sharing.ShareFiles) != SupportAvailable {
				reply.Error = commandFailure("unsupported", "AppKit file sharing is unavailable for this request.")
				return
			}
		} else if session.contract.OperationSupport(CapabilitySharing, sharing.ShareText) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "AppKit text sharing is unavailable for this request.")
			return
		}
	}
	if brightness := definition.Brightness; brightness != nil && (session.contract.Renderer != "android" ||
		session.contract.OperationSupport(CapabilityWindowBrightness, string(brightness.Operation)) != SupportAvailable) {
		reply.Error = commandFailure("unsupported", "This window cannot change app brightness.")
		return
	}
	if request := definition.Speech; request != nil {
		contract := session.contract
		mobile := contract.Renderer == "android" || contract.Renderer == "uikit"
		// UIKit previously refused speech. Rebuilding the host must not opt
		// existing callers into a potentially networked provider.
		if contract.Renderer == "uikit" && !request.IsStatus() && request.Policy == "" {
			reply.Error = commandFailure("unsupported", "UIKit speech requires an explicit processing policy.")
			return
		}
		if (contract.Renderer == "uikit" || request.IsStatus() || request.Policy == speech.RequireOnDevice) &&
			(!mobile || contract.Capabilities[CapabilitySpeechPolicy] != SupportAvailable) {
			reply.Error = commandFailure("unsupported", "This window cannot enforce speech policy.")
			return
		}
		windowsTTS := (contract.Renderer == "win32" || contract.Renderer == "gpu") && request.Operation == speech.Speak
		available := request.IsStatus() || contract.OperationSupport(definition.capability(), string(request.Operation)) == SupportAvailable
		if contract.Renderer == "android" {
			// Android advertises capabilities without operation lists. Keep
			// the legacy provider check for requests that allow fallback.
			available = request.Policy != speech.RequireOnDevice || contract.Capabilities[definition.capability()] == SupportAvailable
		}
		if (!mobile && !windowsTTS) || !available {
			reply.Error = commandFailure("unsupported", "This speech operation is unavailable in this window.")
			return
		}
		if contract.Renderer != "android" && (record.resolves != "" || record.dropRevision != nil) {
			reply.Error = commandFailure("invalid_request", "Speech requests require an explicit screen action.")
			return
		}
	}
	if definition.BackgroundJob != nil && session.contract.Renderer != "android" {
		reply.Error = commandFailure("unsupported", "Named background jobs require the native Android renderer.")
		return
	}
	if ble := definition.BluetoothLE; ble != nil {
		if session.contract.Renderer != "android" ||
			session.contract.OperationSupport(CapabilityBluetoothLE, ble.Operation) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This Bluetooth LE operation is unavailable in this window.")
			return
		}
		if record.resolves != "" {
			reply.Error = commandFailure("invalid_request", "Choose a screen action for Bluetooth LE operations.")
			return
		}
	}
	if definition.NFC != nil {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "NFC requests require an explicit screen action.")
			return
		}
		if session.contract.Renderer != "android" ||
			session.contract.OperationSupport(CapabilityNFC, definition.NFC.Operation) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This NFC operation is unavailable in this window.")
			return
		}
	}
	if definition.AR != nil && session.contract.Renderer != "android" && session.contract.Renderer != "uikit" {
		reply.Error = commandFailure("unsupported", "AR services require a native iOS or Android renderer.")
		return
	}
	if definition.Handoff != nil {
		if session.contract.Renderer != "android" && session.contract.Renderer != "uikit" {
			reply.Error = commandFailure("unsupported", "System handoffs require a native iOS or Android renderer.")
			return
		}
		if record.resolves != "" {
			reply.Error = commandFailure("invalid_request", "Choose a screen action to open a system composer or dialer.")
			return
		}
	}
	if definition.IAP != nil && definition.IAP.Operation == iap.Purchase && (record.resolves != "" || record.dropRevision != nil) {
		reply.Error = commandFailure("invalid_request", "Choose a screen action to start a purchase.")
		return
	}
	if definition.AppSettings != nil {
		if (session.contract.Renderer != "android" && session.contract.Renderer != "webview") ||
			session.contract.OperationSupport(CapabilityAppSettings, settings.OpenApp) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "App settings are unavailable in this window.")
			return
		}
		if record.resolves != "" {
			reply.Error = commandFailure("invalid_request", "Choose a screen action to open app settings.")
			return
		}
	}
	if req := definition.Location; req != nil && req.IsGeofence() {
		if session.contract.Renderer != "android" ||
			session.contract.OperationSupport(CapabilityLocation, string(req.Operation)) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Geofence monitoring is unavailable in this window.")
			return
		}
		if record.resolves != "" {
			reply.Error = commandFailure("invalid_request", "Choose a screen action to manage geofences.")
			return
		}
	}
	if req := definition.Location; req != nil && req.IsBackground() {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Background location operations require an explicit screen action.")
			return
		}
		if session.contract.Renderer != "android" ||
			session.contract.OperationSupport(CapabilityLocation, string(req.Operation)) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Background location is unavailable in this window.")
			return
		}
	}
	if definition.OCR != nil && session.contract.Renderer != "gpu" && session.contract.Renderer != "win32" {
		definition.OCR = &ocr.Request{Operation: definition.OCR.Operation}
		reply.Error = commandFailure("unsupported", "Local text recognition is unavailable in this renderer.")
		return
	}
	if definition.DeviceInfo != nil && definition.DeviceInfo.Operation == deviceinfo.ReadThermal &&
		session.contract.OperationSupport(CapabilityDeviceInfo, string(deviceinfo.ReadThermal)) != SupportAvailable {
		reply.Error = commandFailure("unsupported", "Thermal status is unavailable here.")
		return
	}
	if notification := definition.Notification; notification != nil {
		if notification.Attachment != nil &&
			session.contract.OperationSupport(CapabilityNotifications, notifications.RichAttachment) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This window cannot attach images to reminders.")
			return
		}
		if notification.BadgeCount != nil && session.contract.OperationSupport(CapabilityNotifications, notifications.BadgeCount) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This window cannot set reminder badge counts.")
			return
		}
		for _, action := range notification.Actions {
			if action.Reply != nil && session.contract.OperationSupport(CapabilityNotifications, notifications.InlineReply) != SupportAvailable {
				reply.Error = commandFailure("unsupported", "This window cannot receive inline replies.")
				return
			}
		}
		if notification.Repeat != "" && session.contract.Capabilities[CapabilityRepeatingNotifications] != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This window cannot schedule repeating reminders.")
			return
		}
		if len(notification.Actions) > 0 && session.contract.Capabilities[CapabilityNotificationActions] != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This window cannot schedule reminders with action buttons.")
			return
		}
	}
	if hasWidgetActions(definition) {
		if session.contract.Capabilities[CapabilityWidgets] != SupportAvailable ||
			session.contract.Capabilities[CapabilityWidgetActions] != SupportAvailable {
			reply.Error = commandFailure("unsupported", "This window cannot publish interactive widget actions.")
			return
		}
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Choose a screen action to publish interactive widget actions.")
			return
		}
	}
	if definition.OpenURL != nil && (record.resolves != "" || record.dropRevision != nil) {
		reply.Error = commandFailure("invalid_request", "Choose a screen action to open an external URL.")
		return
	}
	if clipboard := definition.Clipboard; clipboard != nil {
		if record.dropRevision != nil || record.resolves != "" && !record.clipboardImageContinuation {
			record.response.Service = nil
			reply.Error = commandFailure("invalid_request", "Choose a screen action to use the clipboard.")
			return
		}
		support := session.contract.OperationSupport(CapabilityClipboard, clipboard.Operation)
		if clipboard.Operation == sharing.ClipboardReadFiles || clipboard.Operation == sharing.ClipboardWriteFiles {
			if support != SupportAvailable {
				reply.Error = commandFailure("unsupported", "This window cannot transfer clipboard files.")
				return
			}
		} else if (clipboard.IsRead() || clipboard.Operation == sharing.ClipboardWriteImage) && support == SupportUnavailable {
			message := "This window cannot read the clipboard."
			switch clipboard.Operation {
			case sharing.ClipboardReadImage:
				message = "This window cannot read clipboard images."
			case sharing.ClipboardWriteImage:
				message = "This window cannot copy images to the clipboard."
			}
			clipboard.Image = nil
			reply.Error = commandFailure("unsupported", message)
			return
		}
	}
	if definition.Audio != nil && (session.contract.Renderer == "android" || session.contract.Renderer == "uikit") &&
		(session.contract.Capabilities[CapabilityAudio] != SupportAvailable ||
			len(session.contract.Operations[CapabilityAudio]) > 0 &&
				session.contract.OperationSupport(CapabilityAudio, audio.Record) != SupportAvailable) {
		reply.Error = commandFailure("unsupported", "Audio recording is unavailable in this build.")
		return
	}
	if definition.AudioRoute != nil {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "Audio route selection requires an explicit screen action.")
			return
		}
		if (session.contract.Renderer != "android" && session.contract.Renderer != "uikit") ||
			session.contract.OperationSupport(CapabilityAudio, audio.SelectRoute) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Audio route selection is unavailable in this window.")
			return
		}
	}
	if definition.KeepAwake != nil && (session.contract.Renderer != "android" && session.contract.Renderer != "win32" && session.contract.Renderer != "gpu" ||
		session.contract.OperationSupport(CapabilityKeepAwake, keepawake.Set) != SupportAvailable) {
		reply.Error = commandFailure("unsupported", "This screen cannot request keep-awake.")
		return
	}
	if ext := definition.Extension; ext != nil && runtime.app.extensions != nil && runtime.app.extensions.RequiresExplicitAction(*ext) {
		if record.resolves != "" || record.dropRevision != nil {
			reply.Error = commandFailure("invalid_request", "This service operation requires an explicit screen action.")
			return
		}
	}
	if !session.active && !session.uncertain && len(session.actions) >= maxActionReceipts {
		session.reclaimSettledActions(maxActionReceipts/2, command.RequestID)
	}
	if session.active || session.uncertain || len(session.actions) >= maxActionReceipts || !runtime.ownsDraft(session) {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
		reply.Error = commandFailure("pending", "This service source is no longer available.")
		return
	}
	values, err := continuationValues(session, record.sourceAction, record.inputValues, command.Values)
	if err != nil {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
		reply.Error = runtime.fail(ctx, err)
		return
	}
	if !maps.Equal(values, record.inputValues) {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
		reply.Error = commandFailure("conflict", "Service inputs changed before admission. Choose the action again.")
		return
	}
	screen := runtime.actionScreen(session)
	session.active = true
	session.mu.Unlock()
	_, _, err = runtime.app.actionRequest(ctx, screen.Route, record.sourceAction, values, &screen, false)
	session.mu.Lock()
	session.active = false
	if runtime.finishRevoked(session, reply) {
		return
	}
	if err != nil {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
		reply.Error = runtime.fail(ctx, err)
		return
	}
	if command.Revision != session.revision || session.closed || !runtime.ownsDraft(session) {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
		reply.Error = commandFailure("stale", "The service source changed before admission.")
		return
	}
	if share := definition.Share; share != nil && len(share.StreamFiles) != 0 {
		if err := share.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return
		}
		if err := session.ownsStreamFiles(share.StreamFiles); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return
		}
	}
	runtime.presentationMu.Lock()
	defer runtime.presentationMu.Unlock()
	if runtime.presentationOwners[session.connection] != "" {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
		reply.Error = commandFailure("pending", "Another task is already presented in this app window.")
		return
	}
	identifier := runtimeID()
	if source := definition.OCR; source != nil {
		// Only the in-process GPU and Win32 adapters can take this image, and only once.
		if session.contract.OperationSupport(CapabilityOCR, source.Operation) == SupportAvailable {
			ocrbridge.Claim(identifier, *source)
		}
		definition.OCR = &ocr.Request{Operation: source.Operation}
	}
	if share := definition.Share; share != nil && len(share.StreamFiles) != 0 {
		shareCopy := *share
		shareCopy.StreamFiles = slices.Clone(share.StreamFiles)
		sharebridge.Claim(identifier, shareCopy)
		stripped := make([]sharing.StreamFile, len(share.StreamFiles))
		for i, sf := range share.StreamFiles {
			stripped[i] = sharing.StreamFile{Name: sf.Name, MediaType: sf.MediaType, Size: sf.Size}
		}
		definition.Share = &sharing.Request{Title: share.Title, Text: share.Text, StreamFiles: stripped}
	}
	session.service = &runtimeService{id: identifier, definition: *cloneService(definition), action: record.sourceAction, values: maps.Clone(values)}
	runtime.presentationOwners[session.connection] = identifier
	record.serviceID, reply.ServiceID, reply.Response.Service = identifier, identifier, cloneService(definition)
	if definition.Print != nil || definition.SavePhoto != nil || definition.Passkey != nil ||
		withholdClipboard(definition) ||
		withholdNotificationAttachment(definition) ||
		withholdNFCWrite(definition) ||
		withholdBackgroundLocation(definition) ||
		withholdStreamShare(definition) ||
		session.contract.Renderer == "appkit" && definition.Share != nil && len(definition.Share.Files) != 0 {
		// The active task owns the sensitive request, document or image bytes until it settles.
		record.response.Service = nil
	}
}

func (runtime *Runtime) releaseService(session *runtimeSession) {
	if session.service == nil {
		return
	}
	runtime.releaseOwned(session, session.service.id)
	if session.service.definition.OCR != nil {
		ocrbridge.Release(session.service.id)
	}
	if withholdStreamShare(&session.service.definition) {
		sharebridge.Release(session.service.id)
	}
	session.service = nil
}

func (runtime *Runtime) serviceResult(ctx context.Context, session *runtimeSession, command Command, reply Reply) Reply {
	if command.RequestID == "" || len(command.RequestID) > 128 || command.ServiceID == "" || command.ServiceResult == nil {
		reply.Error = commandFailure("invalid_request", "A service result identity is required.")
		return reply
	}
	// Validate the outcome before encoding it for the result fingerprint.
	// The JSON encoder replaces invalid UTF-8 in a direct Handle call.
	if content := command.ServiceResult.Clipboard; content != nil {
		if err := content.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if content := command.ServiceResult.OCR; content != nil {
		if err := content.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if content := command.ServiceResult.NFC; content != nil {
		if err := content.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if content := command.ServiceResult.Passkey; content != nil {
		if err := content.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if content := command.ServiceResult.BackgroundJob; content != nil {
		if err := content.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if content := command.ServiceResult.AudioRoute; content != nil {
		if err := content.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if content := command.ServiceResult.Location; content != nil {
		for _, fix := range content.Fixes {
			if err := fix.Validate(); err != nil {
				reply.Error = commandFailure("validation", err.Error())
				return reply
			}
		}
	}
	encoded, _ := json.Marshal(struct {
		ServiceID string
		Revision  uint64
		Result    *ServiceResult
		Closing   bool `json:",omitempty"`
	}{command.ServiceID, command.Revision, command.ServiceResult, command.ServiceClosing})
	digest := sha256.Sum256(encoded)
	fingerprint := "service-result:" + hex.EncodeToString(digest[:])
	if previous := session.actions[command.RequestID]; previous != nil {
		if !previous.matchesContinuation(command, fingerprint) {
			reply.Error = commandFailure("conflict", "A service result identity cannot be reused for different input.")
		} else if !previous.finished {
			reply.Error = commandFailure("pending", "This service result is already running.")
		} else {
			response := previous.response
			response.Service = actionService(response.Service, session.contract.Renderer)
			adaptResponseForContract(session.contract, &response)
			reply.Response, reply.Error = &response, previous.failure
		}
		reply.Editor = runtime.editorState(session)
		return reply
	}
	pending := session.service
	if pending == nil || pending.id != command.ServiceID || pending.resolved || session.active || session.uncertain {
		reply.Error = commandFailure("invalid_request", "This service task is no longer available.")
		return reply
	}
	if pending.definition.OCR != nil && command.ServiceResult.Status == EffectCompleted &&
		session.contract.OperationSupport(CapabilityOCR, pending.definition.OCR.Operation) != SupportAvailable {
		reply.Error = commandFailure("validation", "This window did not advertise local text recognition.")
		return reply
	}
	if withholdStreamShare(&pending.definition) && command.ServiceResult.Status == EffectCompleted &&
		session.contract.OperationSupport(CapabilitySharing, sharing.ShareStreamFiles) != SupportAvailable {
		reply.Error = commandFailure("validation", "This window did not advertise streamed file sharing.")
		return reply
	}
	var outcome ServiceResult
	encoded, _ = json.Marshal(command.ServiceResult)
	_ = json.Unmarshal(encoded, &outcome)
	// Clear an oversize StoreKit JWS on its own transaction so it cannot fail
	// a completed purchase or a whole entitlement or update list.
	outcome.IAP.DropOversizeJWS()
	if err := pending.definition.accept(outcome); err != nil {
		reply.Error = commandFailure("validation", err.Error())
		return reply
	}
	if session.contract.Renderer == "android" && outcome.MediaControlsID != "" &&
		(pending.definition.MediaControls == nil || !pending.definition.MediaControls.BackgroundAudio) {
		reply.Error = commandFailure("validation", "nativeui: unexpected media controls publication")
		return reply
	}
	if pending.definition.Extension != nil && outcome.Status == EffectCompleted {
		if err := runtime.app.extensions.AcceptService(*pending.definition.Extension, outcome.Extension); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	values, err := continuationValues(session, pending.action, pending.values, command.Values)
	// The target the host submitted, before any fallback below replaces values.
	live := values
	if err != nil {
		var invalid *ActionError
		appKitShare := session.contract.Renderer == "appkit" && pending.definition.Share != nil
		cancelledGPUService := session.contract.Renderer == "gpu" && outcome.Status == EffectCancelled &&
			(pending.definition.Clipboard != nil || pending.definition.OpenURL != nil)
		gtkClosing := command.ServiceClosing && (pending.definition.Clipboard != nil || pending.definition.OpenURL != nil)
		gtkSettlement := session.contract.Renderer == "gtk" && (outcome.Status == EffectCancelled || gtkClosing)
		if !(appKitShare || cancelledGPUService || gtkSettlement) || session.screen.Form == nil ||
			!errors.As(err, &invalid) || invalid.Code != "validation" {
			reply.Error, reply.Editor = runtime.fail(ctx, err), runtime.editorState(session)
			return reply
		}
		// Use the admitted form values for the continuation. The live draft
		// stays in the editor, and its non-form target must still match.
		live = maps.Clone(pending.values)
		maps.Copy(live, command.Values)
		values = maps.Clone(pending.values)
	}
	if !sameServiceTarget(session.screen, pending.values, live) {
		reply.Error = commandFailure("conflict", "The admitted service target cannot change.")
		return reply
	}
	record := &runtimeAction{action: fingerprint, values: maps.Clone(command.Values), draftNumbers: maps.Clone(command.DraftNumbers),
		sourceAction: pending.action, inputValues: maps.Clone(values), effectIDs: make(map[string]string), resolves: pending.id}
	session.recordAction(command.RequestID, record)
	session.active, pending.resolved = true, true
	if withholdStreamShare(&pending.definition) {
		sharebridge.Release(pending.id)
	}
	definition, screen := pending.definition, session.screen
	session.mu.Unlock()
	if definition.MediaControls != nil && outcome.Status == EffectCompleted {
		outcome.MediaControls = runtime.options.Events.mediaControlsPublication(command.Connection, outcome.MediaControlsID)
	}
	if definition.Commit {
		runtime.mutations.Lock()
	}
	route, _, err := runtime.app.resolve(screen.Route, values)
	var request Request
	var draftAppend *DraftAppend
	if err == nil {
		_, request, err = runtime.app.actionRequest(ctx, screen.Route, pending.action, values, &screen, false)
	}
	response := Response{Version: 1}
	if err == nil {
		continuation := route.Services[definition.ID]
		if continuation == nil {
			err = errors.New("nativeui: service continuation is no longer registered")
		} else {
			var result Result
			request.Service, request.ServiceValues = cloneService(&definition), maps.Clone(pending.values)
			result, err = continuation(ctx, request, outcome)
			if err == nil && definition.Print != nil && (result.ClearDraft || result.Navigation != nil || result.Service != nil || result.Files != nil || result.Presentation != nil || result.Share != "") {
				err = errors.New("nativeui: print results cannot change the draft or open another task")
			}
			if err == nil && definition.SavePhoto != nil && (result.ClearDraft || result.Navigation != nil || result.Service != nil || result.Files != nil || result.Presentation != nil || result.Share != "") {
				err = errors.New("nativeui: photo save results cannot change the draft or open another task")
			}
			if err == nil && definition.Orientation != nil && (result.ClearDraft || result.Navigation != nil || result.Service != nil || result.Files != nil || result.Presentation != nil || result.Share != "") {
				err = errors.New("nativeui: orientation results cannot change the draft or open another task")
			}
			if err == nil && definition.Location != nil && definition.Location.IsBackground() && (result.Saved != nil || result.ClearDraft) {
				err = errors.New("nativeui: background location results cannot commit or clear editor drafts")
			}
			if err == nil && outcome.Status != EffectCompleted && (result.Saved != nil || result.ClearDraft) {
				err = errors.New("nativeui: an unsuccessful service cannot commit editor state")
			}
			if err == nil && result.Saved != nil && !definition.Commit {
				err = errors.New("nativeui: a read-only service cannot commit an editor")
			}
			if err == nil && result.DraftAppend != nil {
				edit := *result.DraftAppend
				result.DraftAppend = nil
				if definition.Contacts == nil || outcome.Status != EffectCompleted || definition.Commit ||
					result != (Result{Announcement: result.Announcement}) || !edit.valid(screen.Form) {
					err = errors.New("nativeui: invalid contact draft append")
				} else {
					draftAppend = &edit
				}
			}
			if err == nil {
				response, err = runtime.app.result(ctx, route, result, screen.Form, false)
			}
		}
	}
	if definition.Commit {
		runtime.mutations.Unlock()
	}
	session.mu.Lock()
	record.draftAppend = draftAppend
	if definition.Passkey != nil && session.service == pending {
		pending.definition.Passkey = nil
	}
	session.active, record.finished, record.response = false, true, response
	if err == nil && outcome.Status == EffectCompleted && response.Service != nil && response.Service.Clipboard != nil {
		copyRequest := response.Service.Clipboard
		if copyRequest.Operation == sharing.ClipboardWriteImage && copyRequest.Image != nil {
			switch session.contract.Renderer {
			case "uikit":
				record.clipboardImageContinuation = true
			case "appkit":
				read := command.ServiceResult.Clipboard
				record.clipboardImageContinuation = definition.Clipboard != nil &&
					definition.Clipboard.Operation == sharing.ClipboardReadImage &&
					read != nil && read.Image != nil && bytes.Equal(read.Image.Data, copyRequest.Image.Data)
			}
		}
	}
	if err == nil && response.Saved != nil && session.editor != nil {
		begin := session.editor.Begin(editorValues(screen, pending.values))
		if !begin.Admitted {
			err = errors.New("nativeui: saved service editor could not settle")
		} else {
			record.submitted = begin.Submission
			session.editor.Checkpoint(editorValues(screen, values))
		}
	}
	if err != nil {
		record.failure = runtime.fail(ctx, err)
		if definition.Commit && record.failure.Code == "internal" {
			session.uncertain, record.unknown = true, true
			record.failure = commandFailure("unknown", "The service mutation outcome is unknown. Inspect the data before trying again; it was not retried.")
		}
	}
	if runtime.finishRevoked(session, &reply) {
		return reply
	}
	result := record.response
	result.Service = actionService(result.Service, session.contract.Renderer)
	adaptResponseForContract(session.contract, &result)
	reply.Response, reply.Error, reply.Editor = &result, record.failure, runtime.editorState(session)
	return reply
}

func (edit DraftAppend) valid(form *Form) bool {
	if form == nil || edit.Text == "" || !uitext.Multiline(edit.Text, behavior.MaxDraftBytes) {
		return false
	}
	for _, field := range form.Fields {
		if field.Key == edit.Field {
			return field.Kind == "multiline" && !field.Disabled && !field.ReadOnly
		}
	}
	return false
}

func sameServiceTarget(screen Screen, original, current map[string]string) bool {
	original, current = maps.Clone(original), maps.Clone(current)
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			delete(original, field.Key)
			delete(current, field.Key)
		}
	}
	return maps.Equal(original, current)
}
