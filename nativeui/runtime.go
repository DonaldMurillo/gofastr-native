package nativeui

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

const (
	maxActionReceipts     = 64
	maxForegroundReceipts = maxActionReceipts + 1
	maxRetiredActionIDs   = 1024
)

// RuntimeOptions supplies installation-owned storage and deterministic time.
// Nil Drafts means memory-only editor sessions, not durable recovery.
type RuntimeOptions struct {
	// RequiredRenderer binds a transport to one renderer name. Leave empty
	// for runtimes shared by multiple trusted renderers.
	RequiredRenderer string
	Drafts           behavior.DraftStore
	Now              func() time.Time
	MaxSessions      int
	IdleTimeout      time.Duration
	// Events owns the optional app lifecycle, network, battery and thermal subscriptions.
	Events *AppEvents
	// OnLock revokes application-owned foreground grants. OnClose releases an
	// individual route's grant. Neither callback may reenter the runtime.
	OnLock  func()
	OnClose func(string)
	// Observer, when set, receives one redacted TraceEvent per command after
	// the reply is final. Nil disables tracing. See Observer for its contract.
	Observer Observer
}

// Runtime coordinates local screen instances and commands without owning a
// navigation stack. Business operations run without the session or registry lock.
type Runtime struct {
	app                *App
	options            RuntimeOptions
	mu                 sync.Mutex
	mutations          sync.Mutex
	draftWrites        sync.Mutex
	draftOwners        map[string]draftOwner
	presentationMu     sync.Mutex
	presentationOwners map[string]string
	watchSlots         chan struct{}
	connections        map[string]runtimeConnection
	sessions           map[string]*runtimeSession
	revokedExportsMu   sync.Mutex
	revokedExports     map[string]*revokedExport
	privacyGeneration  uint64
	traceSalt          [32]byte
	// retryKey keys the in-memory hash that matches an action retry that
	// carried secure input, so the hash cannot be checked against guesses.
	retryKey [32]byte
	traceSeq atomic.Uint64
}

type runtimeConnection struct {
	contract Contract
	used     time.Time
	// viewport is the latest normalized window size the renderer reported.
	viewport Viewport
}

func (connection runtimeConnection) idle(now time.Time, timeout time.Duration) bool {
	return connection.contract.Capabilities[CapabilitySecondaryWindows] != SupportAvailable && now.Sub(connection.used) > timeout
}

type draftOwner struct {
	instance, connection string
	win32                bool
}

type runtimeSession struct {
	mu              sync.Mutex
	instance        string
	connection      string
	contract        Contract
	screen          Screen
	editor          *behavior.Editor
	revision        uint64
	viewRevision    uint64
	appendRequest   string
	appendRevision  uint64 // Last completion that returned this append, independent of checkpoints.
	draftKey        string
	draft           *behavior.DraftRevision
	restored        bool
	draftStored     bool
	draftFailed     bool
	nextDraftKey    string
	used            time.Time
	active          bool
	closed          bool
	actions         map[string]*runtimeAction
	actionOrder     []string
	effects         map[string]EffectReceipt
	presentation    *runtimePresentation
	files           *runtimeFiles
	service         *runtimeService
	handles         map[string]*files.Handle
	watchCancel     context.CancelFunc
	watchGeneration uint64
	watchRetired    bool
	watchWorker     bool
	uncertain       bool
	privacyRevoked  bool
	restoreBaseline behavior.Values

	retiredActionIDs   map[string]struct{}
	retiredActionOrder []string
	nextRetiredAction  int
}

// updateViewport records a reported viewport on connection and publishes a
// change to events. The caller holds runtime.mu.
func updateViewport(connection *runtimeConnection, reported Viewport, events *AppEvents) *ActionError {
	if !supportsViewport(connection.contract) {
		return commandFailure("unsupported", "Viewport updates are unavailable in this renderer.")
	}
	normalized, err := NormalizeViewport(reported)
	if err != nil {
		return commandFailure("invalid_request", "Invalid viewport.")
	}
	if normalized != connection.viewport {
		connection.viewport = normalized
		events.publishViewport(normalized)
	}
	return nil
}

// presented reports whether a foreground task or an uncertain outcome blocks
// starting another action or leaving the screen.
func (session *runtimeSession) presented() bool {
	return session.presentation != nil || session.files != nil || session.service != nil || session.uncertain
}

// foreground names the presented task by precedence, or "" when none is.
func (session *runtimeSession) foreground() string {
	switch {
	case session.presentation != nil:
		return "presentation"
	case session.files != nil:
		return "files"
	case session.service != nil:
		return "service"
	}
	return ""
}

func (session *runtimeSession) recordAction(requestID string, record *runtimeAction) {
	if _, exists := session.actions[requestID]; !exists {
		session.actionOrder = append(session.actionOrder, requestID)
	}
	session.actions[requestID] = record
}

func (session *runtimeSession) retireActionID(requestID string) {
	if session.retiredActionIDs == nil {
		session.retiredActionIDs = make(map[string]struct{})
	}
	if len(session.retiredActionOrder) < maxRetiredActionIDs {
		session.retiredActionOrder = append(session.retiredActionOrder, requestID)
	} else {
		delete(session.retiredActionIDs, session.retiredActionOrder[session.nextRetiredAction])
		session.retiredActionOrder[session.nextRetiredAction] = requestID
		session.nextRetiredAction = (session.nextRetiredAction + 1) % maxRetiredActionIDs
	}
	session.retiredActionIDs[requestID] = struct{}{}
}

func (session *runtimeSession) canReclaimAction(requestID string, record *runtimeAction) bool {
	if record == nil || !record.finished || !record.settled || record.unknown || record.admittingService {
		return false
	}
	if record.submitted != nil || record.presentationID != "" || record.fileID != "" ||
		record.serviceID != "" || record.resolves != "" || requestID == session.appendRequest {
		return false
	}
	if record.response.Presentation != nil || record.response.Files != nil || record.response.Service != nil {
		return false
	}
	return true
}

// reclaimSettledActions evicts the oldest settled non-foreground action
// receipts (and their effect receipts) in FIFO order until len(session.actions)
// is at most target. Recent receipts stay available for async acks and replays
// while long-lived interactive screens can run past maxActionReceipts.
func (session *runtimeSession) reclaimSettledActions(target int, preserveRequestID string) {
	if session.active || session.presented() || len(session.actions) <= target {
		return
	}
	kept := session.actionOrder[:0]
	for _, requestID := range session.actionOrder {
		record, exists := session.actions[requestID]
		if !exists {
			continue
		}
		if len(session.actions) > target && requestID != preserveRequestID && session.canReclaimAction(requestID, record) {
			delete(session.actions, requestID)
			session.retireActionID(requestID)
			for _, effectID := range record.effectIDs {
				delete(session.effects, effectID)
			}
			continue
		}
		kept = append(kept, requestID)
	}
	for i := len(kept); i < len(session.actionOrder); i++ {
		session.actionOrder[i] = ""
	}
	session.actionOrder = kept
}

func (session *runtimeSession) recordHandles(handles ...*files.Handle) {
	if len(handles) == 0 {
		return
	}
	if session.handles == nil {
		session.handles = make(map[string]*files.Handle, len(handles))
	}
	for id, existing := range session.handles {
		if !filebridge.HandleActive(existing) {
			delete(session.handles, id)
		}
	}
	for _, handle := range handles {
		if id := filebridge.HandleID(handle); id != "" && filebridge.HandleActive(handle) {
			session.handles[id] = handle
		}
	}
}

func (session *runtimeSession) ownsStreamFiles(streamFiles []sharing.StreamFile) error {
	for _, file := range streamFiles {
		id := filebridge.HandleID(file.Handle)
		owned, ok := session.handles[id]
		if id == "" || !ok || !filebridge.HandleActive(owned) || !filebridge.SameHandle(owned, file.Handle) {
			return errors.New("nativeui: streamed share handle is not owned by this screen or has been revoked")
		}
	}
	return nil
}

