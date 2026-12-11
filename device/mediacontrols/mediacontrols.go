// Package mediacontrols describes bounded Now Playing metadata, playback state,
// background audio lifecycle requests, and remote transport control events.
package mediacontrols

import (
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Operation identifies an explicit service operation under media-controls/v1.
type Operation string

const (
	// Publish publishes or updates active Now Playing metadata and playback state.
	Publish Operation = "publish"
	// Clear clears Now Playing metadata, deactivates the OS media session, and
	// stops any foreground media playback service.
	Clear Operation = "clear"
)

// ObserveControls identifies remote transport control subscription support in
// renderer contracts. Subscribe through nativeui.AppEvents.
const ObserveControls = "observe-controls"

// PlaybackState describes the active transport state published to the OS.
type PlaybackState string

const (
	StatePlaying   PlaybackState = "playing"
	StatePaused    PlaybackState = "paused"
	StateBuffering PlaybackState = "buffering"
	StateStopped   PlaybackState = "stopped"
)

// Action identifies a bounded transport control action supported by a session
// or invoked from the lock screen, notification, or headset.
type Action string

const (
	ActionPlay     Action = "play"
	ActionPause    Action = "pause"
	ActionStop     Action = "stop"
	ActionNext     Action = "next"
	ActionPrevious Action = "previous"
	ActionSeek     Action = "seek"
)

const (
	MaxTextBytes    = 128
	MinPlaybackRate = 0.25
	MaxPlaybackRate = 4.0
)

// Request publishes Now Playing state or clears an active media session.
type Request struct {
	Operation       Operation     `json:"operation"`
	Title           string        `json:"title,omitempty"`
	Artist          string        `json:"artist,omitempty"`
	Album           string        `json:"album,omitempty"`
	State           PlaybackState `json:"state,omitempty"`
	PositionMillis  int64         `json:"positionMillis,omitempty"`
	DurationMillis  int64         `json:"durationMillis,omitempty"`
	PlaybackRate    float64       `json:"playbackRate,omitempty"`
	AllowedActions  []Action      `json:"allowedActions,omitempty"`
	BackgroundAudio bool          `json:"backgroundAudio,omitempty"`
}

// ControlEvent is one bounded remote transport command received from the OS
// lock screen, media notification, or headset media buttons.
type ControlEvent struct {
	Command            Action `json:"command"`
	SeekPositionMillis int64  `json:"seekPositionMillis,omitempty"`
	// TimestampNanos is a positive monotonic platform event timestamp in
	// nanoseconds (elapsedRealtimeNanos on Android).
	TimestampNanos int64 `json:"timestampNanos"`
}

// ValidAction reports whether action is one of the bounded transport commands.
func ValidAction(action Action) bool {
	switch action {
	case ActionPlay, ActionPause, ActionStop, ActionNext, ActionPrevious, ActionSeek:
		return true
	default:
		return false
	}
}

// Validate checks a publish or clear request without touching OS media APIs.
func (request Request) Validate() error {
	switch request.Operation {
	case Clear:
		if request.Title != "" || request.Artist != "" || request.Album != "" || request.State != "" ||
			request.PositionMillis != 0 || request.DurationMillis != 0 || request.PlaybackRate != 0 ||
			len(request.AllowedActions) != 0 || request.BackgroundAudio {
			return errors.New("mediacontrols: clear request cannot include publish fields")
		}
		return nil
	case Publish:
		if strings.TrimSpace(request.Title) == "" || !uitext.Plain(request.Title, MaxTextBytes) {
			return errors.New("mediacontrols: title must be non-empty plain text of at most 128 bytes")
		}
		if !uitext.Plain(request.Artist, MaxTextBytes) || !uitext.Plain(request.Album, MaxTextBytes) {
			return errors.New("mediacontrols: artist and album must be plain text of at most 128 bytes")
		}
		if request.PositionMillis < 0 || request.DurationMillis < 0 {
			return errors.New("mediacontrols: position and duration must be non-negative")
		}
		if request.DurationMillis > 0 && request.PositionMillis > request.DurationMillis {
			return errors.New("mediacontrols: position cannot exceed duration")
		}
		if math.IsNaN(request.PlaybackRate) || math.IsInf(request.PlaybackRate, 0) {
			return errors.New("mediacontrols: playback rate must be finite")
		}
		switch request.State {
		case StatePlaying:
			if request.PlaybackRate < MinPlaybackRate || request.PlaybackRate > MaxPlaybackRate {
				return errors.New("mediacontrols: playing state requires playback rate between 0.25 and 4.0")
			}
		case StatePaused, StateStopped:
			if request.PlaybackRate != 0 {
				return errors.New("mediacontrols: paused or stopped state requires playback rate 0")
			}
		case StateBuffering:
			if request.PlaybackRate != 0 && (request.PlaybackRate < MinPlaybackRate || request.PlaybackRate > MaxPlaybackRate) {
				return errors.New("mediacontrols: buffering state requires playback rate 0 or between 0.25 and 4.0")
			}
		default:
			return errors.New("mediacontrols: invalid playback state")
		}
		if len(request.AllowedActions) > 6 {
			return errors.New("mediacontrols: too many allowed actions")
		}
		seen := make(map[Action]bool, len(request.AllowedActions))
		for _, action := range request.AllowedActions {
			if !ValidAction(action) || seen[action] {
				return errors.New("mediacontrols: allowed actions must be unique valid transport actions")
			}
			seen[action] = true
		}
		return nil
	default:
		return errors.New("mediacontrols: invalid operation")
	}
}

// Validate checks a remote control command before delivering it to Go handlers.
func (event ControlEvent) Validate() error {
	if !ValidAction(event.Command) {
		return errors.New("mediacontrols: invalid control command")
	}
	if event.TimestampNanos <= 0 {
		return errors.New("mediacontrols: control event requires a positive timestamp")
	}
	if event.SeekPositionMillis < 0 {
		return errors.New("mediacontrols: seek position must be non-negative")
	}
	if event.Command != ActionSeek && event.SeekPositionMillis != 0 {
		return errors.New("mediacontrols: seek position is only valid for seek commands")
	}
	return nil
}

// Accept verifies that a remote control command is valid and permitted by this
// published session's AllowedActions and duration bounds.
func (request Request) Accept(event ControlEvent) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if request.Operation != Publish {
		return errors.New("mediacontrols: cleared session cannot accept control commands")
	}
	if err := event.Validate(); err != nil {
		return err
	}
	if !slices.Contains(request.AllowedActions, event.Command) {
		return errors.New("mediacontrols: command is not in allowed actions")
	}
	if event.Command == ActionSeek && request.DurationMillis > 0 && event.SeekPositionMillis > request.DurationMillis {
		return errors.New("mediacontrols: seek position exceeds published duration")
	}
	return nil
}
