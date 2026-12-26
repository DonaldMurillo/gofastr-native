package nativeui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

type runtimeFiles struct {
	id           string
	definition   FileRequest
	resolved     bool
	action       string
	values       map[string]string
	transfer     *filebridge.Transfer
	exportResult exportResult
	// A drop imports only against the revision that admitted its action.
	dropRevision *uint64
}

func fileImportFailure(request *FileRequest, editor *EditorState) *ActionError {
	if !request.Commit || !request.acquires() || editor == nil {
		return nil
	}
	if editor.Pending {
		return commandFailure(string(behavior.ReasonPending), "Wait for the save to finish before importing a file.")
	}
	if editor.Unknown {
		return commandFailure(string(behavior.ReasonUnknown), "Check whether the save succeeded before importing a file.")
	}
	return nil
}

func (runtime *Runtime) presentFiles(session *runtimeSession, record *runtimeAction, reply *Reply) {
	definition := reply.Response.Files
	if definition == nil || reply.Error != nil {
		return
	}
	fail := func(code, msg string) { reply.Response.Files, reply.Error = nil, commandFailure(code, msg) }
	if failure := fileImportFailure(definition, reply.Editor); failure != nil {
		if pending := session.files; pending != nil && pending.id == record.fileID && !pending.resolved {
			runtime.releaseFiles(session)
		}
		reply.Response.Files, reply.Error = nil, failure
		return
	}
	if record.fileID != "" {
		if session.files != nil && session.files.id == record.fileID && !session.files.resolved {
			reply.FileID = record.fileID
		} else {
			reply.Response.Files = nil
		}
		return
	}
	if len(session.actions) >= maxForegroundReceipts {
		session.reclaimSettledActions(maxActionReceipts/2, "")
	}
	if len(session.actions) >= maxForegroundReceipts {
		fail("pending", "Reopen this screen before starting another file task.")
		return
	}
	capability := definition.capability()
	if definition.Extension != nil {
		declared, err := runtime.app.extensions.Validate(*definition.Extension)
		if err != nil {
			fail("validation", err.Error())
			return
		}
		capability = Capability(declared)
	}
	c := session.contract
	unavail := func(cap Capability, op string) bool { return c.OperationSupport(cap, op) != SupportAvailable }
	implicit := record.resolves != "" || record.dropRevision != nil
	switch {
	case (definition.StreamPick != nil || definition.StreamExport != nil) && unavail(CapabilityFiles, FileStreamOperation):
		fail("unsupported", "Streamed files are unavailable in this renderer.")
		return
	case definition.MultiPick != nil && unavail(CapabilityFiles, FileMultiImportOperation):
		fail("unsupported", "This renderer can’t import multiple files at once.")
		return
	case definition.isBookmark() && (!rendererIn(c.Renderer, "android", "win32", "gpu", "appkit", "uikit") || unavail(CapabilityFiles, FileBookmarkOperation)):
		fail("unsupported", "Persistent document bookmarks are unavailable in this renderer.")
		return
	case definition.isBookmark() && implicit:
		fail("invalid_request", "Choose a screen action to manage document bookmarks.")
		return
	case definition.DocumentScan != nil && unavail(CapabilityFiles, FileDocumentScanOperation):
		fail("unsupported", "Document scanning is unavailable in this renderer or device.")
		return
	case definition.MediaPick != nil && (!rendererIn(c.Renderer, "android", "uikit") || unavail(CapabilityPhotos, photos.PickMedia) || unavail(CapabilityFiles, FileStreamOperation)):
		fail("unsupported", "Media selection is unavailable in this renderer.")
		return
	case definition.MediaPick != nil && implicit:
		fail("invalid_request", "Choose a screen action to pick media.")
		return
	case capability == CapabilityPhotos && definition.MediaPick == nil && len(c.Operations[CapabilityPhotos]) > 0 && c.OperationSupport(CapabilityPhotos, photos.PickLibrary) == SupportUnavailable:
		fail("unsupported", "Photo selection is unavailable in this renderer.")
		return
	case definition.FolderPick != nil && unavail(CapabilityFiles, FileFolderImportOperation):
		fail("unsupported", "Folder import is unavailable in this renderer.")
		return
	case definition.FolderPick != nil && implicit:
		fail("invalid_request", "Choose a screen action to import a folder.")
		return
	}
	if support := c.Capabilities[capability]; support != SupportAvailable && support != SupportFallback {
		message := "File access is unavailable in this renderer."
		if definition.Photo != nil {
			message = "Photo selection is unavailable in this renderer."
			if definition.capability() == CapabilityCamera {
				message = "Camera capture is unavailable in this renderer or device. Choose a photo instead."
			}
		}
		fail("unsupported", message)
		return
	}
	runtime.presentationMu.Lock()
	defer runtime.presentationMu.Unlock()
	if runtime.presentationOwners[session.connection] != "" {
		fail("pending", "Another task is already presented in this app window.")
		return
	}
	identifier := runtimeID()
	session.files = &runtimeFiles{id: identifier, definition: *definition, action: record.sourceAction, values: maps.Clone(record.inputValues), dropRevision: record.dropRevision}
	switch {
	case definition.StreamPick != nil:
		session.files.transfer = filebridge.ClaimImport(identifier, definition.StreamPick.MaxBytes, definition.StreamPick.Accept)
	case definition.DocumentScan != nil:
		session.files.transfer = filebridge.ClaimImport(identifier, definition.DocumentScan.MaxBytes, definition.DocumentScan.Accept)
	case definition.MultiPick != nil:
		p := definition.MultiPick
		session.files.transfer = filebridge.ClaimMultiImport(identifier, p.MaxFiles, p.MaxBytes, p.MaxTotalBytes, p.Accept)
	case definition.FolderPick != nil:
		p := definition.FolderPick
		session.files.transfer = filebridge.ClaimMultiImport(identifier, p.MaxFiles, p.MaxBytes, p.MaxTotalBytes, p.Accept)
	case definition.MediaPick != nil:
		p := definition.MediaPick
		session.files.transfer = filebridge.ClaimMultiImport(identifier, p.MaxItems, p.MaxItemBytes, p.MaxTotalBytes, p.AcceptFile)
	case definition.StreamExport != nil:
		session.files.transfer = filebridge.ClaimExport(identifier, definition.StreamExport.Open)
	case definition.ReopenBookmark != nil:
		session.files.transfer = filebridge.ClaimImport(identifier, definition.ReopenBookmark.MaxBytes, definition.ReopenBookmark.Accept)
	}
	runtime.presentationOwners[session.connection] = identifier
	record.fileID, reply.FileID = identifier, identifier
}

