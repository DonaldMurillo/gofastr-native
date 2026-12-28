// Package blockeditorbind is bound by gomobile beside the app package so the
// compiled blockeditor adapters can call their Go side. Apps never import it.
package blockeditorbind

import (
	"errors"

	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
)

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

// LoadPicture returns the bytes of the picture at address: a PNG, JPEG, GIF or
// WebP file within the limits of the blockeditor package. request names the
// load for CancelPicture. The error text is "none" when the app serves no
// picture for the address, so the adapter shows the alt text and no retry.
func LoadPicture(session, request, address string) ([]byte, error) {
	picture, err := blockeditor.LoadPicture(session, request, address)
	if errors.Is(err, blockeditor.ErrNoPicture) {
		return nil, errors.New("none")
	}
	if err != nil {
		return nil, err
	}
	return picture.Data, nil
}

// UploadPicture hands an added picture, a JPEG, to the app and returns compact
// JSON: {"ok":true,"address":"...","alt":"..."} or {"ok":false,"error":"..."}.
func UploadPicture(session, request, name string, data []byte) string {
	return blockeditor.UploadPicture(session, request, name, data)
}

// CancelPicture cancels the load or upload that request names.
func CancelPicture(session, request string) {
	blockeditor.CancelPicture(session, request)
}
