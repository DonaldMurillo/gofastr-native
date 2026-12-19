// Package rtcbind is bound by gomobile beside the app package so the
// compiled rtc adapters can use Go-owned WebSocket signaling. Apps never
// import it directly.
package rtcbind

import "github.com/DonaldMurillo/gofastr-native/extension/rtc"

// Connect opens (or reconnects) the Go-owned signaling socket for session.
func Connect(session string) string {
	return rtc.Connect(session)
}

// Send queues one signaling text frame for delivery on session.
func Send(session, msg string) string {
	return rtc.Send(session, msg)
}

// Poll drains queued inbound signaling frames and returns current session state.
func Poll(session string) string {
	return rtc.Poll(session)
}

// Close closes the active signaling socket and stops reconnects for session.
func Close(session string) {
	rtc.Close(session)
}