func (runtime *Runtime) releaseFiles(session *runtimeSession) {
	if session.files == nil {
		return
	}
	runtime.releaseOwned(session, session.files.id)
	if session.files.transfer != nil {
		filebridge.Release(session.files.id)
	}
	session.files = nil
}

func (runtime *Runtime) fileResult(ctx context.Context, session *runtimeSession, command Command, reply Reply) Reply {
	if command.RequestID == "" || len(command.RequestID) > 128 || command.FileResult == nil {
		reply.Error = commandFailure("invalid_request", "A file result identity is required.")
		return reply
	}
	outcome := *command.FileResult
	if outcome.Handle != nil || outcome.Handles != nil {
		reply.Error = commandFailure("invalid_request", "A renderer cannot supply a file handle.")
		return reply
	}
	if outcome.Media != nil {
		for _, item := range outcome.Media.Items {
			if item.Handle != nil {
				reply.Error = commandFailure("invalid_request", "A renderer cannot supply a file handle.")
				return reply
			}
		}
	}
	if outcome.File != nil {
		if err := outcome.File.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if err := files.ValidateBookmarkStatus(outcome.GrantStatus); err != nil {
		reply.Error = commandFailure("validation", err.Error())
		return reply
	}
	if outcome.Bookmark != nil {
		if err := outcome.Bookmark.Validate(); err != nil {
			reply.Error = commandFailure("validation", err.Error())
			return reply
		}
	}
	if len(outcome.Bookmarks) > files.MaxBookmarks {
		reply.Error = commandFailure("validation", "files: too many document bookmarks")
		return reply
	}
	if len(outcome.Bookmarks) > 0 {
		seen := make(map[string]bool, len(outcome.Bookmarks))
		for _, bookmark := range outcome.Bookmarks {
			if err := bookmark.Validate(); err != nil {
				reply.Error = commandFailure("validation", err.Error())
				return reply
			}
			if seen[bookmark.ID] {
				reply.Error = commandFailure("validation", "files: duplicate bookmark identifier")
				return reply
			}
			seen[bookmark.ID] = true
		}
	}
	encoded, _ := json.Marshal(outcome)
	digest := sha256.Sum256(encoded)
	fingerprint := "file-result:" + command.FileID + ":" + hex.EncodeToString(digest[:])
	if previous := session.actions[command.RequestID]; previous != nil {
		if !previous.matchesContinuation(command, fingerprint) {
			reply.Error = commandFailure("conflict", "A file result identity cannot be reused for different input.")
		} else if !previous.finished {
			reply.Error = commandFailure("pending", "This file result is already running.")
		} else {
			response := previous.response
			response.Service = actionService(response.Service, session.contract.Renderer)
			adaptResponseForContract(session.contract, &response)
			reply.Response, reply.Error = &response, previous.failure
		}
		return reply
	}
	pending := session.files
	if pending == nil || pending.id != command.FileID || pending.resolved || session.active || session.uncertain {
		reply.Error = commandFailure("invalid_request", "This file task is no longer available.")
		return reply
	}
	if !pending.definition.isBookmark() && (outcome.Bookmark != nil || len(outcome.Bookmarks) != 0 || outcome.GrantStatus != "") {
		reply.Error = commandFailure("invalid_request", "Only bookmark file tasks can return bookmark metadata.")
		return reply
	}
	if pending.definition.isBookmark() && outcome.File != nil {
		reply.Error = commandFailure("invalid_request", "A bookmark task cannot return an inline document.")
		return reply
	}
	if pending.definition.MediaPick == nil && outcome.Media != nil {
		reply.Error = commandFailure("invalid_request", "Only media pick file tasks can return media metadata.")
		return reply
	}
	switch outcome.Status {
	case EffectCompleted:
		if pending.dropRevision != nil && *pending.dropRevision != session.revision {
			reply.Error = commandFailure("validation", "The screen changed before the file could be imported.")
			return reply
		}
		if pending.definition.isBookmark() {
			if err := validateCompletedBookmarkResult(pending.definition, outcome); err != nil {
				reply.Error = err
				return reply
			}
			break
		}
		if pending.transfer != nil {
			if outcome.File != nil {
				reply.Error = commandFailure("invalid_request", "A stream cannot return a document.")
				return reply
			}
			// A worker can revoke the ticket after queuing success but before
			// the runtime takes ownership. Settle it like any cancellation.
			if pending.definition.ReopenBookmark == nil && filebridge.Check(pending.id) != nil {
				outcome.Status = EffectCancelled
			} else if pending.definition.StreamExport != nil && !pending.transfer.ExportReady() {
				reply.Error = commandFailure("validation", "The export did not finish reading the file.")
				return reply
			} else if pending.definition.MediaPick != nil {
				if outcome.Media == nil {
					reply.Error = commandFailure("validation", "The media picker did not return media metadata.")
					return reply
				}
				if err := pending.definition.MediaPick.AcceptMetadata(*outcome.Media); err != nil {
					reply.Error = commandFailure("validation", err.Error())
					return reply
				}
			}
			break
		}
		if pending.definition.acquires() {
			if outcome.File == nil {
				reply.Error = commandFailure("validation", "The picker did not return a file.")
				return reply
			}
			var err error
			if pending.definition.Extension != nil {
				err = runtime.app.extensions.Accept(*pending.definition.Extension, *outcome.File)
			} else if pending.definition.Photo != nil {
				err = pending.definition.Photo.Accept(*outcome.File)
			} else {
				err = pending.definition.Pick.Accept(*outcome.File)
			}
			if err != nil {
				reply.Error = commandFailure("validation", err.Error())
				return reply
			}
		} else if outcome.File != nil {
			reply.Error = commandFailure("invalid_request", "An export cannot upload a file.")
			return reply
		}
	case EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed:
		if outcome.File != nil || outcome.Bookmark != nil || len(outcome.Bookmarks) != 0 || outcome.Media != nil {
			reply.Error = commandFailure("invalid_request", "An unsuccessful file task cannot return content.")
			return reply
		}
		if outcome.GrantStatus == files.BookmarkActive {
			reply.Error = commandFailure("invalid_request", "An unsuccessful bookmark task cannot report an active grant.")
			return reply
		}
		if (outcome.Status == EffectCancelled || outcome.Status == EffectUnsupported) && outcome.GrantStatus != "" {
			reply.Error = commandFailure("invalid_request", "A cancelled or unsupported file task cannot report a grant status.")
			return reply
		}
	default:
		reply.Error = commandFailure("invalid_request", "Unknown file task outcome.")
		return reply
	}
	reopenGrantEnded := pending.definition.ReopenBookmark != nil && (outcome.GrantStatus == files.BookmarkRevoked || outcome.GrantStatus == files.BookmarkExpired)
	invokeContinuation := (outcome.Status == EffectCompleted && pending.definition.acquires()) || reopenGrantEnded
	values := maps.Clone(pending.values)
	if invokeContinuation {
		// Recheck after the picker returns, before taking any staged handles.
		if pending.definition.Commit {
			editor := runtime.editorState(session)
			if failure := fileImportFailure(&pending.definition, editor); failure != nil {
				runtime.releaseFiles(session)
				reply.Editor, reply.Error = editor, failure
				return reply
			}
		}
		var validationErr error
		values, validationErr = continuationValues(session, pending.action, pending.values, command.Values)
		if validationErr != nil {
			reply.Error, reply.Editor = runtime.fail(ctx, validationErr), runtime.editorState(session)
			return reply
		}
		if outcome.Status == EffectCompleted && (pending.definition.singleStreamImport() || pending.definition.ReopenBookmark != nil) {
			outcome.Handle = pending.transfer.TakeImport()
			if outcome.Handle == nil {
				if pending.definition.ReopenBookmark != nil || filebridge.Check(pending.id) == nil {
					reply.Error = commandFailure("validation", "The import did not finish reading the file.")
					return reply
				}
				outcome.Status = EffectCancelled
			} else {
				if pending.definition.ReopenBookmark != nil && outcome.Bookmark != nil {
					info := outcome.Handle.Info()
					if outcome.Bookmark.Name != info.Name || (outcome.Bookmark.Size != 0 && outcome.Bookmark.Size != info.Size) {
						outcome.Handle.Close()
						reply.Error = commandFailure("validation", "The reopened bookmark metadata did not match the streamed file.")
						return reply
					}
				}
				if pending.definition.DocumentScan != nil && !validScannedPDF(outcome.Handle) {
					outcome.Handle.Close()
					reply.Error = commandFailure("validation", "The scanned document is not a valid PDF.")
					return reply
				}
			}
		}
		if outcome.Status == EffectCompleted && pending.definition.multiStreamImport() {
			outcome.Handles = pending.transfer.BorrowMultiImport()
			if len(outcome.Handles) == 0 {
				if filebridge.Check(pending.id) == nil {
					reply.Error = commandFailure("validation", "The import did not finish reading the selected files.")
					return reply
				}
				outcome.Status = EffectCancelled
			} else if pending.definition.MediaPick != nil {
				if outcome.Media == nil || len(outcome.Media.Items) != len(outcome.Handles) {
					filebridge.Release(pending.id)
					reply.Error = commandFailure("validation", "The selected media count did not match the streamed files.")
					return reply
				}
				items := slices.Clone(outcome.Media.Items)
				for i := range items {
					items[i].Handle = outcome.Handles[i]
				}
				attached := &photos.MediaPickResult{Items: items}
				if err := pending.definition.MediaPick.Accept(*attached); err != nil {
					filebridge.Release(pending.id)
					reply.Error = commandFailure("validation", err.Error())
					return reply
				}
				outcome.Media = attached
			}
		}
	}
	if pending.transfer != nil && outcome.Handles == nil {
		filebridge.Release(pending.id)
	}
	record := &runtimeAction{action: fingerprint, values: maps.Clone(command.Values), draftNumbers: maps.Clone(command.DraftNumbers),
		sourceAction: pending.action, inputValues: maps.Clone(values), effectIDs: make(map[string]string), resolves: pending.id}
	session.recordAction(command.RequestID, record)
	session.active, pending.resolved = true, true
	if pending.definition.StreamExport != nil {
		pending.exportResult = exportResult{requestID: command.RequestID, status: outcome.Status}
	}
	definition, routeName := pending.definition, session.screen.Route
	screen := runtime.actionScreen(session)
	session.mu.Unlock()
	result := Response{Version: 1}
	var err error
	ownerLost := false
	if outcome.Status == EffectCompleted && definition.acquires() || reopenGrantEnded {
		if definition.Commit {
			runtime.mutations.Lock()
		}
		var route Route
		var request Request
		ownerLost = outcome.Handles != nil && filebridge.Check(pending.id) != nil
		if !ownerLost {
			route, _, err = runtime.app.resolve(routeName, values)
		}
		if !ownerLost && err == nil {
			_, request, err = runtime.app.actionRequest(ctx, routeName, pending.action, values, &screen, false)
		}
		if !ownerLost && err == nil {
			continuation := route.Files[definition.ID]
			if continuation == nil {
				err = errors.New("nativeui: file continuation is no longer registered")
			} else {
				var effects Result
				response := outcome
				if definition.MediaPick != nil && outcome.Media != nil {
					response.Handles = nil
					response.Media = &photos.MediaPickResult{Items: slices.Clone(outcome.Media.Items)}
				} else {
					response.Handles = slices.Clone(outcome.Handles)
				}
				response.Bookmarks = slices.Clone(outcome.Bookmarks)
				if outcome.Bookmark != nil {
					bookmark := *outcome.Bookmark
					response.Bookmark = &bookmark
				}
				if outcome.Status == EffectCompleted && (definition.PickBookmark != nil || definition.ReopenBookmark != nil) && response.GrantStatus == "" {
					response.GrantStatus = files.BookmarkActive
				}
				effects, err = continuation(ctx, request, response)
				if err == nil && outcome.Status != EffectCompleted && (effects.Saved != nil || effects.ClearDraft) {
					err = errors.New("nativeui: an unsuccessful file task cannot commit editor state")
				}
				if err == nil {
					result, err = runtime.app.result(ctx, route, effects, screen.Form, false)
				}
			}
		}
		if definition.Commit {
			runtime.mutations.Unlock()
		}
		if err != nil {
			outcome.Handle.Close()
		}
	} else {
		result.Announcement = fileOutcomeAnnouncement(outcome.Status, definition.StreamExport != nil)
		if definition.DocumentScan != nil {
			result.Announcement = map[EffectStatus]string{
				EffectCancelled: "Scan cancelled", EffectDenied: "Camera access was denied", EffectUnsupported: "No camera app is available for scanning", EffectFailed: "Could not create the scanned PDF",
			}[outcome.Status]
		} else if definition.MediaPick != nil {
			result.Announcement = map[EffectStatus]string{
				EffectCancelled: "Media selection cancelled", EffectDenied: "Media access was denied", EffectUnsupported: "Media selection is unavailable", EffectFailed: "Could not import the selected media",
			}[outcome.Status]
		}
	}
	session.mu.Lock()
	if outcome.Handles != nil {
		if err != nil || session.privacyRevoked {
			filebridge.Release(pending.id)
		} else if !pending.transfer.SettleMultiImport(pending.id) {
			filebridge.Release(pending.id)
			ownerLost = true
		}
	}
	if ownerLost {
		result = Response{Version: 1}
		record.failure = commandFailure("expired", "The window closed before the file import finished.")
	}
	session.active, record.finished, record.response = false, true, result
	if runtime.finishRevoked(session, &reply) {
		outcome.Handle.Close()
		return reply
	}
	if err == nil && !ownerLost {
		if outcome.Handle != nil {
			session.recordHandles(outcome.Handle)
		}
		if len(outcome.Handles) != 0 {
			session.recordHandles(outcome.Handles...)
		}
	}
	if err != nil && !ownerLost {
		record.failure = runtime.fail(ctx, err)
		if definition.Commit && record.failure.Code == "internal" {
			session.uncertain, record.unknown = true, true
			record.failure = commandFailure("unknown", "The file operation outcome is unknown. Inspect the data before trying again; it was not retried.")
		}
	}
	observed := record.response
	observed.Service = actionService(observed.Service, session.contract.Renderer)
	adaptResponseForContract(session.contract, &observed)
	reply.Response, reply.Error, reply.Editor = &observed, record.failure, runtime.editorState(session)
	return reply
}

func fileOutcomeAnnouncement(status EffectStatus, streamedExport bool) string {
	switch status {
	case EffectCompleted:
		if streamedExport {
			return "File saved"
		}
	case EffectCancelled:
		return "File task cancelled"
	case EffectDenied:
		return "File access was denied"
	case EffectUnsupported:
		return "File access is unavailable"
	case EffectFailed:
		return "File access failed"
	}
	return ""
}

func validateCompletedBookmarkResult(definition FileRequest, outcome FileResult) *ActionError {
	switch {
	case definition.PickBookmark != nil:
		if len(outcome.Bookmarks) != 0 {
			return commandFailure("invalid_request", "A bookmark picker cannot return a bookmark list.")
		}
		if outcome.Bookmark == nil {
			return commandFailure("validation", "The picker did not return a bookmark.")
		}
		if outcome.GrantStatus != "" && outcome.GrantStatus != files.BookmarkActive {
			return commandFailure("validation", "A picked bookmark must report an active grant.")
		}
		if err := definition.PickBookmark.Accept(*outcome.Bookmark); err != nil {
			return commandFailure("validation", err.Error())
		}
	case definition.ReopenBookmark != nil:
		if len(outcome.Bookmarks) != 0 {
			return commandFailure("invalid_request", "Reopening a bookmark cannot return a bookmark list.")
		}
		if outcome.GrantStatus != "" && outcome.GrantStatus != files.BookmarkActive {
			return commandFailure("validation", "A completed bookmark reopen must report an active grant.")
		}
		if outcome.Bookmark != nil {
			if outcome.Bookmark.ID != definition.ReopenBookmark.BookmarkID {
				return commandFailure("validation", "The reopened bookmark identifier did not match the request.")
			}
			if outcome.Bookmark.Status != "" && outcome.Bookmark.Status != files.BookmarkActive {
				return commandFailure("validation", "A completed bookmark reopen must report an active grant.")
			}
			if outcome.Bookmark.Size > definition.ReopenBookmark.MaxBytes {
				return commandFailure("validation", "The reopened file exceeds the requested byte limit.")
			}
		}
	case definition.ListBookmarks != nil:
		if outcome.Bookmark != nil || outcome.GrantStatus != "" {
			return commandFailure("invalid_request", "Listing bookmarks returns only the bookmark list.")
		}
	case definition.ForgetBookmark != nil:
		if outcome.Bookmark != nil || len(outcome.Bookmarks) != 0 {
			return commandFailure("invalid_request", "Forgetting a bookmark cannot return bookmark content.")
		}
		if outcome.GrantStatus != "" && outcome.GrantStatus != files.BookmarkRevoked {
			return commandFailure("validation", "Forgetting a bookmark cannot report an active or expired grant.")
		}
	}
	return nil
}

func validScannedPDF(handle *filebridge.Handle) bool {
	if handle == nil || handle.Info().Size < 5 {
		return false
	}
	reader, err := handle.Open()
	if err != nil {
		return false
	}
	defer reader.Close()
	var header [5]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return false
	}
	return bytes.Equal(header[:], []byte("%PDF-"))
}
