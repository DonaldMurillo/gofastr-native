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
	"github.com/DonaldMurillo/gofastr-native/device/network"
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

func rendererIn(r string, allowed ...string) bool { return slices.Contains(allowed, r) }

func checkDocumentAdmission(def *ServiceRequest, record *runtimeAction, implicit bool, unavail func(Capability, string) bool) *ActionError {
	if def.Print != nil {
		if implicit {
			return commandFailure("invalid_request", "Printing requires an explicit screen action.")
		}
		if unavail(CapabilityPrint, PrintPDFOperation) {
			return commandFailure("unsupported", "PDF printing is unavailable in this window.")
		}
	}
	if def.SavePhoto != nil {
		// Never retain raw image bytes on the action record after admission or refusal.
		defer func() { record.response.Service = nil }()
		if implicit {
			return commandFailure("invalid_request", "Saving a photo requires an explicit screen action.")
		}
		if unavail(CapabilityPhotos, photos.Save) {
			return commandFailure("unsupported", "Saving photos to the photo library is unavailable in this renderer.")
		}
	}
	return nil
}

func supportsRepeatingNotifications(c Contract) bool {
	return rendererIn(c.Renderer, "android", "uikit") && c.Capabilities[CapabilityRepeatingNotifications] == SupportAvailable
}

