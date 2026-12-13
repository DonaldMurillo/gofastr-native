package nativeui

import (
	"context"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

// hideWindowActions leaves menus and toolbars usable in single-window renderers.
func hideWindowActions(screen *Screen) {
	hidden := make(map[string]bool)
	for _, action := range screen.Actions {
		if action.WindowRoute != "" {
			hidden[action.ID] = true
		}
	}
	if len(hidden) == 0 {
		return
	}
	screen.Actions = slices.DeleteFunc(slices.Clone(screen.Actions), func(a Action) bool { return hidden[a.ID] })
	groups := make([]MenuGroup, 0, len(screen.AppMenu))
	for _, group := range screen.AppMenu {
		group.Entries = slices.DeleteFunc(slices.Clone(group.Entries), func(e MenuEntry) bool { return hidden[e.ActionID] })
		if len(group.Entries) != 0 {
			groups = append(groups, group)
		}
	}
	screen.AppMenu = groups
}

func (session *runtimeSession) draftOwner(instance string) draftOwner {
	return draftOwner{instance: instance, connection: session.connection, win32: session.contract.Capabilities[CapabilitySecondaryWindows] == SupportAvailable}
}

// restoreDraft makes the session the draft's owner and returns the instance
// that owned it before.
func (runtime *Runtime) restoreDraft(ctx context.Context, session *runtimeSession, instance string) (string, *ActionError) {
	runtime.draftWrites.Lock()
	defer runtime.draftWrites.Unlock()
	owner, next := runtime.draftOwners[session.draftKey], session.draftOwner(instance)
	if owner.instance != "" && owner.connection != next.connection && (owner.win32 || next.win32) {
		return "", commandFailure("conflict", "This draft is open in another window. Close that editor before opening it here.")
	}
	draft, found, err := runtime.options.Drafts.Load(ctx, session.draftKey)
	if err != nil {
		return "", commandFailure("draft", "Local draft recovery is unavailable. Your saved note has not changed.")
	}
	if found {
		revision := draft.DraftRevision()
		session.draft, session.draftStored = &revision, true
	}
	if found && (draft.Pending || draft.Outcome == behavior.SaveUnknown || !maps.Equal(draft.Current, draft.Baseline)) {
		screen := session.screen
		current := editorValues(screen, draft.Current)
		baseline := editorValues(screen, draft.Baseline)
		for _, field := range screen.Form.Fields {
			if field.Disabled && field.Kind != FieldSecureText || field.Kind == "slider" && fieldValueError(field, current[field.Key], false) != "" {
				current[field.Key] = field.Value
			}
			if field.Kind == "slider" && (field.Disabled || fieldValueError(field, baseline[field.Key], false) != "") {
				baseline[field.Key] = field.Value
			}
		}
		draft.Current = current
		session.restoreBaseline = baseline
		if err := session.editor.Restore(draft); err != nil {
			return "", commandFailure("draft", "The local draft could not be restored safely.")
		}
		session.restored = true
	}
	runtime.draftOwners[session.draftKey] = next
	return owner.instance, nil
}

// disconnect retires only sessions owned by the closing renderer connection.
// The host drains its commands before disconnecting.
func (runtime *Runtime) disconnect(connection string) *ActionError {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	owned := make(map[string]*runtimeSession)
	for id, session := range runtime.sessions {
		if session.connection == connection {
			session.mu.Lock()
			defer session.mu.Unlock()
			if session.active {
				return commandFailure("pending", "Wait for the pending action before closing this window.")
			}
			owned[id] = session
		}
	}
	for id, session := range owned {
		runtime.retireSession(session)
		delete(runtime.sessions, id)
	}
	delete(runtime.connections, connection)
	runtime.reapRevokedExports()
	runtime.options.Events.detach(connection)
	return nil
}

func (runtime *Runtime) retireSession(session *runtimeSession) {
	if session.closed {
		return
	}
	if runtime.options.OnClose != nil {
		runtime.options.OnClose(session.screen.Route)
	}
	session.closed = true
	if session.screen.Protection != nil {
		runtime.scrubProtected(session)
		return
	}
	runtime.cancelWatch(session)
	runtime.releasePresentation(session)
	runtime.releaseFiles(session)
	runtime.releaseService(session)
	session.handles = nil
	runtime.releaseDraft(session)
}
