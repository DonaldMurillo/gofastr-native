// Package blockeditorbind is bound by gomobile beside the app package so the
// compiled blockeditor adapters can call their Go side. Apps never import it.
package blockeditorbind

import "github.com/DonaldMurillo/gofastr-native/extension/blockeditor"

// Save delivers a document save request to the registered Go handler and
// returns compact JSON {"ok":true} or {"ok":false,"error":"..."}.
func Save(session, title, markdown string) string {
	return blockeditor.Save(session, title, markdown)
}

// Cancel cancels any in-flight save for session and records cancellation in Go.
func Cancel(session string) {
	blockeditor.Cancel(session)
}
