package capture

import "path/filepath"

// IOSEvent delivers the UIKit adapter's lifecycle and telemetry reports.
// It uses the same session events as Event and supports a final segment.
func IOSEvent(id, kind, payload string) string {
	return handleEvent(id, kind, payload, true)
}

// IOSPending reports whether a compiled UIKit adapter can start authorization
// for this session. Check it again when a system permission callback returns.
func IOSPending(id string) bool {
	session := lookup(id)
	return session != nil && session.State() == Pending
}

// IOSRecordingPath gives the UIKit writer its single private MP4 path, after
// an accepted start report. Apps read finished files through Recordings.
func IOSRecordingPath(id string) string {
	session := lookup(id)
	if session == nil {
		return ""
	}
	session.mu.Lock()
	allowed := session.state == Running && session.iosRecording && session.segment == 1 &&
		session.config.Record && !session.config.Stream && session.config.Segment == 0 && session.config.Impact == 0
	session.mu.Unlock()
	if directory := session.directory(); allowed && directory != "" {
		return filepath.Join(directory, segmentFile(1, ".mp4"))
	}
	return ""
}