type runtimeAction struct {
	action                     string
	dropRevision               *uint64
	values                     map[string]string
	actionValues               [sha256.Size]byte
	draftNumbers               map[string]string
	sourceAction               string
	inputValues                map[string]string
	submitted                  *behavior.Submission
	draftAppend                *DraftAppend
	response                   Response
	failure                    *ActionError
	serviceFailure             *ActionError
	admittingService           bool
	finished                   bool
	settled                    bool
	unknown                    bool
	effectIDs                  map[string]string
	presentationID             string
	resolves                   string
	selected                   []string
	fileID                     string
	serviceID                  string
	clipboardImageContinuation bool
}

func (record *runtimeAction) matchesContinuation(command Command, fingerprint string) bool {
	return record.action == fingerprint && maps.Equal(record.values, command.Values) &&
		maps.Equal(record.draftNumbers, command.DraftNumbers)
}

// NewRuntime creates a bounded coordinator for one application's local renderers.
func NewRuntime(app *App, options RuntimeOptions) (*Runtime, error) {
	if app == nil {
		return nil, errors.New("nativeui: runtime screens are required")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.MaxSessions == 0 {
		options.MaxSessions = 128
	}
	if options.IdleTimeout == 0 {
		options.IdleTimeout = 30 * time.Minute
	}
	if options.MaxSessions < 1 || options.MaxSessions > 4096 || options.IdleTimeout < time.Second {
		return nil, errors.New("nativeui: invalid runtime limits")
	}
	runtime := &Runtime{app: app, options: options, connections: make(map[string]runtimeConnection), sessions: make(map[string]*runtimeSession), draftOwners: make(map[string]draftOwner), presentationOwners: make(map[string]string), watchSlots: make(chan struct{}, options.MaxSessions)}
	runtime.revokedExports = make(map[string]*revokedExport)
	if _, err := rand.Read(runtime.traceSalt[:]); err != nil {
		return nil, errors.New("nativeui: secure diagnostics salt unavailable")
	}
	if _, err := rand.Read(runtime.retryKey[:]); err != nil {
		return nil, errors.New("nativeui: secure retry key unavailable")
	}
	return runtime, nil
}

// retryHash is the keyed hash of an action submission that carried secure
// input. The receipt keeps it instead of the input, to match a retry.
func (runtime *Runtime) retryHash(encoded []byte) (sum [sha256.Size]byte) {
	mac := hmac.New(sha256.New, runtime.retryKey[:])
	mac.Write(encoded)
	copy(sum[:], mac.Sum(nil))
	return sum
}

// CommandJSON is the bounded gomobile boundary for built-in screen services.
func (runtime *Runtime) CommandJSON(ctx context.Context, encoded string) (string, error) {
	reply, err := runtime.HandleJSON(ctx, encoded)
	if err != nil {
		return "", err
	}
	result, err := json.Marshal(reply)
	return string(result), err
}

// HandleJSON validates and executes a wire command for adapters that compose
// their own presentation with the reply.
func (runtime *Runtime) HandleJSON(ctx context.Context, encoded string) (Reply, error) {
	if len(encoded) > 8<<20 {
		runtime.emitInvalid(time.Now())
		return Reply{}, errors.New("nativeui: command is too large")
	}
	var command Command
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&command); err != nil {
		runtime.emitInvalid(time.Now())
		return Reply{}, errors.New("nativeui: invalid command")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		runtime.emitInvalid(time.Now())
		return Reply{}, errors.New("nativeui: expected one command")
	}
	return runtime.Handle(ctx, command), nil
}

// Handle executes one local command. Repeated action IDs never execute twice
// within a retained instance; no transport or mutation is automatically retried.
func (runtime *Runtime) Handle(ctx context.Context, command Command) Reply {
	if observer := runtime.options.Observer; observer != nil {
		return runtime.traced(ctx, observer, command)
	}
	return runtime.handle(ctx, command)
}

