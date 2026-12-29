package nativeui

import "time"

// Retired exports have a separate bound from live screens and connections.
const maxRevokedExports = 128

// revokedExport retains only the IDs and status required for a terminal
// UIKit export result after the screen and its transfer are revoked.
type revokedExport struct {
	connection string
	fileID     string
	result     exportResult
	created    time.Time
	settled    bool
}

type exportResult struct {
	requestID string
	status    EffectStatus
}

func (runtime *Runtime) retainRevokedExport(session *runtimeSession, pending *runtimeFiles) {
	runtime.revokedExportsMu.Lock()
	defer runtime.revokedExportsMu.Unlock()
	if len(runtime.revokedExports) >= maxRevokedExports {
		var evictID string
		var oldestTime time.Time
		for id, export := range runtime.revokedExports {
			// A finished receipt can outlive its complete command until reaping.
			if export.settled {
				evictID = id
				break
			}
			if evictID == "" || export.created.Before(oldestTime) {
				evictID, oldestTime = id, export.created
			}
		}
		delete(runtime.revokedExports, evictID)
	}
	runtime.revokedExports[session.instance] = &revokedExport{
		connection: session.connection, fileID: pending.id, result: pending.exportResult, created: runtime.options.Now(),
	}
}

func (runtime *Runtime) settleRevokedExport(command Command, reply Reply, expiredMessage string) Reply {
	runtime.revokedExportsMu.Lock()
	defer runtime.revokedExportsMu.Unlock()
	if export := runtime.revokedExports[command.Instance]; export != nil && export.connection == command.Connection {
		return export.settle(command, reply)
	}
	reply.Error = commandFailure("expired", expiredMessage)
	return reply
}

// reapRevokedExports runs with the connection registry locked.
func (runtime *Runtime) reapRevokedExports() {
	runtime.revokedExportsMu.Lock()
	defer runtime.revokedExportsMu.Unlock()
	for id, export := range runtime.revokedExports {
		if _, connected := runtime.connections[export.connection]; export.settled || !connected {
			delete(runtime.revokedExports, id)
		}
	}
}

func (export *revokedExport) settle(command Command, reply Reply) Reply {
	switch command.Kind {
	case "file-result":
		outcome := command.FileResult
		if command.FileID != export.fileID || command.RequestID == "" || len(command.RequestID) > 128 ||
			len(command.Values) != 0 || len(command.DraftNumbers) != 0 ||
			outcome == nil || outcome.File != nil || outcome.Handle != nil || outcome.Handles != nil ||
			outcome.Bookmark != nil || outcome.Bookmarks != nil || outcome.GrantStatus != "" || outcome.Media != nil {
			reply.Error = commandFailure("invalid_request", "A status-only result for this export is required.")
			return reply
		}
		switch outcome.Status {
		case EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed:
		default:
			reply.Error = commandFailure("invalid_request", "Unknown file task outcome.")
			return reply
		}
		observed := exportResult{requestID: command.RequestID, status: outcome.Status}
		if export.result.requestID != "" && export.result != observed {
			reply.Error = commandFailure("conflict", "This export already has a terminal result.")
			return reply
		}
		export.result = observed
	case "complete":
		if export.result.requestID == "" || export.result.requestID != command.RequestID {
			reply.Error = commandFailure("expired", "This screen instance is no longer active.")
			return reply
		}
		export.settled = true
	default:
		reply.Error = commandFailure("expired", "This screen instance is no longer active.")
		return reply
	}
	reply.Response = &Response{Version: 1, Announcement: fileOutcomeAnnouncement(export.result.status, true)}
	return reply
}

// lockConnection retires protected instances without replaying pending writes.
// Application storage must retain a recoverable identity before starting OS work.
func (runtime *Runtime) lockConnection(connection string) {
	sessions := runtime.revokeGrants()
	for _, session := range sessions {
		session.mu.Lock()
		// OnLock revokes application-wide grants, so every protected session
		// using those grants must lose its cached replies too.
		if (session.connection == connection || runtime.options.OnLock != nil) && session.screen.Protection != nil {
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
	pending := session.files
	runtime.releaseFiles(session)
	// Revoke the bridge before checking EOF. A worker that passed its last
	// bridge check before revocation may already be publishing the file.
	if session.privacyRevoked && session.contract.Renderer == "uikit" && pending != nil &&
		pending.definition.StreamExport != nil && pending.transfer.ExportReady() {
		runtime.retainRevokedExport(session, pending)
	}
	runtime.releaseService(session)
	session.handles = nil
	runtime.releaseDraft(session)
	route := session.screen.Route
	if session.screen.Protection != nil {
		route = session.screen.Protection.LockRoute
	}
	session.screen = Screen{Route: route, Title: "Locked"}
	session.editor = nil
	session.restoreBaseline = nil
	session.actions = make(map[string]*runtimeAction)
	session.actionOrder = nil
	session.retiredActionIDs = nil
	session.retiredActionOrder = nil
	session.nextRetiredAction = 0
	session.effects = make(map[string]EffectReceipt)
}

func (runtime *Runtime) finishRevoked(session *runtimeSession, reply *Reply) bool {
	if !session.privacyRevoked {
		return false
	}
	runtime.scrubProtected(session)
	reply.Response, reply.Editor, reply.EffectIDs = nil, nil, nil
	reply.Error = commandFailure("expired", "This protected screen was locked. Open it again to authenticate.")
	return true
}

// Revoke before publishing the new generation to openers. OnLock cannot
// reenter the runtime. Keep the revocation and snapshot atomic.
func (runtime *Runtime) revokeGrants() []*runtimeSession {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	runtime.privacyGeneration++
	if runtime.options.OnLock != nil {
		runtime.options.OnLock()
	}
	sessions := make([]*runtimeSession, 0, len(runtime.sessions))
	for _, session := range runtime.sessions {
		sessions = append(sessions, session)
	}
	return sessions
}
