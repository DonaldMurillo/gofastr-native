package nativeui

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
)

const (
	maxActionReceipts     = 64
	maxForegroundReceipts = maxActionReceipts + 1
	maxRetiredActionIDs   = 1024
)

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
	commit                     bool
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

func (record *runtimeAction) recordCommit(commit bool, status EffectStatus) {
	record.commit = commit && status == EffectCompleted
}

func (record *runtimeAction) matchesContinuation(command Command, fingerprint string) bool {
	return record.action == fingerprint && maps.Equal(record.values, command.Values) &&
		maps.Equal(record.draftNumbers, command.DraftNumbers)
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

// retryHash is the keyed hash of an action submission that carried secure
// input. The receipt keeps it instead of the input, to match a retry.
func (runtime *Runtime) retryHash(encoded []byte) (sum [sha256.Size]byte) {
	mac := hmac.New(sha256.New, runtime.retryKey[:])
	mac.Write(encoded)
	copy(sum[:], mac.Sum(nil))
	return sum
}

// Advance the revision only when the action actually accepts the input.
func (session *runtimeSession) acceptActionInput(revision uint64) {
	session.appendRequest = ""
	session.revision = revision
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
				session.acceptActionInput(command.Revision)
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
	session.acceptActionInput(command.Revision)
	record := &runtimeAction{action: command.Action, actionValues: inputHash, values: actionValues, sourceAction: command.Action, inputValues: maps.Clone(values), effectIDs: make(map[string]string)}
	record.commit = definition.Commit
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
	var response Response
	runtime.runMutation(session, definition.Commit, func() {
		response, err = runtime.app.dispatch(ctx, screen.Route, command.Action, values, &screen, !command.FileDrop)
	})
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

func (record *runtimeAction) confirmedWrite() bool {
	return record.commit && record.failure == nil && !record.unknown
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
	reply.Committed = record.confirmedWrite()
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
	if nav := record.response.Navigation; nav != nil && (nav.Kind == "push" || nav.Kind == "sheet" || nav.Kind == "replace") {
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

// runMutation lets checkpoints proceed while user code runs. Committing
// handlers serialize across sessions. Release that lock before reacquiring the
// session, including during panic unwinding through handleSession.
func (runtime *Runtime) runMutation(session *runtimeSession, commit bool, run func()) {
	session.withoutLock(func() {
		if commit {
			runtime.mutations.Lock()
			defer runtime.mutations.Unlock()
		}
		run()
	})
	// A snapshot read before the action finished may now be obsolete.
	session.refreshGeneration++
	session.mediaGeneration++
}