func (runtime *Runtime) handle(ctx context.Context, command Command) Reply {
	reply := Reply{Version: ProtocolVersion, Connection: command.Connection, Instance: command.Instance, RequestID: command.RequestID, Revision: command.Revision}
	if command.Version != ProtocolVersion {
		reply.Error = commandFailure("protocol", "The app and renderer use incompatible mobile protocols.")
		return reply
	}
	if command.Kind == "hello" {
		if command.Hello == nil {
			reply.Error = commandFailure("protocol", "A renderer advertisement is required.")
			return reply
		}
		hello := *command.Hello
		if required := runtime.options.RequiredRenderer; required != "" && hello.Renderer != required {
			reply.Error = commandFailure("unsupported", "This renderer is unavailable on this connection.")
			return reply
		}
		if len(hello.Components) > maxHelloCapabilities {
			reply.Error = commandFailure("protocol", "Too many renderer component adapters.")
			return reply
		}
		if len(hello.Components) != 0 {
			hello.Capabilities = make(map[Capability]Support, len(hello.Capabilities))
			maps.Copy(hello.Capabilities, command.Hello.Capabilities)
			for _, definition := range runtime.app.extensions.Definitions() {
				manifest := definition.Manifest
				if manifest.EffectiveKind() == extension.ComponentKind && slices.Contains(hello.Components, manifest.Name) {
					hello.Capabilities[Capability(manifest.Name)] = SupportAvailable
				}
			}
		}
		contract, err := negotiate(hello, func(capability Capability) bool {
			return knownCapability(capability) || runtime.app.extensions.Allows(string(capability))
		})
		if err != nil {
			reply.Error = commandFailure("protocol", err.Error())
			return reply
		}
		if runtime.options.Drafts == nil {
			contract.Capabilities[CapabilityDrafts] = SupportUnavailable
			delete(contract.Operations, CapabilityDrafts)
		}
		var viewport Viewport
		if hello.Viewport != nil {
			if !supportsViewport(contract) {
				reply.Error = commandFailure("protocol", "A viewport requires the viewport/v1 capability.")
				return reply
			}
			normalized, err := NormalizeViewport(*hello.Viewport)
			if err != nil {
				reply.Error = commandFailure("protocol", err.Error())
				return reply
			}
			viewport = normalized
		}
		runtime.mu.Lock()
		defer runtime.mu.Unlock()
		runtime.expire()
		if len(runtime.connections) >= runtime.options.MaxSessions {
			reply.Error = commandFailure("busy", "Too many active renderer connections. Close an unused app window.")
			return reply
		}
		reply.Connection = runtimeID()
		reply.DraftNumbers = contract.Capabilities[CapabilityNumberField] == SupportAvailable
		reply.AppEvents = runtime.options.Events.attach(reply.Connection, contract)
		android := contract.Renderer == "android"
		mobile := android || contract.Renderer == "uikit"
		mediaControlsRenderer := android || contract.Renderer == "win32" || contract.Renderer == "gpu"
		notificationExtras := mobile
		androidOrWebView := android || contract.Renderer == "webview"
		localeRead := androidOrWebView || contract.Renderer == "win32" || contract.Renderer == "gpu"
		streamShare := android || contract.Renderer == "win32" || contract.Renderer == "gpu"
		if ops := contract.Operations[CapabilitySharing]; len(ops) > 0 && !streamShare {
			ops = slices.DeleteFunc(ops, func(op string) bool {
				return op == sharing.ShareStreamFiles
			})
			if len(ops) == 0 {
				delete(contract.Operations, CapabilitySharing)
			} else {
				contract.Operations[CapabilitySharing] = ops
			}
		}
		if ops := contract.Operations[CapabilityNotifications]; len(ops) > 0 {
			ops = slices.DeleteFunc(ops, func(op string) bool {
				return op == notifications.InlineReply && (!notificationExtras || !reply.AppEvents || contract.Capabilities[CapabilityNotificationActions] != SupportAvailable) ||
					op == notifications.BadgeCount && !notificationExtras ||
					op == notifications.RichAttachment && !notificationExtras
			})
			if len(ops) == 0 {
				delete(contract.Operations, CapabilityNotifications)
			} else {
				contract.Operations[CapabilityNotifications] = ops
			}
		}
		if !reply.AppEvents || !android {
			if operations := contract.Operations[CapabilityDeviceInfo]; len(operations) > 0 {
				operations = slices.DeleteFunc(operations, func(operation string) bool {
					return operation == deviceinfo.ObserveBattery || operation == deviceinfo.ObserveThermal ||
						operation == deviceinfo.ObserveLocale ||
						(!androidOrWebView && operation == string(deviceinfo.ReadThermal)) ||
						(!localeRead && operation == string(deviceinfo.ReadLocale))
				})
				if len(operations) == 0 {
					delete(contract.Operations, CapabilityDeviceInfo)
				} else {
					contract.Operations[CapabilityDeviceInfo] = operations
				}
			}
			if operations := contract.Operations[CapabilityAudio]; len(operations) > 0 {
				operations = slices.DeleteFunc(operations, func(operation string) bool {
					return operation == audio.ObserveRoute || operation == audio.ObserveInterruptions ||
						(!mobile && operation == audio.SelectRoute)
				})
				if len(operations) == 0 {
					delete(contract.Operations, CapabilityAudio)
					if contract.Capabilities[CapabilityAudio] == SupportAvailable {
						contract.Capabilities[CapabilityAudio] = SupportUnavailable
					}
				} else {
					contract.Operations[CapabilityAudio] = operations
				}
			}
			if operations := contract.Operations[CapabilityLocation]; len(operations) > 0 {
				operations = slices.DeleteFunc(operations, func(operation string) bool {
					return operation == string(location.ObserveGeofences) ||
						operation == string(location.ObserveBackground) ||
						(!android && (operation == string(location.RegisterGeofence) ||
							operation == string(location.RemoveGeofence) ||
							operation == string(location.ListGeofences) ||
							operation == string(location.AuthorizeBackground) ||
							operation == string(location.StartBackground) ||
							operation == string(location.StopBackground)))
				})
				if len(operations) == 0 {
					delete(contract.Operations, CapabilityLocation)
				} else {
					contract.Operations[CapabilityLocation] = operations
				}
			}
			delete(contract.Operations, CapabilityMotion)
			if contract.Capabilities[CapabilityMotion] == SupportAvailable || contract.Capabilities[CapabilityMotion] == SupportFallback {
				contract.Capabilities[CapabilityMotion] = SupportUnavailable
			}
		}
		if operations := contract.Operations[CapabilityMediaControls]; len(operations) > 0 {
			operations = slices.DeleteFunc(operations, func(operation string) bool {
				if !mediaControlsRenderer {
					return true
				}
				return operation == mediacontrols.ObserveControls && !reply.AppEvents
			})
			if len(operations) == 0 {
				delete(contract.Operations, CapabilityMediaControls)
			} else {
				contract.Operations[CapabilityMediaControls] = operations
			}
		}
		reply.ThermalEvents = reply.AppEvents && android &&
			contract.OperationSupport(CapabilityDeviceInfo, deviceinfo.ObserveThermal) == SupportAvailable
		reply.AudioEvents = reply.AppEvents && android &&
			(contract.OperationSupport(CapabilityAudio, audio.ObserveRoute) == SupportAvailable ||
				contract.OperationSupport(CapabilityAudio, audio.ObserveInterruptions) == SupportAvailable)
		reply.GeofenceEvents = reply.AppEvents && android &&
			contract.OperationSupport(CapabilityLocation, string(location.ObserveGeofences)) == SupportAvailable
		reply.BackgroundLocationEvents = reply.AppEvents && android &&
			contract.OperationSupport(CapabilityLocation, string(location.ObserveBackground)) == SupportAvailable
		reply.MediaControlEvents = reply.AppEvents && mediaControlsRenderer &&
			contract.OperationSupport(CapabilityMediaControls, mediacontrols.ObserveControls) == SupportAvailable
		reply.MediaControlsUpdates = reply.MediaControlEvents &&
			contract.OperationSupport(CapabilityMediaControls, string(mediacontrols.Publish)) == SupportAvailable &&
			contract.OperationSupport(CapabilityMediaControls, string(mediacontrols.Clear)) == SupportAvailable
		negotiated := contract.clone()
		reply.Contract = &negotiated
		reply.RecoverableCloseDiscard = true
		runtime.connections[reply.Connection] = runtimeConnection{contract: contract, used: runtime.options.Now(), viewport: viewport}
		if !viewport.IsZero() {
			runtime.options.Events.publishViewport(viewport)
		}
		return reply
	}
	runtime.mu.Lock()
	connection, exists := runtime.connections[command.Connection]
	var viewportFailure *ActionError
	if exists {
		connection.used = runtime.options.Now()
		if command.Viewport != nil {
			viewportFailure = updateViewport(&connection, *command.Viewport, runtime.options.Events)
		}
		runtime.connections[command.Connection] = connection
	}
	runtime.mu.Unlock()
	if !exists {
		if command.Kind == "disconnect" {
			return reply
		}
		reply.Error = commandFailure("expired", "This renderer connection expired. Reopen the screen; actions were not retried.")
		return reply
	}
	if viewportFailure != nil {
		reply.Error = viewportFailure
		return reply
	}
	switch command.Kind {
	case "notification-reply":
		if connection.contract.OperationSupport(CapabilityNotifications, notifications.InlineReply) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Inline replies are unavailable.")
			return reply
		}
		event := command.NotificationReply
		if event == nil || event.Validate() != nil {
			reply.Error = commandFailure("invalid_request", "Invalid notification reply.")
			return reply
		}
		if _, err := runtime.app.Resolve(event.Route); err != nil {
			reply.Error = commandFailure("invalid_request", "Unknown notification reply destination.")
			return reply
		}
		return runtime.options.Events.handle(ctx, command, reply)
	case "extension-event":
		event := command.ExtensionEvent
		if event == nil || !runtime.app.extensions.Registered(event.Name) || !validExtensionEventPayload(event.Payload) {
			reply.Error = commandFailure("invalid_request", "Invalid extension event.")
			return reply
		}
		return runtime.options.Events.handle(ctx, command, reply)
	case "lifecycle", "network-interest", "network-change", "battery-interest", "battery-change",
		"thermal-interest", "thermal-change", "locale-interest", "locale-change",
		"audio-visibility", "audio-route-interest", "audio-route-change",
		"audio-interruption-interest", "audio-interruption-change",
		"geofence-interest", "geofence-event",
		"background-location-interest", "background-location-fix", "events-close":
		return runtime.options.Events.handle(ctx, command, reply)
	case "motion-interest", "motion-sample":
		return runtime.options.Events.handleMotion(ctx, command, reply)
	case "media-controls-interest", "media-controls-event", "media-controls-result":
		return runtime.options.Events.handleMediaControls(ctx, command, reply)
	}
	ctx = withRendererContract(ctx, &connection.contract)
	ctx = withViewport(ctx, connection.viewport)
	if command.Kind == "viewport" {
		if !supportsViewport(connection.contract) {
			reply.Error = commandFailure("unsupported", "Viewport updates are unavailable in this renderer.")
			return reply
		}
		if command.Instance == "" {
			// The connection's viewport changed with no screen to render.
			return reply
		}
	}
	scratch := traceFrom(runtime, ctx)
	if scratch != nil {
		scratch.mu.Lock()
		scratch.renderer = connection.contract.Renderer
		scratch.mu.Unlock()
	}
	if command.Kind == "lock" {
		if connection.contract.Capabilities[CapabilityPrivacy] != SupportAvailable {
			reply.Error = commandFailure("unsupported", "Protected screens are unavailable in this renderer.")
			return reply
		}
		runtime.lockConnection(command.Connection)
		return reply
	}
	if command.Kind == "open" || command.Kind == "open-collection" {
		return runtime.open(ctx, command, connection.contract, reply)
	}
	if command.Kind == "disconnect" {
		reply.Error = runtime.disconnect(command.Connection)
		return reply
	}
	runtime.mu.Lock()
	session := runtime.sessions[command.Instance]
	runtime.mu.Unlock()
	if session == nil {
		return runtime.settleRevokedExport(command, reply, "This screen instance expired. Reopen it; actions were not retried.")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.connection != command.Connection {
		reply.Error = commandFailure("expired", "This screen instance is no longer active.")
		return reply
	}
	if scratch != nil {
		action := ""
		if command.Kind == "action" {
			action = command.Action
		}
		// Deferred after the unlock, so it runs first, under the session lock.
		defer runtime.captureSession(scratch, session, action)
	}
	session.used = runtime.options.Now()
	if command.Kind == "ack" {
		return runtime.ack(session, command, reply)
	}
	if session.closed {
		return runtime.settleRevokedExport(command, reply, "This screen instance is no longer active.")
	}
	if command.Kind == "close" {
		if session.active {
			reply.Error = commandFailure("pending", "Wait for the pending action before closing this screen.")
		} else {
			runtime.retireSession(session)
		}
		return reply
	}
	if !runtime.ownsDraft(session) {
		if session.service != nil && (session.service.definition.OCR != nil || withholdStreamShare(&session.service.definition)) {
			runtime.releaseService(session)
		}
		reply.Error = commandFailure("superseded", "This draft was opened in a newer screen. Reopen this editor before making further changes.")
		return reply
	}
	if command.Kind == "viewport" && session.screen.Form != nil {
		// An editor keeps its controls and buffer. Native layouts adapt
		// its fields; the next render uses the new viewport.
		reply.ViewRevision = session.viewRevision
		return reply
	}
	if command.Kind == "render-media" || command.Kind == "render-screen" || command.Kind == "refresh-view" || command.Kind == "viewport" {
		// Read presentation data without replacing the editor instance,
		// checkpointing its inputs, or taking ownership of its draft.
		route, query := session.screen.Route, authorizedQuery(session.screen)
		session.mu.Unlock()
		screen, err := runtime.app.Render(ctx, route, query)
		session.mu.Lock()
		if session.closed || session.screen.Route != route || !runtime.ownsDraft(session) {
			reply.Error = commandFailure("stale", "This screen changed while it was refreshed.")
		} else if err != nil {
			reply.Error = runtime.fail(ctx, err)
		} else if err := connection.contract.Check(screen.Requires); err != nil {
			reply.Error = commandFailure("unsupported", err.Error())
		} else if err := checkScreenOperations(connection.contract, screen); err != nil {
			reply.Error = commandFailure("unsupported", err.Error())
		} else if command.Kind == "refresh-view" || command.Kind == "viewport" {
			// A viewport change renders the screen again for the new
			// window size and answers like refresh-view: a view patch
			// when the renderer can apply one, otherwise the screen.
			adaptScreenForContract(connection.contract, &screen)
			switch {
			case session.privacyRevoked:
				reply.Error = commandFailure("expired", "The protected screen was locked.")
			case session.active || session.presented():
				reply.Error = commandFailure("pending", "Wait for the current action before refreshing the view.")
			case screen.Form != nil:
				reply.Screen = &Screen{Route: screen.Route, Form: &Form{}}
				reply.Changed = true
			case session.screen.Form != nil || (session.screen.Protection == nil) != (screen.Protection == nil):
				reply.Error = commandFailure("stale", "Open the screen again to refresh it.")
			default:
				if screen.Live != nil {
					reply.DataVersion = screen.Live.Version
				}
				canPatch := connection.contract.Capabilities[CapabilityViewPatch] == SupportAvailable &&
					command.ViewRevision != 0 && command.ViewRevision == session.viewRevision &&
					session.screen.View != nil && screen.View != nil &&
					screenMetadataEqualForViewPatch(session.screen, screen)
				if canPatch {
					patch, viewChanged := DiffView(session.screen.View, screen.View)
					compsChanged := !reflect.DeepEqual(session.screen.Components, screen.Components)
					if !viewChanged && !compsChanged {
						reply.Changed = false
						reply.ViewRevision = session.viewRevision
					} else if viewChanged && patch == nil {
						reply.Changed = true
						reply.Screen = &screen
					} else {
						if patch == nil {
							patch = &ViewPatch{Ops: []ViewPatchOp{}}
						}
						patch.BaseRevision = session.viewRevision
						reply.Changed = true
						reply.ViewPatch = patch
						if compsChanged {
							reply.Components = screen.Components
							reply.ComponentsUpdated = true
						}
					}
				} else {
					reply.Changed = true
					reply.Screen = &screen
				}
				session.screen = screen
				if reply.Changed {
					session.viewRevision++
					reply.ViewRevision = session.viewRevision
				}
				session.reclaimSettledActions(maxActionReceipts/2, "")
			}
		} else if command.Kind == "render-screen" {
			adaptScreenForContract(connection.contract, &screen)
			// A refresh can discover a new editor without opening it or
			// exposing its fields before the renderer navigates.
			if screen.Form != nil {
				reply.Screen = &Screen{Route: screen.Route, Form: &Form{}}
			} else {
				if session.screen.Form == nil && (session.screen.Protection == nil) == (screen.Protection == nil) &&
					!session.privacyRevoked && !session.active && !session.presented() {
					session.screen = screen
					session.viewRevision++
					if screen.View != nil && connection.contract.Capabilities[CapabilityViewPatch] == SupportAvailable {
						reply.ViewRevision = session.viewRevision
					}
				}
				reply.Screen = &screen
				if screen.Live != nil {
					reply.DataVersion = screen.Live.Version
				}
			}
		} else {
			adaptScreenForContract(connection.contract, &screen)
			reply.Screen = &Screen{Route: screen.Route, Progress: screen.Progress, Video: screen.Video, Images: screen.Images, Attachments: screen.Attachments,
				FilePreview: screen.FilePreview, Components: screen.Components}
		}
		return reply
	}
	if command.Revision < session.revision {
		reply.Error = commandFailure("stale", "A newer editor checkpoint is already present.")
		return reply
	}
	if command.Kind == "watch" {
		return runtime.watch(ctx, session, command, reply)
	}
	switch command.Kind {
	case "action", "complete", "respond", "file-result", "service-result":
		if _, retired := session.retiredActionIDs[command.RequestID]; retired {
			reply.Error = commandFailure("conflict", "This request has already settled and its receipt was reclaimed.")
			return reply
		}
	}
	replay := false
	reconcileAppend := false
	var unapplied *DraftAppend
	if (command.Kind == "complete" || command.Kind == "checkpoint") &&
		command.UnappliedRevision != nil && *command.UnappliedRevision == session.appendRevision &&
		session.appendRequest != "" && session.appendRequest == command.RequestID {
		if record := session.actions[command.RequestID]; record != nil {
			unapplied = record.draftAppend
		}
	}
	switch command.Kind {
	case "respond", "file-result", "service-result":
		replay = session.actions[command.RequestID] != nil
	case "complete":
		// A lost completion can be read again with the pre-insertion buffer.
		record := session.actions[command.RequestID]
		replay = record != nil && record.settled && record.draftAppend != nil && command.Revision == session.revision
		// Only the renderer knows whether the previous reply reached the controls.
		// An ordinary newer buffer may intentionally omit the appended text.
		if unapplied != nil && command.Revision > session.revision {
			// Omitted fields already retain the runtime's appended value.
			_, reconcileAppend = command.Values[unapplied.Field]
		}
	case "checkpoint":
		// A delayed checkpoint of the pre-append buffer must not overwrite
		// an already displayed or subsequently edited draft.
		if command.UnappliedRevision != nil && unapplied == nil {
			reply.Error = commandFailure("stale", "The draft append has already changed.")
			return reply
		}
	}
	if !replay {
		runtime.cancelWatch(session)
	}
	if command.Kind != "action" {
		command.Values = maps.Clone(command.Values)
		omitSecureValues(session.screen, command.Values)
		omitSecureViewValue(session.screen, "", command.Values)
	}
	if _, _, err := runtime.app.resolve(session.screen.Route, command.Values); err != nil {
		reply.Error = commandFailure("invalid_request", "Invalid field values.")
		return reply
	}
	draftValues := command.Values
	if len(command.DraftNumbers) != 0 {
		var ok bool
		draftValues, ok = commandValuesWithDraftNumbers(session.screen, command)
		if !ok || connection.contract.Capabilities[CapabilityNumberField] != SupportAvailable {
			reply.Error = commandFailure("invalid_request", "Invalid numeric draft fields.")
			return reply
		}
		if _, _, err := runtime.app.resolve(session.screen.Route, draftValues); err != nil {
			reply.Error = commandFailure("invalid_request", "Invalid field values.")
			return reply
		}
	}
	// Persist the latest input with the unseen append, without consuming it.
	if command.Kind == "checkpoint" && unapplied != nil {
		if _, supplied := draftValues[unapplied.Field]; supplied {
			if failure := appendDraftText(draftValues, unapplied); failure != nil {
				reply.Error = failure
				return reply
			}
		}
	}
	// The continuation checks its input identity before returning the cached
	// result. A replay must leave the live editor and its revision alone.
	if !replay {
		if unapplied == nil || reconcileAppend {
			session.appendRequest = ""
		}
		session.revision = command.Revision
	}
	if !replay && session.editor != nil && command.Kind != "action" {
		if command.Kind == "complete" {
			record := session.actions[command.RequestID]
			// An admitted save matches the normalized snapshot it submitted.
			if record != nil && record.submitted != nil {
				draftValues = command.Values
			}
		}
		values := currentEditorValues(session, draftValues)
		if failure := editorFieldChanges(session.screen, values); failure != nil {
			reply.Error, reply.Editor = failure, runtime.editorState(session)
			return reply
		}
		session.editor.Checkpoint(values)
	}
	switch command.Kind {
	case "checkpoint", "leave":
		if command.Kind == "leave" && session.presented() {
			reply.Error = commandFailure("pending", "Finish the presented task before leaving this screen.")
			return reply
		}
		discardOnClose := command.Kind == "leave" && command.Choice == "discard-on-close"
		if discardOnClose && session.uncertain {
			reply.Error, reply.Editor = commandFailure("pending", "Resolve the pending edit before closing this screen."), runtime.editorState(session)
			return reply
		}
		if (command.Choice == "discard" || discardOnClose) && session.editor != nil {
			snapshot := session.editor.Snapshot()
			if !snapshot.Pending && snapshot.Outcome != behavior.SaveUnknown {
				if failure := runtime.clearDraft(ctx, session); failure != nil {
					reply.Error, reply.Editor = failure, runtime.editorState(session)
					return reply
				}
				session.editor.Checkpoint(snapshot.Baseline)
				if discardOnClose {
					// A later window can still veto quit. Leave the original
					// durable baseline available for a recovery checkpoint.
					reply.Editor = runtime.editorState(session)
					return reply
				}
				session.restoreBaseline = nil
			}
		}
		reply.Error = runtime.persist(ctx, session)
		reply.Editor = runtime.editorState(session)
		if command.Kind == "leave" && command.Choice == "keep" && reply.Error == nil && reply.Editor != nil && !reply.Editor.Pending && !reply.Editor.Unknown && reply.Editor.DraftStored {
			reply.Editor.CanLeave = true
		}
	case "action":
		return runtime.action(ctx, session, command, reply)
	case "respond":
		return runtime.respond(ctx, session, command, reply)
	case "file-result":
		return runtime.fileResult(ctx, session, command, reply)
	case "service-result":
		return runtime.serviceResult(ctx, session, command, reply)
	case "complete":
		return runtime.complete(ctx, session, command, reply, reconcileAppend)
	default:
		reply.Error = commandFailure("invalid_request", "Unknown mobile command.")
	}
	return reply
}