func (runtime *Runtime) checkServiceAdmission(session *runtimeSession, record *runtimeAction, def *ServiceRequest) *ActionError {
	c := session.contract
	r := c.Renderer
	implicit := record.resolves != "" || record.dropRevision != nil
	unavail := func(cap Capability, op string) bool { return c.OperationSupport(cap, op) != SupportAvailable }
	fail := commandFailure

	if failure := checkDocumentAdmission(def, record, implicit, unavail); failure != nil {
		return failure
	}
	if req := def.Network; req != nil && req.Operation == network.RequestLocalAccess {
		if implicit {
			return fail("invalid_request", "Local network access requires an explicit screen action.")
		}
		if r != "android" || unavail(CapabilityNetwork, req.Operation) {
			return fail("unsupported", "Local network access requests are unavailable in this window.")
		}
	}
	if a := def.StatusBar; a != nil && (!rendererIn(r, "android", "uikit") || unavail(CapabilityStatusBar, string(a.Operation))) {
		return fail("unsupported", "Status-bar appearance is unavailable in this window.")
	}
	if p := def.Passkey; p != nil {
		if implicit {
			record.response.Service = nil
			return fail("invalid_request", "Passkey requests require an explicit screen action.")
		}
		if !rendererIn(r, "android", "uikit") || unavail(CapabilityPasskeys, string(p.Operation)) {
			record.response.Service = nil
			return fail("unsupported", "Passkeys are unavailable in this window.")
		}
	}
	if mc := def.MediaControls; mc != nil {
		if !rendererIn(r, "android", "uikit", "win32", "gpu") || unavail(CapabilityMediaControls, string(mc.Operation)) {
			return fail("unsupported", "Media controls are unavailable in this window.")
		}
		if implicit {
			return fail("invalid_request", "Choose a screen action to update media controls.")
		}
	}
	if def.Contacts != nil && implicit {
		return fail("invalid_request", "Contact selection requires an explicit screen action.")
	}
	if rv := def.StoreReview; rv != nil {
		if implicit {
			return fail("invalid_request", "Store review requests require an explicit screen action.")
		}
		if !rendererIn(r, "android", "uikit") || unavail(CapabilityStoreReview, rv.Operation) {
			return fail("unsupported", "Store review is unavailable in this window.")
		}
	}
	if o := def.Orientation; o != nil && (!rendererIn(r, "android", "uikit") || unavail(CapabilityScreenOrientation, string(o.Operation))) {
		return fail("unsupported", "This screen cannot request an app orientation.")
	}
	// Hello strips locale reads from renderers that cannot provide a snapshot.
	if di := def.DeviceInfo; di != nil && di.Operation == deviceinfo.ReadLocale && unavail(CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) {
		return fail("unsupported", "Locale and time zone snapshots are unavailable in this window.")
	}
	if s := def.Share; s != nil && len(s.StreamFiles) != 0 {
		if implicit {
			return fail("invalid_request", "Streamed file sharing requires an explicit screen action.")
		}
		if !rendererIn(r, "android", "win32", "gpu") || unavail(CapabilitySharing, sharing.ShareStreamFiles) {
			return fail("unsupported", "Streamed file sharing is unavailable in this window.")
		}
		if err := s.Validate(); err != nil {
			return fail("validation", err.Error())
		}
		if err := session.ownsStreamFiles(s.StreamFiles); err != nil {
			return fail("validation", err.Error())
		}
	}
	if s := def.Share; s != nil && r == "appkit" {
		if implicit {
			return fail("unsupported", "Choose a Share action to open the AppKit sharing chooser.")
		}
		if len(s.Files) != 0 {
			if unavail(CapabilitySharing, sharing.ShareFiles) {
				return fail("unsupported", "AppKit file sharing is unavailable for this request.")
			}
		} else if unavail(CapabilitySharing, sharing.ShareText) {
			return fail("unsupported", "AppKit text sharing is unavailable for this request.")
		}
	}
	if b := def.Brightness; b != nil && (!rendererIn(r, "android", "uikit") || unavail(CapabilityWindowBrightness, string(b.Operation))) {
		return fail("unsupported", "This window cannot change app brightness.")
	}
	if req := def.Speech; req != nil {
		mobile := rendererIn(r, "android", "uikit")
		// UIKit previously refused speech. Rebuilding the host must not opt
		// existing callers into a potentially networked provider.
		if r == "uikit" && !req.IsStatus() && req.Policy == "" {
			return fail("unsupported", "UIKit speech requires an explicit processing policy.")
		}
		if (r == "uikit" || req.IsStatus() || req.Policy == speech.RequireOnDevice) &&
			(!mobile || c.Capabilities[CapabilitySpeechPolicy] != SupportAvailable) {
			return fail("unsupported", "This window cannot enforce speech policy.")
		}
		windowsTTS := rendererIn(r, "win32", "gpu") && req.Operation == speech.Speak
		available := req.IsStatus() || !unavail(def.capability(), string(req.Operation))
		if r == "android" {
			// Android advertises capabilities without operation lists. Keep
			// the legacy provider check for requests that allow fallback.
			available = req.Policy != speech.RequireOnDevice || c.Capabilities[def.capability()] == SupportAvailable
		}
		if (!mobile && !windowsTTS) || !available {
			return fail("unsupported", "This speech operation is unavailable in this window.")
		}
		if r != "android" && implicit {
			return fail("invalid_request", "Speech requests require an explicit screen action.")
		}
	}
	if def.BackgroundJob != nil && !rendererIn(r, "android", "uikit") {
		return fail("unsupported", "Named background jobs require a native iOS or Android renderer.")
	}
	if ble := def.BluetoothLE; ble != nil {
		if !rendererIn(r, "android", "uikit") || unavail(CapabilityBluetoothLE, ble.Operation) {
			return fail("unsupported", "This Bluetooth LE operation is unavailable in this window.")
		}
		if record.resolves != "" {
			return fail("invalid_request", "Choose a screen action for Bluetooth LE operations.")
		}
	}
	if def.NFC != nil {
		if implicit {
			return fail("invalid_request", "NFC requests require an explicit screen action.")
		}
		if !rendererIn(r, "android", "uikit") || unavail(CapabilityNFC, def.NFC.Operation) {
			return fail("unsupported", "This NFC operation is unavailable in this window.")
		}
	}
	if def.AR != nil && !rendererIn(r, "android", "uikit") {
		return fail("unsupported", "AR services require a native iOS or Android renderer.")
	}
	if def.Handoff != nil {
		if !rendererIn(r, "android", "uikit") {
			return fail("unsupported", "System handoffs require a native iOS or Android renderer.")
		}
		if record.resolves != "" {
			return fail("invalid_request", "Choose a screen action to open a system composer or dialer.")
		}
	}
	if def.IAP != nil && def.IAP.Operation == iap.Purchase && implicit {
		return fail("invalid_request", "Choose a screen action to start a purchase.")
	}
	if def.AppSettings != nil {
		if !rendererIn(r, "android", "uikit", "webview") || unavail(CapabilityAppSettings, settings.OpenApp) {
			return fail("unsupported", "App settings are unavailable in this window.")
		}
		if implicit {
			return fail("invalid_request", "Choose a screen action to open app settings.")
		}
	}
	if req := def.Location; req != nil && req.IsGeofence() {
		if r != "android" || unavail(CapabilityLocation, string(req.Operation)) {
			return fail("unsupported", "Geofence monitoring is unavailable in this window.")
		}
		if record.resolves != "" {
			return fail("invalid_request", "Choose a screen action to manage geofences.")
		}
	}
	if req := def.Location; req != nil && req.IsBackground() {
		if implicit {
			return fail("invalid_request", "Background location operations require an explicit screen action.")
		}
		if r != "android" || unavail(CapabilityLocation, string(req.Operation)) {
			return fail("unsupported", "Background location is unavailable in this window.")
		}
	}
	if def.OCR != nil && !rendererIn(r, "gpu", "win32") {
		def.OCR = &ocr.Request{Operation: def.OCR.Operation}
		return fail("unsupported", "Local text recognition is unavailable in this renderer.")
	}
	if def.DeviceInfo != nil && def.DeviceInfo.Operation == deviceinfo.ReadThermal && unavail(CapabilityDeviceInfo, string(deviceinfo.ReadThermal)) {
		return fail("unsupported", "Thermal status is unavailable here.")
	}
	if n := def.Notification; n != nil {
		if n.Attachment != nil && unavail(CapabilityNotifications, notifications.RichAttachment) {
			return fail("unsupported", "This window cannot attach images to reminders.")
		}
		if n.BadgeCount != nil && unavail(CapabilityNotifications, notifications.BadgeCount) {
			return fail("unsupported", "This window cannot set reminder badge counts.")
		}
		for _, a := range n.Actions {
			if a.Reply != nil && unavail(CapabilityNotifications, notifications.InlineReply) {
				return fail("unsupported", "This window cannot receive inline replies.")
			}
		}
		if n.Repeat != "" && !supportsRepeatingNotifications(c) {
			return fail("unsupported", "This window cannot schedule repeating reminders.")
		}
		if len(n.Actions) > 0 && c.Capabilities[CapabilityNotificationActions] != SupportAvailable {
			return fail("unsupported", "This window cannot schedule reminders with action buttons.")
		}
	}
	if code, msg := checkSurfaceServiceAdmission(c, def, implicit); code != "" {
		return fail(code, msg)
	}
	if def.OpenURL != nil && implicit {
		return fail("invalid_request", "Choose a screen action to open an external URL.")
	}
	if clip := def.Clipboard; clip != nil {
		if record.dropRevision != nil || record.resolves != "" && !record.clipboardImageContinuation {
			record.response.Service = nil
			return fail("invalid_request", "Choose a screen action to use the clipboard.")
		}
		support := c.OperationSupport(CapabilityClipboard, clip.Operation)
		if clip.Operation == sharing.ClipboardReadFiles || clip.Operation == sharing.ClipboardWriteFiles {
			if support != SupportAvailable {
				return fail("unsupported", "This window cannot transfer clipboard files.")
			}
		} else if (clip.IsRead() || clip.Operation == sharing.ClipboardWriteImage) && support == SupportUnavailable {
			msgs := map[string]string{
				sharing.ClipboardReadImage:  "This window cannot read clipboard images.",
				sharing.ClipboardWriteImage: "This window cannot copy images to the clipboard.",
			}
			msg := msgs[clip.Operation]
			if msg == "" {
				msg = "This window cannot read the clipboard."
			}
			clip.Image = nil
			return fail("unsupported", msg)
		}
	}
	if def.Audio != nil && rendererIn(r, "android", "uikit") &&
		(c.Capabilities[CapabilityAudio] != SupportAvailable ||
			len(c.Operations[CapabilityAudio]) > 0 && unavail(CapabilityAudio, audio.Record)) {
		return fail("unsupported", "Audio recording is unavailable in this build.")
	}
	if def.AudioRoute != nil {
		if implicit {
			return fail("invalid_request", "Audio route selection requires an explicit screen action.")
		}
		if !rendererIn(r, "android", "uikit") || unavail(CapabilityAudio, audio.SelectRoute) {
			return fail("unsupported", "Audio route selection is unavailable in this window.")
		}
	}
	if def.KeepAwake != nil && (!rendererIn(r, "android", "uikit", "win32", "gpu") || unavail(CapabilityKeepAwake, keepawake.Set)) {
		return fail("unsupported", "This screen cannot request keep-awake.")
	}
	if def.Extension != nil && runtime.app.extensions != nil && runtime.app.extensions.RequiresExplicitAction(*def.Extension) && implicit {
		return fail("invalid_request", "This service operation requires an explicit screen action.")
	}
	return nil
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
	if failure := runtime.checkServiceAdmission(session, record, definition); failure != nil {
		reply.Error = failure
		return
	}
	clearPasskey := func() {
		if definition.Passkey != nil {
			record.response.Service = nil
		}
	}
	if !session.active && !session.uncertain && len(session.actions) >= maxActionReceipts {
		session.reclaimSettledActions(maxActionReceipts/2, command.RequestID)
	}
	if session.active || session.uncertain || len(session.actions) >= maxActionReceipts || !runtime.ownsDraft(session) {
		clearPasskey()
		reply.Error = commandFailure("pending", "This service source is no longer available.")
		return
	}
	values, err := continuationValues(session, record.sourceAction, record.inputValues, command.Values)
	if err != nil {
		clearPasskey()
		reply.Error = runtime.fail(ctx, err)
		return
	}
	if !maps.Equal(values, record.inputValues) {
		clearPasskey()
		reply.Error = commandFailure("conflict", "Service inputs changed before admission. Choose the action again.")
		return
	}
	screen := runtime.actionScreen(session)
	session.active = true
	session.withoutLock(func() {
		_, _, err = runtime.app.actionRequest(ctx, screen.Route, record.sourceAction, values, &screen, false)
	})
	session.active = false
	if runtime.finishRevoked(session, reply) {
		return
	}
	if err != nil {
		clearPasskey()
		reply.Error = runtime.fail(ctx, err)
		return
	}
	if command.Revision != session.revision || session.closed || !runtime.ownsDraft(session) {
		clearPasskey()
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
		clearPasskey()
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
	snapshot := cloneService(definition)
	if snapshot == nil {
		ocrbridge.Release(identifier)
		sharebridge.Release(identifier)
		clearPasskey()
		reply.Error = commandFailure("validation", "Invalid service request encoding.")
		return
	}
	session.service = &runtimeService{id: identifier, definition: *snapshot, action: record.sourceAction, values: maps.Clone(values)}
	runtime.presentationOwners[session.connection] = identifier
	record.serviceID, reply.ServiceID, reply.Response.Service = identifier, identifier, cloneService(definition)
	if serviceOwnsPayload(definition, session.contract.Renderer) {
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

func validateServiceResultPayload(sr *ServiceResult) error {
	for _, item := range []struct {
		present bool
		fn      func() error
	}{
		{sr.Clipboard != nil, func() error { return sr.Clipboard.Validate() }},
		{sr.OCR != nil, func() error { return sr.OCR.Validate() }},
		{sr.NFC != nil, func() error { return sr.NFC.Validate() }},
		{sr.Passkey != nil, func() error { return sr.Passkey.Validate() }},
		{sr.BackgroundJob != nil, func() error { return sr.BackgroundJob.Validate() }},
		{sr.AudioRoute != nil, func() error { return sr.AudioRoute.Validate() }},
	} {
		if item.present {
			if err := item.fn(); err != nil {
				return err
			}
		}
	}
	if sr.Location != nil {
		for _, fix := range sr.Location.Fixes {
			if err := fix.Validate(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Only explicitly public action failures may carry a validator's message
// and field errors across the command boundary.
func serviceValidationFailure(err error) *ActionError {
	if failure := safeFailure(err); failure.Code != "internal" {
		return failure
	}
	return commandFailure("validation", "Invalid service result.")
}

func (runtime *Runtime) serviceResult(ctx context.Context, session *runtimeSession, command Command, reply Reply) Reply {
	if command.RequestID == "" || len(command.RequestID) > 128 || command.ServiceID == "" || command.ServiceResult == nil {
		reply.Error = commandFailure("invalid_request", "A service result identity is required.")
		return reply
	}
	// Validate the outcome before encoding it for the result fingerprint.
	// The JSON encoder replaces invalid UTF-8 in a direct Handle call.
	if err := validateServiceResultPayload(command.ServiceResult); err != nil {
		reply.Error = serviceValidationFailure(err)
		return reply
	}
	fingerprint, outcome, err := serviceReceipt(command)
	if err != nil {
		reply.Error = commandFailure("validation", "Invalid service result encoding.")
		return reply
	}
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
	// Clear an oversize StoreKit JWS on its own transaction so it cannot fail
	// a completed purchase or a whole entitlement or update list.
	outcome.IAP.DropOversizeJWS()
	if err := pending.definition.accept(outcome); err != nil {
		reply.Error = serviceValidationFailure(err)
		return reply
	}
	if session.contract.Renderer == "android" && outcome.MediaControlsID != "" &&
		(pending.definition.MediaControls == nil || !pending.definition.MediaControls.BackgroundAudio) {
		reply.Error = commandFailure("validation", "nativeui: unexpected media controls publication")
		return reply
	}
	if pending.definition.Extension != nil && outcome.Status == EffectCompleted {
		if err := runtime.app.extensions.AcceptService(*pending.definition.Extension, outcome.Extension); err != nil {
			reply.Error = serviceValidationFailure(err)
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
	record.recordCommit(definition.Commit, outcome.Status)
	var draftAppend *DraftAppend
	response := Response{Version: 1}
	runtime.runMutation(session, definition.Commit, func() {
		if definition.MediaControls != nil && outcome.Status == EffectCompleted {
			outcome.MediaControls = runtime.options.Events.mediaControlsPublication(command.Connection, outcome.MediaControlsID)
		}
		response, draftAppend, err = runtime.continueService(ctx, pending, screen, values, outcome)
	})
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

// Use the same bytes for the retry identity and the detached result given
// to application code. Reject invalid input before claiming a service ticket.
func serviceReceipt(command Command) (string, ServiceResult, error) {
	type receipt struct {
		ServiceID string
		Revision  uint64
		Result    *ServiceResult
		Closing   bool `json:",omitempty"`
	}
	encoded, err := json.Marshal(receipt{command.ServiceID, command.Revision, command.ServiceResult, command.ServiceClosing})
	if err != nil {
		return "", ServiceResult{}, err
	}
	var copy receipt
	if err := json.Unmarshal(encoded, &copy); err != nil {
		return "", ServiceResult{}, err
	}
	if copy.Result == nil {
		return "", ServiceResult{}, errors.New("missing service result")
	}
	digest := sha256.Sum256(encoded)
	return "service-result:" + hex.EncodeToString(digest[:]), *copy.Result, nil
}

func serviceOwnsPayload(definition *ServiceRequest, renderer string) bool {
	return definition.Print != nil || definition.SavePhoto != nil || definition.Passkey != nil ||
		withholdClipboard(definition) ||
		withholdNotificationAttachment(definition) ||
		withholdNFCWrite(definition) ||
		withholdBackgroundLocation(definition) ||
		withholdStreamShare(definition) ||
		renderer == "appkit" && definition.Share != nil && len(definition.Share.Files) != 0
}

func (runtime *Runtime) continueService(ctx context.Context, pending *runtimeService, screen Screen, values map[string]string, outcome ServiceResult) (Response, *DraftAppend, error) {
	empty := Response{Version: 1}
	route, _, err := runtime.app.resolve(screen.Route, values)
	if err != nil {
		return empty, nil, err
	}
	_, request, err := runtime.app.actionRequest(ctx, screen.Route, pending.action, values, &screen, false)
	if err != nil {
		return empty, nil, err
	}
	definition := pending.definition
	continuation := route.Services[definition.ID]
	if continuation == nil {
		return empty, nil, errors.New("nativeui: service continuation is no longer registered")
	}
	request.Service, request.ServiceValues = cloneService(&definition), maps.Clone(pending.values)
	if request.Service == nil {
		return empty, nil, errors.New("nativeui: invalid service request encoding")
	}
	result, err := continuation(ctx, request, outcome)
	if err != nil {
		return empty, nil, err
	}
	if err = validateServiceEffects(definition, result, outcome); err != nil {
		return empty, nil, err
	}
	var draftAppend *DraftAppend
	if result.DraftAppend != nil {
		edit := *result.DraftAppend
		result.DraftAppend = nil
		if definition.Contacts == nil || outcome.Status != EffectCompleted || definition.Commit || result != (Result{Announcement: result.Announcement}) || !edit.valid(screen.Form) {
			return empty, nil, errors.New("nativeui: invalid contact draft append")
		}
		draftAppend = &edit
	}
	response, err := runtime.app.commandResult(ctx, route, result, screen.Form, false)
	return response, draftAppend, err
}

func validateServiceEffects(definition ServiceRequest, result Result, outcome ServiceResult) error {
	hasTaskOrDraft := result.ClearDraft || result.Navigation != nil || result.Service != nil || result.Files != nil || result.Presentation != nil || result.Share != ""
	switch {
	case definition.Print != nil && hasTaskOrDraft:
		return errors.New("nativeui: print results cannot change the draft or open another task")
	case definition.SavePhoto != nil && hasTaskOrDraft:
		return errors.New("nativeui: photo save results cannot change the draft or open another task")
	case definition.Orientation != nil && hasTaskOrDraft:
		return errors.New("nativeui: orientation results cannot change the draft or open another task")
	case definition.Location != nil && definition.Location.IsBackground() && (result.Saved != nil || result.ClearDraft):
		return errors.New("nativeui: background location results cannot commit or clear editor drafts")
	case outcome.Status != EffectCompleted && (result.Saved != nil || result.ClearDraft):
		return errors.New("nativeui: an unsuccessful service cannot commit editor state")
	case result.Saved != nil && !definition.Commit:
		return errors.New("nativeui: a read-only service cannot commit an editor")
	}
	return nil
}

func checkSurfaceServiceAdmission(c Contract, def *ServiceRequest, implicit bool) (string, string) {
	if hasWidgetActions(def) {
		if c.Capabilities[CapabilityWidgets] != SupportAvailable || c.Capabilities[CapabilityWidgetActions] != SupportAvailable {
			return "unsupported", "This window cannot publish interactive widget actions."
		}
		if implicit {
			return "invalid_request", "Choose a screen action to publish interactive widget actions."
		}
	}
	if def.QuickActions != nil {
		if c.Capabilities[CapabilityQuickActions] != SupportAvailable {
			return "unsupported", "This window cannot update home-screen quick actions."
		}
		if implicit {
			return "invalid_request", "Choose a screen action to update home-screen quick actions."
		}
	}
	if def.Spotlight != nil {
		if c.Capabilities[CapabilitySpotlight] != SupportAvailable {
			return "unsupported", "This window cannot update system search indexing."
		}
		if implicit {
			return "invalid_request", "Choose a screen action to update system search indexing."
		}
	}
	return "", ""
}
