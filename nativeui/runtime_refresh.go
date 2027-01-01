package nativeui

import (
	"context"
	"maps"
	"reflect"
)

func checkRefreshRequirements(contract Contract, screen Screen) error {
	if err := contract.Check(screen.Requires); err != nil {
		return err
	}
	return checkScreenOperations(contract, screen)
}

// refreshScreen enters and returns with session.mu held. Render outside
// the lock, then recheck ownership before accepting the result.
func (runtime *Runtime) refreshScreen(ctx context.Context, session *runtimeSession, contract Contract, command Command, reply Reply) Reply {
	// Read presentation data without replacing the editor instance,
	// checkpointing its inputs, or taking ownership of its draft.
	route, query := session.screen.Route, authorizedQuery(session.screen)
	// A full render supersedes both earlier full and media reads. A
	// media-only request cannot replace the pending view baseline.
	session.mediaGeneration++
	generation := &session.mediaGeneration
	if command.Kind != "render-media" {
		session.refreshGeneration++
		generation = &session.refreshGeneration
	}
	started := *generation
	var screen Screen
	var err error
	session.withoutLock(func() {
		screen, err = runtime.app.Render(withRefreshRender(ctx), route, query)
	})
	if *generation != started || session.closed || session.screen.Route != route || !runtime.ownsDraft(session) {
		reply.Error = commandFailure("stale", "This screen changed while it was refreshed.")
	} else if err != nil {
		reply.Error = runtime.fail(ctx, err)
	} else if session.screen.composerDraftKey() != screen.composerDraftKey() {
		reply.Error = changedComposer()
	} else if err := checkRefreshRequirements(contract, screen); err != nil {
		reply.Error = commandFailure("unsupported", err.Error())
	} else if command.Kind == "refresh-view" || command.Kind == "viewport" {
		// A viewport change renders the screen again for the new
		// window size and answers like refresh-view: a view patch
		// when the renderer can apply one, otherwise the screen.
		adaptScreenForContract(contract, &screen)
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
			session.buildViewUpdate(contract, command, screen, &reply)
			runtime.installRefresh(session, screen)
			if reply.Changed {
				session.viewRevision++
				reply.ViewRevision = session.viewRevision
			}
			session.reclaimSettledActions(maxActionReceipts/2, "")
		}
	} else if command.Kind == "render-screen" {
		adaptScreenForContract(contract, &screen)
		// A refresh can discover a new editor without opening it or
		// exposing its fields before the renderer navigates.
		if screen.Form != nil {
			reply.Screen = &Screen{Route: screen.Route, Form: &Form{}}
		} else {
			if session.screen.Form == nil && (session.screen.Protection == nil) == (screen.Protection == nil) &&
				!session.privacyRevoked && !session.active && !session.presented() {
				runtime.installRefresh(session, screen)
				session.viewRevision++
				if screen.View != nil && contract.Capabilities[CapabilityViewPatch] == SupportAvailable {
					reply.ViewRevision = session.viewRevision
				}
			}
			reply.Screen = &screen
			if screen.Live != nil {
				reply.DataVersion = screen.Live.Version
			}
		}
	} else {
		adaptScreenForContract(contract, &screen)
		reply.Screen = &Screen{Route: screen.Route, Progress: screen.Progress, Video: screen.Video, Images: screen.Images, Attachments: screen.Attachments,
			FilePreview: screen.FilePreview, Components: screen.Components, Tabs: screen.Tabs}
	}
	return reply
}

func (runtime *Runtime) installRefresh(session *runtimeSession, screen Screen) {
	if session.watchCancel != nil && (screen.Live == nil || !maps.Equal(authorizedQuery(session.screen), authorizedQuery(screen))) {
		runtime.cancelWatch(session)
	}
	session.screen = screen
}

func (session *runtimeSession) buildViewUpdate(contract Contract, command Command, screen Screen, reply *Reply) {
	reply.Changed = true
	if contract.Capabilities[CapabilityViewPatch] != SupportAvailable ||
		command.ViewRevision == 0 || command.ViewRevision != session.viewRevision ||
		session.screen.View == nil || screen.View == nil ||
		!screenMetadataEqualForViewPatch(session.screen, screen) {
		reply.Screen = &screen
		return
	}
	patch, viewChanged := DiffView(session.screen.View, screen.View)
	if viewChanged && patch == nil {
		reply.Screen = &screen
		return
	}
	compsChanged := !reflect.DeepEqual(session.screen.Components, screen.Components)
	if !viewChanged && !compsChanged {
		reply.Changed = false
		reply.ViewRevision = session.viewRevision
		return
	}
	if patch == nil {
		patch = &ViewPatch{Ops: []ViewPatchOp{}}
	}
	patch.BaseRevision = session.viewRevision
	reply.ViewPatch = patch
	if compsChanged {
		reply.Components = screen.Components
		reply.ComponentsUpdated = true
	}
}