func (runtime *Runtime) open(ctx context.Context, command Command, contract Contract, reply Reply) Reply {
	collectionOnly := command.Kind == "open-collection"
	runtime.mu.Lock()
	privacyGeneration := runtime.privacyGeneration
	runtime.mu.Unlock()
	screen, err := runtime.app.Render(ctx, command.Route, command.Values)
	if err != nil {
		reply.Error = runtime.fail(ctx, err)
		return reply
	}
	if err := contract.Check(screen.Requires); err != nil {
		runtime.noteRefused(ctx, contract, screen.Requires)
		reply.Error = commandFailure("unsupported", err.Error())
		return reply
	}
	if err := checkScreenOperations(contract, screen); err != nil {
		runtime.noteRefusedCapability(ctx, CapabilityVideo)
		reply.Error = commandFailure("unsupported", err.Error())
		return reply
	}
	adaptScreenForContract(contract, &screen)
	if collectionOnly && (screen.List == nil || screen.Form != nil) {
		// The renderer can navigate to the route after accepting the read.
		// A collection read never creates an editor or claims its draft.
		reply.Instance = ""
		reply.Screen = &Screen{Route: screen.Route}
		if screen.Form != nil {
			reply.Screen.Form = &Form{}
		}
		return reply
	}
	reply.Instance = runtimeID()
	session := &runtimeSession{instance: reply.Instance, connection: command.Connection, contract: contract, screen: screen, used: runtime.options.Now(), actions: make(map[string]*runtimeAction), effects: make(map[string]EffectReceipt)}
	if screen.Form != nil {
		baseline := editorValues(screen, nil)
		session.editor, err = behavior.NewEditor(reply.Instance, screen.Route, baseline)
		if err != nil {
			reply.Error = commandFailure("internal", "The editor could not be initialized safely.")
			return reply
		}
		if screen.Form.Draft != nil {
			session.draftKey = screen.Form.Draft.Key
		}
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if screen.Protection != nil && privacyGeneration != runtime.privacyGeneration {
		reply.Instance = ""
		reply.Error = commandFailure("expired", "This protected screen was locked while opening. Open it again to authenticate.")
		return reply
	}
	runtime.expire()
	if _, exists := runtime.connections[command.Connection]; !exists {
		reply.Instance = ""
		reply.Error = commandFailure("expired", "This renderer connection is no longer active.")
		return reply
	}
	if len(runtime.sessions) >= runtime.options.MaxSessions {
		reply.Instance = ""
		reply.Error = commandFailure("busy", "Too many active screens. Close an unused screen before continuing.")
		return reply
	}
	previousOwner := ""
	if runtime.options.Drafts != nil && session.draftKey != "" {
		var failure *ActionError
		if previousOwner, failure = runtime.restoreDraft(ctx, session, reply.Instance); failure != nil {
			reply.Instance, reply.Error = "", failure
			return reply
		}
	}
	runtime.sessions[reply.Instance] = session
	reply.Screen, reply.Editor = &screen, runtime.editorState(session)
	if screen.View != nil && contract.Capabilities[CapabilityViewPatch] == SupportAvailable {
		session.viewRevision = 1
		reply.ViewRevision = session.viewRevision
	}
	if screen.Live != nil {
		reply.DataVersion = screen.Live.Version
	}
	if collectionOnly {
		// A pending collection read leaves other sessions active. The client
		// closes either the old instance on commit or the unused replacement.
		return reply
	}
	for id, previous := range runtime.sessions {
		if previous == session {
			continue
		}
		previous.mu.Lock()
		if id == previousOwner && previous.service != nil && (previous.service.definition.OCR != nil || withholdStreamShare(&previous.service.definition)) {
			runtime.releaseService(previous)
		}
		if previous.connection == command.Connection || runtime.options.Drafts != nil && session.draftKey != "" && previous.draftKey == session.draftKey {
			runtime.cancelWatch(previous)
			previous.watchRetired = true
		}
		previous.mu.Unlock()
	}
	return reply
}

func (runtime *Runtime) action(ctx context.Context, session *runtimeSession, command Command, reply Reply) Reply {
	if session.presented() {
		reply.Error = commandFailure("pending", "Finish the presented task before starting another action.")
		return reply
	}
	if command.RequestID == "" || len(command.RequestID) > 128 {
		reply.Error = commandFailure("invalid_request", "An action request identity is required.")
		return reply
	}
	var inputHash [sha256.Size]byte
	actionValues := maps.Clone(command.Values)
	omitSecureValues(session.screen, actionValues)
	omitSecureViewValue(session.screen, command.Action, actionValues)
	if len(actionValues) != len(command.Values) || len(command.DraftNumbers) != 0 {
		// Compare the full submission on retries without caching secure input.
		encoded, _ := json.Marshal(struct {
			Values, DraftNumbers map[string]string
		}{command.Values, command.DraftNumbers})
		inputHash = runtime.retryHash(encoded)
	}
	if previous := session.actions[command.RequestID]; previous != nil {
		if previous.action != command.Action || previous.actionValues != inputHash || !maps.Equal(previous.values, actionValues) ||
			(previous.dropRevision != nil) != command.FileDrop ||
			command.FileDrop && *previous.dropRevision != command.Revision {
			reply.Error = commandFailure("conflict", "An action identity cannot be reused for different input.")
		} else if !previous.finished {
			reply.Error = commandFailure("pending", "This action is already running.")
		} else {
			response := previous.response
			response.Service = actionService(response.Service, session.contract.Renderer)
			adaptResponseForContract(session.contract, &response)
			reply.Response, reply.Error = &response, previous.failure
		}
		reply.Editor = runtime.editorState(session)
		return reply
	}
	if command.FileDrop {
		if session.contract.OperationSupport(CapabilityFiles, FileDropOperation) != SupportAvailable {
			reply.Error = commandFailure("unsupported", "File drop is unavailable in this renderer.")
			return reply
		}
		if command.Action == "" || command.Action != session.screen.FileDropAction {
			reply.Error = commandFailure("invalid_request", "This screen does not accept the dropped file.")
			return reply
		}
		// A lost completion can leave the renderer showing a stale drop target.
		if editor := runtime.editorState(session); editor != nil && (editor.Pending || editor.Unknown) {
			reply.Editor = editor
			if editor.Pending {
				reply.Error = commandFailure(string(behavior.ReasonPending), "Wait for the save to finish before importing a file.")
			} else {
				reply.Error = commandFailure(string(behavior.ReasonUnknown), "Check whether the save succeeded before importing a file.")
			}
			return reply
		}
	}
	if session.screen.isReorderAction(command.Action) &&
		session.contract.Capabilities[CapabilityListReorder] != SupportAvailable {
		reply.Error = commandFailure("unsupported", "List reordering is unavailable in this renderer.")
		return reply
	}
	if !session.active && len(session.actions) >= maxActionReceipts {
		session.reclaimSettledActions(maxActionReceipts/2, "")
	}
	if session.active || len(session.actions) >= maxActionReceipts {
		reply.Error = commandFailure("pending", "An action is pending, or this screen must be reopened before another action.")
		return reply
	}
	values := maps.Clone(command.Values)
	if session.editor != nil {
		values = map[string]string(currentEditorValues(session, command.Values))
		for key, value := range command.Values {
			values[key] = value
		}
	}
	inputValues := values
	values, definition, err := submittedComponents(session.screen, command.Action, values, !command.FileDrop)
	if err != nil {
		if session.editor != nil {
			fields := editorValues(session.screen, inputValues)
			maps.Copy(fields, command.DraftNumbers)
			_, unavailable := availableAction(session.screen, command.Action, inputValues)
			if unavailable == nil && editorFieldChanges(session.screen, fields) == nil {
				session.editor.Checkpoint(fields)
				runtime.persist(ctx, session)
			}
		}
		reply.Error, reply.Editor = runtime.fail(ctx, err), runtime.editorState(session)
		if errors.Is(err, ErrUnknownAction) {
			reply.Error = commandFailure("invalid_request", "Choose an available action.")
		}
		return reply
	}
	record := &runtimeAction{action: command.Action, actionValues: inputHash, values: actionValues, sourceAction: command.Action, inputValues: maps.Clone(values), effectIDs: make(map[string]string)}
	omitSecureValues(session.screen, record.inputValues)
	omitSecureViewValue(session.screen, command.Action, record.inputValues)
	if command.FileDrop {
		revision := command.Revision
		record.dropRevision = &revision
	}
	if session.editor != nil {
		fields := editorValues(session.screen, values)
		if !definition.Commit {
			maps.Copy(fields, command.DraftNumbers)
		}
		session.editor.Checkpoint(fields)
	}
	if definition.Commit && session.editor != nil {
		begin := session.editor.Begin(editorValues(session.screen, values))
		if !begin.Admitted {
			reply.Error = commandFailure(string(begin.Reason), "This save cannot be retried yet. Inspect the saved notes before trying again.")
			reply.Editor = runtime.editorState(session)
			return reply
		}
		record.submitted = begin.Submission
	}
	if failure := runtime.persist(ctx, session); failure != nil {
		if record.submitted != nil {
			session.editor.Complete(behavior.Result{InstanceID: record.submitted.InstanceID, Token: record.submitted.Token, Revision: record.submitted.Revision, Outcome: behavior.SaveFailed}, editorValues(session.screen, values))
		}
		reply.Error, reply.Editor = failure, runtime.editorState(session)
		return reply
	}
	session.recordAction(command.RequestID, record)
	session.active = true
	screen := runtime.actionScreen(session)
	session.mu.Unlock()
	if definition.Commit {
		runtime.mutations.Lock()
	}
	response, err := runtime.app.dispatch(ctx, screen.Route, command.Action, values, &screen, !command.FileDrop)
	if definition.Commit {
		runtime.mutations.Unlock()
	}
	session.mu.Lock()
	session.active, record.finished, record.response = false, true, response
	if err != nil {
		record.failure = runtime.fail(ctx, err)
		record.unknown = definition.Commit && record.failure.Code == "internal"
		if record.unknown {
			record.failure = commandFailure("unknown", "The save outcome is unknown. It may have succeeded. Your draft is retained; inspect the notes before saving again.")
			if session.editor == nil {
				session.uncertain = true
			}
		}
	}
	if command.FileDrop && record.failure == nil && (response.Files == nil || response.Files.StreamPick == nil) {
		record.response = Response{Version: 1}
		record.failure = commandFailure("validation", "This action does not import a streamed file.")
	}
	if runtime.finishRevoked(session, &reply) {
		return reply
	}
	observed := record.response
	observed.Service = actionService(observed.Service, session.contract.Renderer)
	adaptResponseForContract(session.contract, &observed)
	reply.Response, reply.Error, reply.Editor = &observed, record.failure, runtime.editorState(session)
	return reply
}

// Withhold sensitive payloads from initial and replayed action replies until
// complete checks the renderer contract and issues a service ID.
func actionService(request *ServiceRequest, renderer string) *ServiceRequest {
	if request != nil && (request.Print != nil || request.SavePhoto != nil || request.Orientation != nil || request.Passkey != nil ||
		withholdNotificationAttachment(request) ||
		withholdNFCWrite(request) ||
		withholdBackgroundLocation(request) ||
		withholdStreamShare(request) ||
		request.Speech != nil && (request.Speech.Policy == speech.RequireOnDevice || renderer == "uikit") ||
		withholdClipboard(request) ||
		renderer == "appkit" && request.Share != nil) {
		return nil
	}
	return cloneService(request)
}

func appendDraftText(values map[string]string, edit *DraftAppend) *ActionError {
	body := values[edit.Field]
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if len(body)+len(edit.Text) > behavior.MaxDraftBytes {
		return commandFailure("validation", "The contact details would make this draft too large.")
	}
	values[edit.Field] = body + edit.Text
	return nil
}

func (runtime *Runtime) complete(ctx context.Context, session *runtimeSession, command Command, reply Reply, reconcileAppend bool) Reply {
	record := session.actions[command.RequestID]
	// file-result claims the ticket and records the request under this lock
	// before running a continuation. Only an undelivered result can leave
	// the matching ticket unclaimed with no receipt.
	if pending := session.files; record == nil && pending != nil && pending.id == command.FileID &&
		!pending.resolved && command.RequestID != "" && len(command.RequestID) <= 128 {
		runtime.releaseFiles(session)
		reply.Editor = runtime.editorState(session)
		reply.Error = commandFailure("unknown", "The file result was not received. The operation was not retried.")
		return reply
	}
	if record == nil || !record.finished {
		reply.Error = commandFailure("pending", "No completed action is available for this request.")
		if record != nil && command.FileID != "" && record.resolves == command.FileID {
			// The result arrived and owns this task. The renderer can wait
			// for its receipt without resubmitting the continuation.
			reply.FileID = command.FileID
		}
		return reply
	}
	if record.admittingService {
		reply.Error = commandFailure("pending", "The service request is being admitted.")
		return reply
	}
	if !record.settled && record.submitted != nil {
		outcome := behavior.SaveSucceeded
		if record.failure != nil {
			outcome = behavior.SaveFailed
		}
		if record.unknown {
			outcome = behavior.SaveUnknown
		}
		result := behavior.Result{InstanceID: record.submitted.InstanceID, Token: record.submitted.Token, Revision: record.submitted.Revision, Outcome: outcome}
		if record.failure != nil {
			result.Message, result.FieldErrors = record.failure.Message, behavior.FieldErrors(record.failure.Fields)
		}
		if record.response.Saved != nil {
			result.Values = maps.Clone(record.submitted.Values)
			maps.Copy(result.Values, behavior.Values(record.response.Saved.Values))
			omitSecureValues(session.screen, result.Values)
			result.SavedRoute = record.response.Saved.Route
		}
		session.editor.Complete(result, currentEditorValues(session, command.Values))
		if record.response.Saved != nil && record.failure == nil {
			session.restoreBaseline = nil
			saved := record.response.Saved
			form := *session.screen.Form
			form.Fields = append([]Field(nil), form.Fields...)
			for index := range form.Fields {
				form.Fields[index].Value = result.Values[form.Fields[index].Key]
			}
			session.screen.Form = &form
			if saved.DraftKey != "" && saved.DraftKey != session.draftKey {
				session.nextDraftKey = saved.DraftKey
			}
			session.screen.Route = saved.Route
		}
	}
	if edit := record.draftAppend; edit != nil && (!record.settled || reconcileAppend) && record.failure == nil {
		values := session.editor.Snapshot().Current
		if record.failure = appendDraftText(values, edit); record.failure == nil {
			session.editor.Checkpoint(values)
			session.appendRequest = command.RequestID
		}
	}
	reply.DraftAppended = session.appendRequest != "" && session.appendRequest == command.RequestID
	if reply.DraftAppended {
		session.appendRevision = command.Revision
	}
	record.settled = true
	if withholdClipboard(record.response.Service) || withholdNotificationAttachment(record.response.Service) || withholdNFCWrite(record.response.Service) || withholdBackgroundLocation(record.response.Service) || withholdStreamShare(record.response.Service) {
		record.admittingService = true
		defer func() {
			record.admittingService = false
			if reply.Error != nil && reply.Error.Code != "pending" {
				record.response.Service = nil
				record.serviceFailure = reply.Error
			}
		}()
	}
	if record.resolves != "" && session.presentation != nil && session.presentation.id == record.resolves {
		runtime.releasePresentation(session)
	}
	if record.resolves != "" && session.files != nil && session.files.id == record.resolves {
		runtime.releaseFiles(session)
	}
	if record.resolves != "" && session.service != nil && session.service.id == record.resolves {
		runtime.releaseService(session)
	}
	persistFailure := runtime.persist(ctx, session)
	reply.Editor, reply.Error = runtime.editorState(session), record.failure
	if record.serviceFailure != nil {
		reply.Error = record.serviceFailure
	}
	response := record.response
	if persistFailure != nil {
		reply.Error = persistFailure
		response.Screen, response.Navigation, response.Presentation, response.Files, response.Service = nil, nil, nil, nil, nil
		response.Share, response.Haptic, response.Announcement, response.ClearDraft = "", "", "", false
		reply.Response = &response
		return reply
	}
	if reply.Editor != nil && !reply.Editor.CanNavigate {
		response.ClearDraft = false
		if response.Navigation != nil {
			forward := response.Navigation.Kind == "push" || response.Navigation.Kind == "sheet"
			preserved := record.submitted == nil && forward && !reply.Editor.Pending && !reply.Editor.Unknown && reply.Editor.DraftStored
			if !preserved {
				response.Navigation = nil
				if record.submitted == nil && reply.Error == nil {
					reply.Error = commandFailure("unsaved_changes", "Save your changes before opening another screen; the current draft could not be safely preserved.")
				}
			}
		}
	}
	if record.response.Navigation != nil && (record.response.Navigation.Kind == "push" || record.response.Navigation.Kind == "sheet") {
		response.Screen = nil
	}
	adaptResponseForContract(session.contract, &response)
	for name, present := range map[string]bool{"share": response.Share != "", "haptic": response.Haptic != "", "navigation": response.Navigation != nil, "announcement": response.Announcement != ""} {
		if present && record.effectIDs[name] == "" {
			record.effectIDs[name] = runtimeID()
		}
	}
	reply.Response, reply.EffectIDs = &response, maps.Clone(record.effectIDs)
	runtime.present(session, record, &reply)
	runtime.presentFiles(session, record, &reply)
	runtime.presentService(ctx, session, record, command, &reply)
	return reply
}

func (runtime *Runtime) editorState(session *runtimeSession) *EditorState {
	if session.editor == nil {
		return nil
	}
	snapshot := session.editor.Snapshot()
	leave := session.editor.Leave(snapshot.Current)
	return &EditorState{Baseline: snapshot.Baseline, Values: snapshot.Current, Revision: session.revision, Dirty: snapshot.Dirty, Pending: snapshot.Pending,
		Unknown: snapshot.Outcome == behavior.SaveUnknown || session.uncertain, Restored: session.restored, DraftStored: session.draftStored,
		CanLeave: leave.Disposition == behavior.LeaveAllow && !session.uncertain && session.service == nil && !session.draftFailed, CanNavigate: !snapshot.Dirty && !snapshot.Pending && snapshot.Outcome != behavior.SaveUnknown && !session.uncertain && !session.draftFailed,
		Fields: snapshot.FieldErrors, Message: snapshot.Message}
}

func (runtime *Runtime) persist(ctx context.Context, session *runtimeSession) (failure *ActionError) {
	defer func() { session.draftFailed = failure != nil }()
	if session.editor == nil || runtime.options.Drafts == nil || session.draftKey == "" && session.nextDraftKey == "" {
		return nil
	}
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	snapshot := session.editor.Snapshot()
	if session.draftKey != "" && runtime.draftOwners[session.draftKey].instance != snapshot.InstanceID {
		session.draftStored = false
		return commandFailure("superseded", "This draft was opened in a newer screen. Reopen this editor before making further changes.")
	}
	if session.restoreBaseline != nil {
		snapshot.Baseline = maps.Clone(session.restoreBaseline)
		snapshot.Dirty = !maps.Equal(snapshot.Current, snapshot.Baseline)
	}
	if session.nextDraftKey != "" {
		if owner := runtime.draftOwners[session.nextDraftKey].instance; owner != "" && owner != snapshot.InstanceID {
			session.draftStored = false
			return commandFailure("superseded", "The saved draft belongs to a newer screen. Reopen this editor before making further changes.")
		}
		if err := runtime.options.Drafts.Put(ctx, session.nextDraftKey, snapshot); err != nil {
			session.draftStored = false
			return draftFailure()
		}
		runtime.draftOwners[session.nextDraftKey] = session.draftOwner(snapshot.InstanceID)
		if failure := runtime.clearDraftLocked(ctx, session); failure != nil {
			return failure
		}
		delete(runtime.draftOwners, session.draftKey)
		session.draftKey, session.nextDraftKey = session.nextDraftKey, ""
		revision := snapshot.DraftRevision()
		session.draft, session.draftStored = &revision, true
	}
	clean := !snapshot.Dirty && !snapshot.Pending && snapshot.Outcome != behavior.SaveUnknown
	if clean && session.draft == nil {
		return nil
	}
	if err := runtime.options.Drafts.Put(ctx, session.draftKey, snapshot); err != nil {
		if session.draft == nil {
			revision := snapshot.DraftRevision()
			session.draft = &revision
		}
		session.draftStored = false
		return draftFailure()
	}
	revision := snapshot.DraftRevision()
	session.draft, session.draftStored = &revision, true
	if clean {
		return runtime.clearDraftLocked(ctx, session)
	}
	return nil
}

func (runtime *Runtime) clearDraft(ctx context.Context, session *runtimeSession) *ActionError {
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	failure := runtime.clearDraftLocked(ctx, session)
	session.draftFailed = failure != nil
	return failure
}

func (runtime *Runtime) clearDraftLocked(ctx context.Context, session *runtimeSession) *ActionError {
	if runtime.options.Drafts != nil && session.editor != nil && session.draftKey != "" && runtime.draftOwners[session.draftKey].instance != session.editor.Snapshot().InstanceID {
		return commandFailure("superseded", "This draft was opened in a newer screen. Reopen this editor before making further changes.")
	}
	if runtime.options.Drafts != nil && session.draft != nil {
		cleared, err := runtime.options.Drafts.ClearIfRevision(ctx, session.draftKey, *session.draft)
		if err == nil && !cleared {
			_, found, loadErr := runtime.options.Drafts.Load(ctx, session.draftKey)
			if loadErr != nil || found {
				err = behavior.ErrDraftConflict
			}
		}
		if err != nil {
			session.draftStored = false
			return draftFailure()
		}
		session.draft, session.draftStored = nil, true
	}
	return nil
}

func draftFailure() *ActionError {
	return commandFailure("draft", "Your local draft could not be safely stored or cleared. Your text is still here; retry after local storage is available.")
}

func (runtime *Runtime) ownsDraft(session *runtimeSession) bool {
	if runtime.options.Drafts == nil || session.draftKey == "" || session.editor == nil {
		return true
	}
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	instance := session.editor.Snapshot().InstanceID
	if session.nextDraftKey != "" {
		if owner := runtime.draftOwners[session.nextDraftKey].instance; owner != "" && owner != instance {
			return false
		}
	}
	return runtime.draftOwners[session.draftKey].instance == instance
}

func (runtime *Runtime) releaseDraft(session *runtimeSession) {
	if session.editor == nil {
		return
	}
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	for _, key := range []string{session.draftKey, session.nextDraftKey} {
		if runtime.draftOwners[key].instance == session.editor.Snapshot().InstanceID {
			delete(runtime.draftOwners, key)
		}
	}
}

func (runtime *Runtime) ack(session *runtimeSession, command Command, reply Reply) Reply {
	receipt := command.Receipt
	record := session.actions[command.RequestID]
	valid := false
	if receipt != nil && record != nil && len(receipt.Message) <= 512 {
		for name, identifier := range record.effectIDs {
			capability := map[string]Capability{"share": CapabilityShare, "haptic": CapabilityHaptics, "navigation": CapabilityNavigation, "announcement": CapabilityAnnouncement}[name]
			valid = valid || (identifier == receipt.ID && capability == receipt.Capability)
		}
	}
	if !valid || !knownCapability(receipt.Capability) {
		reply.Error = commandFailure("invalid_request", "Unknown presentation effect receipt.")
		return reply
	}
	switch receipt.Status {
	case EffectCompleted, EffectCancelled, EffectUnsupported, EffectDenied, EffectFailed:
	default:
		reply.Error = commandFailure("invalid_request", "Unknown presentation effect outcome.")
		return reply
	}
	if previous, exists := session.effects[receipt.ID]; exists && previous != *receipt {
		reply.Error = commandFailure("conflict", "This effect already has an observed outcome.")
		return reply
	}
	session.effects[receipt.ID] = *receipt
	if session.appendRequest == command.RequestID {
		session.appendRequest = ""
	}
	reply.Effects = []EffectReceipt{*receipt}
	return reply
}

func (runtime *Runtime) expire() {
	now := runtime.options.Now()
	for identifier, session := range runtime.sessions {
		session.mu.Lock()
		idle := session.contract.Capabilities[CapabilitySecondaryWindows] != SupportAvailable && now.Sub(session.used) > runtime.options.IdleTimeout
		if !session.active && (session.closed || idle) {
			runtime.retireSession(session)
			delete(runtime.sessions, identifier)
		}
		session.mu.Unlock()
	}
	for identifier, connection := range runtime.connections {
		// Win32 releases its own connections. An idle window can still be
		// showing a draft or waiting for a system dialog to answer.
		if connection.idle(now, runtime.options.IdleTimeout) {
			delete(runtime.connections, identifier)
			runtime.options.Events.detach(identifier)
		}
	}
	runtime.reapRevokedExports()
}

func editorValues(screen Screen, values map[string]string) behavior.Values {
	fields := make(behavior.Values)
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			if field.Kind == FieldSecureText {
				continue
			}
			value, exists := values[field.Key]
			if !exists {
				value = field.Value
			}
			fields[field.Key] = value
		}
	}
	return fields
}

