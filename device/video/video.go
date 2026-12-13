// Package video validates bounded foreground video player definitions and playback state.
package video

import (
	"errors"
	"math"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	// PlayLocal plays a video file inside the app's private data directory.
	PlayLocal = "play-local"
	// PlayStream plays a remote HTTPS video stream.
	PlayStream = "play-stream"
	// Seek repositions playback within the media's bounds.
	Seek = "seek"
	// PictureInPicture floats foreground video playback in an OS Picture-in-Picture window.
	PictureInPicture = "picture-in-picture"

	// VideoComponent names the built-in foreground video player component.
	VideoComponent = "video"

	// MaxLocalPathBytes bounds relative app-private local video keys.
	MaxLocalPathBytes = 512
	// MaxStreamURLBytes bounds HTTPS stream URLs.
	MaxStreamURLBytes = 2048
	// MaxTitleBytes bounds the accessible video title.
	MaxTitleBytes = 256
	// MaxPosterLabelBytes bounds the accessible poster description.
	MaxPosterLabelBytes = 512
	// MaxPositionMillis bounds playback positions and durations so they fit
	// signed 32-bit millisecond media APIs without overflow.
	MaxPositionMillis int64 = math.MaxInt32
)

// State describes the player's bounded lifecycle state.
type State string

const (
	StateIdle    State = "idle"
	StateLoading State = "loading"
	StateReady   State = "ready"
	StatePlaying State = "playing"
	StatePaused  State = "paused"
	StateEnded   State = "ended"
	StateError   State = "error"
)

// ErrorCode classifies playback failures without exposing raw exception strings or URLs.
type ErrorCode string

const (
	ErrorUnsupported ErrorCode = "unsupported"
	ErrorNetwork     ErrorCode = "network"
	ErrorDecode      ErrorCode = "decode"
	ErrorUnavailable ErrorCode = "unavailable"
	ErrorFailed      ErrorCode = "failed"
)

// Source identifies either an app-private local video file or an HTTPS stream.
// Exactly one of LocalPath or StreamURL must be populated.
type Source struct {
	LocalPath string `json:"localPath,omitempty"`
	StreamURL string `json:"streamUrl,omitempty"`
}

// Player describes a bounded foreground video player configuration.
type Player struct {
	LocalPath             string `json:"localPath,omitempty"`
	StreamURL             string `json:"streamUrl,omitempty"`
	Title                 string `json:"title,omitempty"`
	InitialPositionMillis int64  `json:"initialPositionMillis,omitempty"`
	Muted                 bool   `json:"muted,omitempty"`
	Loop                  bool   `json:"loop,omitempty"`
	AutoPlay              bool   `json:"autoPlay,omitempty"`
	AllowPictureInPicture bool   `json:"allowPictureInPicture,omitempty"`
	PosterLabel           string `json:"posterLabel,omitempty"`
}

// PlaybackEvent reports a bounded playback state transition from a renderer.
type PlaybackEvent struct {
	State            State     `json:"state"`
	PositionMillis   int64     `json:"positionMillis"`
	DurationMillis   int64     `json:"durationMillis"`
	ErrorCode        ErrorCode `json:"errorCode,omitempty"`
	PictureInPicture bool      `json:"pictureInPicture,omitempty"`
}

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// Source returns the player's source fields as a Source value.
func (player Player) Source() Source {
	return Source{LocalPath: player.LocalPath, StreamURL: player.StreamURL}
}

// RequiredOperation returns PlayLocal for a local source, PlayStream for an
// HTTPS stream source, or "" when the source is ambiguous or empty.
func (player Player) RequiredOperation() string {
	return player.Source().RequiredOperation()
}

// RequiredOperation returns PlayLocal for a local source, PlayStream for an
// HTTPS stream source, or "" when the source is ambiguous or empty.
func (source Source) RequiredOperation() string {
	switch {
	case source.LocalPath != "" && source.StreamURL == "":
		return PlayLocal
	case source.StreamURL != "" && source.LocalPath == "":
		return PlayStream
	default:
		return ""
	}
}

// Validate checks that exactly one source is set and satisfies local-path or
// HTTPS-stream policy.
func (source Source) Validate() error {
	hasLocal := source.LocalPath != ""
	hasStream := source.StreamURL != ""
	if hasLocal == hasStream {
		return errors.New("video: exactly one of localPath or streamUrl is required")
	}
	if hasLocal {
		return ValidateLocalPath(source.LocalPath)
	}
	return ValidateStreamURL(source.StreamURL)
}

