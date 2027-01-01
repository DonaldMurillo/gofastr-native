package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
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
	composerDraft   *composerDraft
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

	refreshGeneration uint64
	mediaGeneration   uint64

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
		return runtime.hello(command, reply)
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
	return runtime.handleSession(ctx, connection.contract, command, reply)
}

type instanceKey struct{}
type refreshRenderKey struct{}

func withInstance(ctx context.Context, instance string) context.Context {
	return context.WithValue(ctx, instanceKey{}, instance)
}

func instanceFrom(ctx context.Context) string {
	id, _ := ctx.Value(instanceKey{}).(string)
	return id
}

func withRefreshRender(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshRenderKey{}, true)
}

func refreshFrom(ctx context.Context) bool {
	ok, _ := ctx.Value(refreshRenderKey{}).(bool)
	return ok
}

func (runtime *Runtime) handleSession(ctx context.Context, contract Contract, command Command, reply Reply) Reply {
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
	ctx = withInstance(ctx, session.instance)
	scratch := traceFrom(runtime, ctx)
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
	if command.Kind == "composer-draft" {
		reply.Error = runtime.checkpointComposer(ctx, session, command)
		return reply
	}
	if command.Kind == "viewport" && session.screen.Form != nil {
		// An editor keeps its controls and buffer. Native layouts adapt
		// its fields; the next render uses the new viewport.
		reply.ViewRevision = session.viewRevision
		return reply
	}
	if command.Kind == "render-media" || command.Kind == "render-screen" || command.Kind == "refresh-view" || command.Kind == "viewport" {
		return runtime.refreshScreen(ctx, session, contract, command, reply)
	}
	return runtime.updateSession(ctx, session, contract, command, reply)
}

// withoutLock lets app callbacks reenter the runtime. Restore the lock
// even if a callback panics, since handleSession defers its unlock.
func (session *runtimeSession) withoutLock(run func()) {
	session.mu.Unlock()
	defer session.mu.Lock()
	run()
}

// A retry or a result from an obsolete task can read a receipt or
// report an error, but its buffer cannot replace the current draft.
func (session *runtimeSession) acceptsTaskInput(command Command) bool {
	if command.RequestID == "" || len(command.RequestID) > 128 || session.actions[command.RequestID] != nil {
		return false
	}
	switch command.Kind {
	case "respond":
		p := session.presentation
		return p != nil && p.id == command.PresentationID && !p.resolved
	case "file-result":
		p := session.files
		return command.FileResult != nil && p != nil && p.id == command.FileID && !p.resolved
	case "service-result":
		p := session.service
		return command.ServiceResult != nil && p != nil && p.id == command.ServiceID && !p.resolved
	}
	return command.Kind == "action"
}

func (session *runtimeSession) unappliedDraftAppend(command Command) *DraftAppend {
	if (command.Kind != "complete" && command.Kind != "checkpoint") ||
		command.UnappliedRevision == nil || *command.UnappliedRevision != session.appendRevision ||
		session.appendRequest == "" || session.appendRequest != command.RequestID {
		return nil
	}
	if record := session.actions[command.RequestID]; record != nil {
		return record.draftAppend
	}
	return nil
}

// updateSession processes an editor revision or action with session.mu held.
func (runtime *Runtime) updateSession(ctx context.Context, session *runtimeSession, contract Contract, command Command, reply Reply) Reply {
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
	case "checkpoint", "leave":
	default:
		reply.Error = commandFailure("invalid_request", "Unknown mobile command.")
		return reply
	}
	acceptInput := true
	reconcileAppend := false
	unapplied := session.unappliedDraftAppend(command)
	switch command.Kind {
	case "action", "respond", "file-result", "service-result":
		acceptInput = session.acceptsTaskInput(command)
	case "complete":
		// A lost completion can be read again with the pre-insertion buffer.
		record := session.actions[command.RequestID]
		acceptInput = record != nil && !(record.settled && record.draftAppend != nil && command.Revision == session.revision)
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
	if acceptInput {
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
		if !ok || contract.Capabilities[CapabilityNumberField] != SupportAvailable {
			reply.Error = commandFailure("invalid_request", "Invalid numeric draft fields.")
			return reply
		}
		if _, _, err := runtime.app.resolve(session.screen.Route, draftValues); err != nil {
			reply.Error = commandFailure("invalid_request", "Invalid field values.")
			return reply
		}
	}
	if command.Kind == "action" {
		return runtime.action(context.WithValue(ctx, actionRequestKey{}, command.RequestID), session, command, reply)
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
	if acceptInput && session.editor != nil {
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
	if acceptInput {
		if unapplied == nil || reconcileAppend {
			session.appendRequest = ""
		}
		session.revision = command.Revision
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
	case "respond":
		return runtime.respond(ctx, session, command, reply)
	case "file-result":
		return runtime.fileResult(ctx, session, command, reply)
	case "service-result":
		return runtime.serviceResult(ctx, session, command, reply)
	case "complete":
		return runtime.complete(ctx, session, command, reply, reconcileAppend)
	}
	return reply
}

func (runtime *Runtime) renderOpen(ctx context.Context, command Command) (Screen, uint64, *ActionError) {
	if command.Retaining != "" && (command.Instance != "" || command.Kind != "open") {
		return Screen{}, 0, commandFailure("invalid_request", "An open cannot keep and replace the same screen.")
	}
	runtime.mu.Lock()
	privacyGeneration := runtime.privacyGeneration
	runtime.mu.Unlock()
	screen, err := runtime.app.Render(ctx, command.Route, command.Values)
	if err != nil {
		return Screen{}, 0, runtime.fail(ctx, err)
	}
	return screen, privacyGeneration, nil
}

// Check under runtime.mu after rendering, since the source may have closed.
func (runtime *Runtime) checkOpenSource(command Command) *ActionError {
	if _, exists := runtime.connections[command.Connection]; !exists {
		return commandFailure("expired", "This renderer connection is no longer active.")
	}
	if command.Retaining != "" {
		source := runtime.sessions[command.Retaining]
		if source == nil || source.connection != command.Connection {
			return commandFailure("expired", "The previous screen is no longer open.")
		}
	}
	return nil
}

func (runtime *Runtime) open(ctx context.Context, command Command, contract Contract, reply Reply) Reply {
	reply.Instance = ""
	collectionOnly := command.Kind == "open-collection"
	instance := runtimeID()
	screen, privacyGeneration, failure := runtime.renderOpen(withInstance(ctx, instance), command)
	if failure != nil {
		reply.Error = failure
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
	reply.Instance = instance
	session := &runtimeSession{instance: reply.Instance, connection: command.Connection, contract: contract, screen: screen, used: runtime.options.Now(), actions: make(map[string]*runtimeAction), effects: make(map[string]EffectReceipt)}
	if screen.Form != nil {
		baseline := editorValues(screen, nil)
		var err error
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
	if failure := runtime.checkOpenSource(command); failure != nil {
		reply.Instance, reply.Error = "", failure
		return reply
	}
	if len(runtime.sessions) >= runtime.options.MaxSessions {
		reply.Instance = ""
		reply.Error = commandFailure("busy", "Too many active screens. Close an unused screen before continuing.")
		return reply
	}
	previousOwner, failure := runtime.restoreInputs(ctx, session, command)
	if failure != nil {
		reply.Instance, reply.Error = "", failure
		return reply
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