// commandValuesWithDraftNumbers builds the draft snapshot independently of the
// values offered to handlers. Only submitted, editable number fields can differ.
func commandValuesWithDraftNumbers(screen Screen, command Command) (map[string]string, bool) {
	switch command.Kind {
	case "action", "respond", "file-result", "service-result", "complete":
	default:
		return nil, false
	}
	if screen.Form == nil {
		return nil, false
	}
	values := maps.Clone(command.Values)
	matched := 0
	for _, field := range screen.Form.Fields {
		raw, supplied := command.DraftNumbers[field.Key]
		if !supplied {
			continue
		}
		if _, submitted := values[field.Key]; !submitted || field.Kind != "number" || field.Disabled || field.ReadOnly {
			return nil, false
		}
		values[field.Key] = raw
		matched++
	}
	return values, matched == len(command.DraftNumbers)
}

func currentEditorValues(session *runtimeSession, values map[string]string) behavior.Values {
	current := session.editor.Snapshot().Current
	if current == nil {
		current = make(behavior.Values)
	}
	maps.Copy(current, behavior.Values(values))
	return editorValues(session.screen, current)
}

func continuationValues(session *runtimeSession, action string, original, submitted map[string]string) (map[string]string, error) {
	values := maps.Clone(original)
	if values == nil {
		values = make(map[string]string)
	}
	if session.editor != nil {
		maps.Copy(values, map[string]string(currentEditorValues(session, submitted)))
	}
	maps.Copy(values, submitted)
	if values["row"] != original["row"] {
		return nil, invalidComponents(map[string]string{"row": "The presented row target cannot change."})
	}
	var selection *Selection
	var rows map[string]bool
	switch {
	case session.screen.List != nil && session.screen.List.Selection != nil:
		selection, rows = session.screen.List.Selection, listRows(*session.screen.List)
	case session.screen.Table != nil && session.screen.Table.Selection != nil:
		selection, rows = session.screen.Table.Selection, tableRows(*session.screen.Table)
	}
	if selection != nil {
		selected, err := behavior.DecodeSelection(values[selection.Key], rows, selection.Maximum)
		if err != nil {
			return nil, invalidComponents(map[string]string{selection.Key: err.Error()})
		}
		encoded, _ := json.Marshal(selected)
		if string(encoded) != original[selection.Key] {
			return nil, invalidComponents(map[string]string{selection.Key: "The presented collection selection cannot change."})
		}
	}
	values, _, err := submittedComponents(session.screen, action, values, false)
	return values, err
}

