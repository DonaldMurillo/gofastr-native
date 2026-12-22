// Package blockeditorbind is bound by gomobile beside the app package so the
// compiled blockeditor adapters can call their Go side. Apps never import it.
package blockeditorbind

import "github.com/DonaldMurillo/gofastr-native/extension/blockeditor"

// Save delivers a document save request to the registered Go handler and
// returns compact JSON: {"ok":true}, {"ok":true,"revision":"..."} or
// {"ok":false,"error":"..."}, with "unhandled":true when no handler got the text.
func Save(session, revision, title, markdown string) string {
	return blockeditor.SaveRevision(session, revision, title, markdown)
}

// Leave is Save for the unsaved text of an editor that has closed.
func Leave(session, revision, title, markdown string) string {
	return blockeditor.LeaveRevision(session, revision, title, markdown)
}

// Cancel cancels any in-flight save for session and records cancellation in Go.
func Cancel(session string) {
	blockeditor.Cancel(session)
}
