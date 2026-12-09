// Package capturebind is bound by gomobile beside the app package so the
// compiled capture adapters can call their Go side. Apps never import it.
package capturebind

import "github.com/DonaldMurillo/gofastr-native/extension/capture"

// Attach sets the private directory recordings are written under.
func Attach(root string) error { return capture.Attach(root) }

// IOSPending checks that authorization still belongs to a pending session.
func IOSPending(session string) bool { return capture.IOSPending(session) }

// IOSEvent delivers UIKit reports and returns the session's directives.
func IOSEvent(session, kind, payload string) string { return capture.IOSEvent(session, kind, payload) }

// IOSRecordingPath returns the active UIKit writer's private output path.
func IOSRecordingPath(session string) string { return capture.IOSRecordingPath(session) }

// Event delivers a lifecycle event or telemetry sample and returns directives.
func Event(session, kind, payload string) string { return capture.Event(session, kind, payload) }

// Sample delivers one encoded access unit and returns directives.
func Sample(session string, track, flags int, clock int64, data []byte) string {
	return capture.Sample(session, track, flags, clock, data)
}
