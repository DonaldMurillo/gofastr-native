package nativeui

// lockConnection retires protected instances without replaying pending writes.
// Application storage must retain a recoverable identity before starting OS work.
func (runtime *Runtime) lockConnection(connection string) {
	runtime.mu.Lock()
	runtime.privacyGeneration++
	if runtime.options.OnLock != nil {
		runtime.options.OnLock()
	}
	sessions := make([]*runtimeSession, 0, len(runtime.sessions))
	for _, session := range runtime.sessions {
		sessions = append(sessions, session)
	}
	runtime.mu.Unlock()
	for _, session := range sessions {
		session.mu.Lock()
		// OnLock revokes application-wide grants, so every protected session
		// using those grants must lose its cached replies too.
		if (session.connection == connection || runtime.options.OnLock != nil) && session.screen.Protection != nil {
			// A UIKit export may already be publishing its staged file. Retain
			// only its identity for a status-only reply after revoking access.
			if pending := session.files; session.contract.Renderer == "uikit" && pending != nil &&
				!pending.resolved && pending.definition.StreamExport != nil && pending.transfer != nil &&
				pending.transfer.ExportReady() {
				session.lockedExportID = pending.id
				session.used = runtime.options.Now()
			}
			session.privacyRevoked, session.closed = true, true
			if !session.active {
				runtime.scrubProtected(session)
			}
		}
		session.mu.Unlock()
	}
}

func (runtime *Runtime) scrubProtected(session *runtimeSession) {
	runtime.cancelWatch(session)
	runtime.releasePresentation(session)
	runtime.releaseFiles(session)
	runtime.releaseService(session)
	runtime.releaseDraft(session)
	route := session.screen.Route
	if session.screen.Protection != nil {
		route = session.screen.Protection.LockRoute
	}
	session.screen = Screen{Route: route, Title: "Locked"}
	session.editor = nil
	session.restoreBaseline = nil
	session.actions = make(map[string]*runtimeAction)
	session.effects = make(map[string]EffectReceipt)
}

func (runtime *Runtime) finishRevoked(session *runtimeSession, reply *Reply) bool {
	if !session.privacyRevoked {
		return false
	}
	runtime.scrubProtected(session)
	reply.Response, reply.Editor = nil, nil
	reply.Error = commandFailure("expired", "This protected screen was locked. Open it again to authenticate.")
	return true
}

func (runtime *Runtime) finishLockedExport(session *runtimeSession, command Command, reply Reply) Reply {
	if command.RequestID == "" || len(command.RequestID) > 128 || len(command.Values) != 0 || command.FileResult == nil ||
		command.FileResult.File != nil || command.FileResult.Handle != nil || len(command.FileResult.Handles) != 0 {
		reply.Error = commandFailure("invalid_request", "Only the status of the locked export can be reported.")
		return reply
	}
	status := command.FileResult.Status
	switch status {
	case EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed:
		session.lockedExportID = ""
		reply.Response = &Response{Version: 1, Announcement: fileOutcomeAnnouncement(status, true)}
	default:
		reply.Error = commandFailure("invalid_request", "Unknown file task outcome.")
	}
	return reply
}