// ValidateLocalPath validates a relative app-private video file key.
func ValidateLocalPath(value string) error {
	invalid := errors.New("video: localPath must be a bounded relative .mp4, .webm, or .m4v path")
	if value == "" || !uitext.Plain(value, MaxLocalPathBytes) || strings.TrimSpace(value) != value {
		return invalid
	}
	if strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") ||
		strings.ContainsAny(value, "\\:?#") || strings.Contains(value, "..") || strings.Contains(value, "//") {
		return invalid
	}
	segments := strings.Split(value, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.TrimSpace(segment) != segment {
			return invalid
		}
	}
	base := segments[len(segments)-1]
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".mp4", ".webm", ".m4v":
	default:
		return invalid
	}
	if len(base) <= len(ext) {
		return invalid
	}
	return nil
}

// ValidateStreamURL validates an HTTPS stream URL without credentials.
func ValidateStreamURL(value string) error {
	invalid := errors.New("video: streamUrl must be an HTTPS URL without credentials")
	if value == "" || !uitext.Plain(value, MaxStreamURLBytes) ||
		strings.ContainsFunc(value, unicode.IsSpace) || strings.Contains(value, "\\") ||
		!strings.HasPrefix(value, "https://") {
		return invalid
	}
	authority := value[len("https://"):]
	if cut := strings.IndexAny(authority, "/?#"); cut >= 0 {
		authority = authority[:cut]
	}
	if authority == "" || strings.Contains(authority, "@") || strings.HasSuffix(authority, ":") {
		return invalid
	}
	parsed, err := url.Parse(value)
	if err != nil || !parsed.IsAbs() || parsed.Scheme != "https" || parsed.User != nil ||
		parsed.Host == "" || strings.HasSuffix(parsed.Host, ":") || !validHost(parsed.Hostname()) {
		return invalid
	}
	if port := parsed.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return invalid
		}
	}
	return nil
}

func validHost(host string) bool {
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return false
	}
	labels := strings.Split(host, ".")
	last := labels[len(labels)-1]
	if len(labels) > 1 && (last == "" || last[0] >= '0' && last[0] <= '9') {
		return false
	}
	for _, label := range labels {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// Validate checks the player's source, labels and initial seek bounds.
func (player Player) Validate() error {
	if err := player.Source().Validate(); err != nil {
		return err
	}
	if player.Title != "" && (strings.TrimSpace(player.Title) == "" || !uitext.Plain(player.Title, MaxTitleBytes)) {
		return errors.New("video: title must be bounded plain text")
	}
	if player.PosterLabel != "" && (strings.TrimSpace(player.PosterLabel) == "" || !uitext.Plain(player.PosterLabel, MaxPosterLabelBytes)) {
		return errors.New("video: posterLabel must be bounded plain text")
	}
	if player.InitialPositionMillis < 0 || player.InitialPositionMillis > MaxPositionMillis {
		return errors.New("video: initialPositionMillis must be between 0 and MaxPositionMillis")
	}
	return nil
}

// Valid reports whether state is a defined player lifecycle state.
func (state State) Valid() bool {
	switch state {
	case StateIdle, StateLoading, StateReady, StatePlaying, StatePaused, StateEnded, StateError:
		return true
	default:
		return false
	}
}

// Valid reports whether code is a bounded safe error code.
func (code ErrorCode) Valid() bool {
	switch code {
	case ErrorUnsupported, ErrorNetwork, ErrorDecode, ErrorUnavailable, ErrorFailed:
		return true
	default:
		return false
	}
}

// Validate checks a renderer-reported playback event for bounded state,
// positions, and safe error classification.
func (event PlaybackEvent) Validate() error {
	if !event.State.Valid() {
		return errors.New("video: invalid playback state")
	}
	if event.PositionMillis < 0 || event.PositionMillis > MaxPositionMillis ||
		event.DurationMillis < 0 || event.DurationMillis > MaxPositionMillis {
		return errors.New("video: playback position and duration must be bounded and non-negative")
	}
	if event.DurationMillis > 0 && event.PositionMillis > event.DurationMillis {
		return errors.New("video: playback position exceeds duration")
	}
	if event.State == StateError {
		if !event.ErrorCode.Valid() {
			return errors.New("video: error state requires a bounded error code")
		}
	} else if event.ErrorCode != "" {
		return errors.New("video: errorCode is only allowed in error state")
	}
	return nil
}

// ClampPosition bounds positionMillis to [0, durationMillis] when durationMillis
// is positive, or [0, MaxPositionMillis] when duration is unknown (<= 0).
func ClampPosition(positionMillis, durationMillis int64) int64 {
	if positionMillis < 0 {
		return 0
	}
	limit := MaxPositionMillis
	if durationMillis > 0 && durationMillis < limit {
		limit = durationMillis
	}
	if positionMillis > limit {
		return limit
	}
	return positionMillis
}
