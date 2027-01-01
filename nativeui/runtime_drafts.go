package nativeui

import (
	"context"
	"maps"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

// Composer checkpoints have their own revision stream. They must not
// advance a form revision, cancel a live watch, or submit an action.
type composerDraft struct {
	key      string
	revision uint64
	stored   *behavior.DraftRevision
}

// A read-only refresh keeps the bar mounted. A checkpoint can arrive on
// the source after the replacement opens, so share the revision cursor
// (under draftWrites), never a copy. A fresh navigation has no source.
func (runtime *Runtime) retainedComposer(session *runtimeSession, cmd Command) *composerDraft {
	source := runtime.sessions[cmd.ComposerSource] // caller holds runtime.mu
	if source == nil || source.connection != session.connection || cmd.Kind != "open" {
		return nil
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	if source.closed || source.screen.Route != session.screen.Route ||
		source.screen.composerDraftKey() != session.screen.composerDraftKey() {
		return nil
	}
	return source.composerDraft
}

func (runtime *Runtime) restoreInputs(ctx context.Context, session *runtimeSession, command Command) (string, *ActionError) {
	if c := session.screen.Composer; c != nil && c.PersistDraft {
		d := runtime.retainedComposer(session, command)
		if d == nil {
			d = &composerDraft{key: "composer/v1/" + c.DraftKey}
			if failure := d.restore(ctx, runtime.options.Drafts, c); failure != nil {
				return "", failure
			}
		}
		session.composerDraft = d
	}
	if runtime.options.Drafts != nil && session.draftKey != "" {
		return runtime.restoreDraft(ctx, session, session.instance, command)
	}
	return "", nil
}

func (d *composerDraft) restore(ctx context.Context, store behavior.DraftStore, c *Composer) *ActionError {
	snapshot, found, err := store.Load(ctx, d.key)
	if err != nil {
		return commandFailure("draft", "Local composer draft recovery is unavailable.")
	}
	if !found {
		return nil
	}
	text, ok := snapshot.Current["text"]
	if !ok || !c.validDraftText(text) {
		return commandFailure("draft", "The saved composer draft cannot be restored safely.")
	}
	rev := snapshot.DraftRevision()
	d.stored = &rev
	c.InitialText = text
	return nil
}

func (runtime *Runtime) checkpointComposer(ctx context.Context, session *runtimeSession, cmd Command) *ActionError {
	d, c := session.composerDraft, session.screen.Composer
	if d == nil || c == nil || !c.PersistDraft || c.Disabled || session.privacyRevoked {
		return commandFailure("forbidden", "Composer drafts are unavailable on this screen.")
	}
	text, ok := cmd.Values["text"]
	if !ok || len(cmd.Values) != 1 || !c.validDraftText(text) {
		return commandFailure("invalid_request", "Invalid composer draft.")
	}
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	if cmd.Revision <= d.revision {
		return commandFailure("stale", "A newer composer draft is already present.")
	}
	d.revision = cmd.Revision
	store := runtime.options.Drafts
	if text == "" {
		if d.stored == nil {
			return nil
		}
		if cleared, err := store.ClearIfRevision(ctx, d.key, *d.stored); err != nil || !cleared {
			return draftFailure()
		}
		d.stored = nil
		return nil
	}
	next := behavior.Snapshot{InstanceID: session.instance, Route: session.screen.Route, Revision: cmd.Revision,
		DraftToken: runtimeID(), Current: behavior.Values{"text": text}, Dirty: true}
	if err := d.put(ctx, store, next); err != nil {
		return draftFailure()
	}
	rev := next.DraftRevision()
	d.stored = &rev
	return nil
}

// Prefer atomic comparison when available. For other stores draftWrites
// serializes the check and write across all sessions of this runtime.
func (d *composerDraft) put(ctx context.Context, store behavior.DraftStore, next behavior.Snapshot) error {
	if conditional, ok := store.(interface {
		PutIfRevision(context.Context, string, behavior.Snapshot, *behavior.DraftRevision) error
	}); ok {
		return conditional.PutIfRevision(ctx, d.key, next, d.stored)
	}
	current, found, err := store.Load(ctx, d.key)
	if err != nil {
		return err
	}
	if found != (d.stored != nil) || found && !d.stored.Matches(current) {
		return behavior.ErrDraftConflict
	}
	return store.Put(ctx, d.key, next)
}

type draftOwner struct {
	instance, connection string
	win32                bool
	replacement          string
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
	owner := runtime.draftOwners[session.draftKey]
	// Mount and close commands can arrive in either order. A cancelled open
	// sends only close, leaving the original editor free to checkpoint.
	if owner.replacement == instance {
		owner.instance, owner.replacement = instance, ""
		runtime.draftOwners[session.draftKey] = owner
	}
	return owner.instance == instance
}

func (runtime *Runtime) releaseDraft(session *runtimeSession) {
	if session.editor == nil {
		return
	}
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	instance := session.editor.Snapshot().InstanceID
	for _, key := range []string{session.draftKey, session.nextDraftKey} {
		owner := runtime.draftOwners[key]
		switch instance {
		case owner.replacement:
			owner.replacement = ""
			runtime.draftOwners[key] = owner
		case owner.instance:
			if owner.replacement != "" {
				owner.instance, owner.replacement = owner.replacement, ""
				runtime.draftOwners[key] = owner
				continue
			}
			delete(runtime.draftOwners, key)
		}
	}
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