// editorFieldChanges rejects values the renderer cannot show. Text edits,
// including incomplete numeric text, can still be recovered from a draft.
func editorFieldChanges(screen Screen, values map[string]string) *ActionError {
	fields := make(map[string]string)
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			if field.Disabled && values[field.Key] != field.Value {
				fields[field.Key] = "This control is disabled."
			} else if field.Kind == "slider" {
				if message := fieldValueError(field, values[field.Key], false); message != "" {
					fields[field.Key] = message
				}
			}
		}
	}
	if len(fields) != 0 {
		return invalidComponents(fields)
	}
	return nil
}

func commandFailure(code, message string) *ActionError {
	return &ActionError{Code: code, Message: message}
}

func safeFailure(err error) *ActionError {
	var failure *ActionError
	if errors.As(err, &failure) {
		switch failure.Code {
		case "validation", "not_found", "forbidden", "conflict":
			return &ActionError{Code: failure.Code, Message: failure.Message, Fields: maps.Clone(failure.Fields)}
		}
	}
	return commandFailure("internal", "Could not complete the action. Your text is still here.")
}

func runtimeID() string {
	var identifier [16]byte
	if _, err := rand.Read(identifier[:]); err != nil {
		panic("nativeui: secure instance identity unavailable")
	}
	return hex.EncodeToString(identifier[:])
}
