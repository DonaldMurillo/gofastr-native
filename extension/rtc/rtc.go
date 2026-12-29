// Package rtc provides a compiled WebRTC voice/video call and multi-party
// huddle stage component across UIKit, native Android, and mobile WebView.
//
// Adapters speak GoFastr's battery/rtc /rtc/signal WebSocket wire protocol
// (snapshot, roster, join, leave, signal offer/answer/ice, status, iceServers),
// wait for Join or Answer before capturing media or opening signaling, unless
// the app passes a Session.JoinToken for a call the person just chose, and preserve
// active sessions across same-ID component updates.
//
// Authenticated signaling uses RegisterSignaling so bearer tokens remain in Go
// process memory behind an opaque SignalingSession token ("rtc-<hex>") and
// never enter Component.Payload or WebSocket URLs:
//
//	wsURL := rtc.BuildSignalWSURL("https://chat.example.com", "/rtc/signal?room=call-1")
//	sigSession, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{
//		WSURL:     wsURL,
//		AuthToken: token,
//	})
//	if err != nil {
//		return err
//	}
//	defer closeSig()
//
//	session := rtc.Session{
//		ID:               "call-1",
//		Room:             "call-1",
//		Title:            "Team Huddle",
//		Mode:             rtc.ModeHuddle,
//		Kind:             rtc.KindAudio,
//		State:            rtc.StateActive,
//		SignalingSession: sigSession,
//	}
//	comp, err := rtc.Block("call_stage", session, nil)
package rtc

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
)

// Name is the compiled component capability.
const Name = "gofastr.rtc/v1"

// Supported session modes.
const (
	ModeDirect = "direct"
	ModeHuddle = "huddle"
)

// Supported session media kinds.
const (
	KindAudio = "audio"
	KindVideo = "video"
)

// Supported session lifecycle states.
const (
	StateRinging    = "ringing"
	StateActive     = "active"
	StateConnecting = "connecting"
	StateEnded      = "ended"
)

// Validation and runtime limits enforced by Validate and signaling helpers.
const (
	MaxParticipants            = 32
	MaxPeers                   = 16
	MaxIDBytes                 = 128
	MaxRoomBytes               = 256
	MaxTitleBytes              = 256
	MaxNameBytes               = 128
	MaxLabelBytes              = 128
	MaxURLBytes                = 4096
	MaxEventKeyBytes           = 128
	MaxDestinationRoute        = 4096
	MaxActiveSignalingSessions = 32
	MaxSignalingMessageBytes   = 64 << 10
	MaxSignalingQueue          = 64
	MaxSignalingRetries        = 5
	MaxErrorBytes              = 256
)

// Limits every adapter keeps while the person shares their screen. A frame
// that is larger than the limits or arrives too early is dropped, never queued.
const (
	// MaxScreenShareEdge is the longest side of a shared frame, in pixels.
	// Larger screens are scaled down.
	MaxScreenShareEdge = 1280
	// MaxScreenShareFPS is the most frames a phone sends each second.
	MaxScreenShareFPS = 8
	// MaxScreenShareFrameBytes is the largest encoded frame the native capture
	// hands to the media engine.
	MaxScreenShareFrameBytes = 512 << 10
)

var forbiddenCredentialQueryKeys = map[string]struct{}{
	"token":        {},
	"access_token": {},
	"auth_token":   {},
	"auth":         {},
	"key":          {},
	"apikey":       {},
	"api_key":      {},
	"secret":       {},
	"password":     {},
	"jwt":          {},
	"session":      {},
	"bearer":       {},
}

// Participant describes one participant in a call or huddle roster.
type Participant struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	JoinedAt int64  `json:"joinedAt,omitempty"`
}

// Session configures one voice/video call or multi-party huddle stage.
type Session struct {
	ID               string `json:"id"`
	Room             string `json:"room,omitempty"`
	Title            string `json:"title,omitempty"`
	Mode             string `json:"mode,omitempty"`
	Kind             string `json:"kind,omitempty"`
	State            string `json:"state,omitempty"`
	StartedAt        int64  `json:"startedAt,omitempty"`
	AnsweredAt       int64  `json:"answeredAt,omitempty"`
	ViewerID         string `json:"viewerId,omitempty"`
	ViewerName       string `json:"viewerName,omitempty"`
	CanEndAll        bool   `json:"canEndAll,omitempty"`
	OfflineMode      bool   `json:"offlineMode,omitempty"`
	ConnectionLabel  string `json:"connectionLabel,omitempty"`
	ServerURL        string `json:"serverUrl,omitempty"`
	WSURL            string `json:"wsUrl,omitempty"`
	SignalingSession string `json:"signalingSession,omitempty"`
	StartVideo       bool   `json:"startVideo,omitempty"`
	// Outgoing says that the viewer started this call. While it rings, the stage
	// offers Join instead of Answer and Decline.
	Outgoing bool `json:"outgoing,omitempty"`
	// JoinToken joins as soon as the stage appears, with StartVideo choosing the
	// camera. Get one from [NewJoinToken] when the person starts or answers this
	// call with a button in your app. Without one the stage shows its own Join
	// or Answer button.
	JoinToken string `json:"joinToken,omitempty"`
	// ScreenShare adds a Share screen control to the call dock. It is off by
	// default. The person starts and stops sharing, and the system asks for
	// consent each time. While they share, the others get the screen in place
	// of the camera, and the camera comes back afterwards if it was on.
	//
	// Native Android shares the whole screen and needs a build with
	// --android-screen-share. UIKit shares this app only. The WebView adapter
	// uses the browser's getDisplayMedia. Where sharing is not possible the
	// control is not shown. Frames stay within [MaxScreenShareEdge],
	// [MaxScreenShareFPS] and [MaxScreenShareFrameBytes].
	ScreenShare bool `json:"screenShare,omitempty"`
	// MicrophoneChoice adds a control that lists the microphones by name and
	// switches between them, before joining and during a call. It is off by
	// default. The choice is kept on the phone for the next call, and a call
	// falls back to the default microphone when the chosen one is gone. With
	// one microphone the control is not shown.
	//
	// With it off the stage has no such control and uses the system's own
	// routing: on Android the speaker switch alone, as in earlier versions.
	MicrophoneChoice bool          `json:"microphoneChoice,omitempty"`
	LeaveEvent       string        `json:"leaveEvent,omitempty"`
	EndAllEvent      string        `json:"endAllEvent,omitempty"`
	Participants     []Participant `json:"participants,omitempty"`
}

//go:embed gofastr-native.extension.json GofastrRTC.swift RTCCore.java GofastrRTCScreen.java GofastrRTC.java rtc.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

// Definition returns the compiled extension definition for registration with
// nativeui.NewWithExtensions.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest:          manifest,
		Assets:            assets,
		ValidateComponent: validate,
	}
}

// BuildSignalWSURL converts an HTTPS/WSS (or loopback HTTP/WS) server URL and
// relative signal path into a credential-free wss:// (or loopback ws://)
// signaling URL. It returns "" if serverURL or signalPath is malformed, uses
// plaintext http/ws for a non-loopback host, attempts to override the target
// host, or contains userinfo or credential query parameters.
//
// Pass bearer tokens via RegisterSignaling instead of embedding them in URLs.
func BuildSignalWSURL(serverURL, signalPath string) string {
	rawBase := strings.Trim(serverURL, " ")
	if rawBase == "" || len(rawBase) > MaxURLBytes || hasForbiddenURLChars(rawBase) {
		return ""
	}
	parsedBase, err := url.Parse(rawBase)
	if err != nil || parsedBase.Opaque != "" || parsedBase.User != nil ||
		parsedBase.Host == "" || parsedBase.Hostname() == "" || strings.Contains(parsedBase.Host, "@") {
		return ""
	}
	if err := checkPort(parsedBase.Port()); err != nil {
		return ""
	}
	if hasCredentialQueryParam(parsedBase.RawQuery) {
		return ""
	}
	var wsScheme string
	switch strings.ToLower(parsedBase.Scheme) {
	case "https", "wss":
		wsScheme = "wss"
	case "http", "ws":
		if !isLoopbackHost(parsedBase.Hostname()) {
			return ""
		}
		wsScheme = "ws"
	default:
		return ""
	}

	sigPath := strings.Trim(signalPath, " ")
	if sigPath == "" {
		sigPath = "/rtc/signal"
	}
	if len(sigPath) > MaxURLBytes || hasForbiddenURLChars(sigPath) || strings.HasPrefix(sigPath, "//") {
		return ""
	}
	parsedSig, err := url.Parse(sigPath)
	if err != nil || parsedSig.IsAbs() || parsedSig.Scheme != "" || parsedSig.Host != "" ||
		parsedSig.User != nil || parsedSig.Opaque != "" {
		return ""
	}
	if hasCredentialQueryParam(parsedSig.RawQuery) {
		return ""
	}

	resolved := parsedBase.ResolveReference(parsedSig)
	resolved.Scheme = wsScheme
	resolved.User = nil
	resolved.Fragment = ""

	if hasCredentialQueryParam(resolved.RawQuery) {
		return ""
	}
	out := resolved.String()
	if len(out) > MaxURLBytes {
		return ""
	}
	if err := validateWSURL(out); err != nil {
		return ""
	}
	return out
}

// Block validates session and destinations and freezes them into a keyed
// rendering component. When LeaveEvent or EndAllEvent is set, destinations must
// map each declared event key to a Go route.
func Block(id string, session Session, destinations map[string]string) (extension.Component, error) {
	return BlockWithActions(id, session, destinations, nil)
}

// BlockWithActions validates session, destinations, and route actions and
// freezes them into a keyed rendering component. When LeaveEvent or EndAllEvent
// is set, each declared event key must be bound in either destinations or
// actions (never both, and never an unreferenced key).
func BlockWithActions(id string, session Session, destinations, actions map[string]string) (extension.Component, error) {
	if !behavior.SafeToken(id) {
		return extension.Component{}, errors.New("rtc: invalid component identity")
	}
	if err := Validate(session); err != nil {
		return extension.Component{}, err
	}
	if err := checkEventBindings(session, destinations, actions); err != nil {
		return extension.Component{}, err
	}
	if !joinTokenValid(session.JoinToken, session.ID, time.Now()) {
		session.JoinToken = ""
	}
	data, err := json.Marshal(session)
	if err != nil {
		return extension.Component{}, err
	}
	if len(data) > extension.MaxComponentPayload {
		return extension.Component{}, errors.New("rtc: payload exceeds component limit")
	}
	return extension.Component{
		ID:           id,
		Name:         Name,
		Payload:      string(data),
		Destinations: maps.Clone(destinations),
		Actions:      maps.Clone(actions),
	}, nil
}

func validate(component extension.Component) error {
	if component.Name != Name || !behavior.SafeToken(component.ID) {
		return errors.New("rtc: invalid component identity")
	}
	var session Session
	if err := extension.DecodeComponent(component.Payload, &session); err != nil {
		return err
	}
	if err := Validate(session); err != nil {
		return err
	}
	return checkEventBindings(session, component.Destinations, component.Actions)
}

func checkEventBindings(session Session, destinations, actions map[string]string) error {
	checkRequired := func(field, key string) error {
		if key == "" {
			return nil
		}
		_, inDest := destinations[key]
		_, inAction := actions[key]
		if inDest && inAction {
			return fmt.Errorf("rtc: %s %q cannot bind to both a destination and an action", field, key)
		}
		if !inDest && !inAction {
			return fmt.Errorf("rtc: %s %q has no destination or action", field, key)
		}
		return nil
	}
	if err := checkRequired("leaveEvent", session.LeaveEvent); err != nil {
		return err
	}
	if err := checkRequired("endAllEvent", session.EndAllEvent); err != nil {
		return err
	}
	for key, route := range destinations {
		if !behavior.SafeToken(key) {
			return fmt.Errorf("rtc: invalid destination key %q", key)
		}
		if key != session.LeaveEvent && key != session.EndAllEvent {
			return fmt.Errorf("rtc: destination %q does not match leaveEvent or endAllEvent", key)
		}
		if route == "" || len(route) > MaxDestinationRoute {
			return fmt.Errorf("rtc: invalid destination route for %q", key)
		}
		if _, overlap := actions[key]; overlap {
			return fmt.Errorf("rtc: event %q cannot bind to both a destination and an action", key)
		}
	}
	for key, actionID := range actions {
		if !behavior.SafeToken(key) {
			return fmt.Errorf("rtc: invalid action key %q", key)
		}
		if key != session.LeaveEvent && key != session.EndAllEvent {
			return fmt.Errorf("rtc: action %q does not match leaveEvent or endAllEvent", key)
		}
		if !behavior.SafeToken(actionID) {
			return fmt.Errorf("rtc: invalid action id for %q", key)
		}
		if _, overlap := destinations[key]; overlap {
			return fmt.Errorf("rtc: event %q cannot bind to both a destination and an action", key)
		}
	}
	return nil
}

// Validate checks a Session against the security and size bounds every renderer
// relies on.
func Validate(s Session) error {
	if !behavior.SafeToken(s.ID) || len(s.ID) > MaxIDBytes {
		return errors.New("rtc: invalid session id")
	}
	if !plainLine(s.Room, MaxRoomBytes) {
		return errors.New("rtc: invalid room")
	}
	if !plainLine(s.Title, MaxTitleBytes) {
		return errors.New("rtc: invalid title")
	}
	if s.Mode != "" && s.Mode != ModeDirect && s.Mode != ModeHuddle {
		return fmt.Errorf("rtc: unsupported mode %q", s.Mode)
	}
	if s.Kind != "" && s.Kind != KindAudio && s.Kind != KindVideo {
		return fmt.Errorf("rtc: unsupported kind %q", s.Kind)
	}
	if s.State != "" && s.State != StateRinging && s.State != StateActive &&
		s.State != StateConnecting && s.State != StateEnded {
		return fmt.Errorf("rtc: unsupported state %q", s.State)
	}
	if s.StartedAt < 0 {
		return errors.New("rtc: startedAt must be non-negative")
	}
	if s.AnsweredAt < 0 {
		return errors.New("rtc: answeredAt must be non-negative")
	}
	if !plainLine(s.ViewerID, MaxIDBytes) {
		return errors.New("rtc: invalid viewerId")
	}
	if !plainLine(s.ViewerName, MaxNameBytes) {
		return errors.New("rtc: invalid viewerName")
	}
	if !plainLine(s.ConnectionLabel, MaxLabelBytes) {
		return errors.New("rtc: invalid connectionLabel")
	}
	if s.ServerURL != "" {
		if err := validateHTTPURL(s.ServerURL); err != nil {
			return err
		}
	}
	if s.WSURL != "" {
		if err := validateWSURL(s.WSURL); err != nil {
			return err
		}
	}
	if s.SignalingSession != "" && !validSignalingSession(s.SignalingSession) {
		return errors.New("rtc: invalid signalingSession")
	}
	if s.JoinToken != "" && !behavior.SafeToken(s.JoinToken) {
		return errors.New("rtc: invalid joinToken")
	}
	if s.LeaveEvent != "" && (!behavior.SafeToken(s.LeaveEvent) || len(s.LeaveEvent) > MaxEventKeyBytes) {
		return errors.New("rtc: invalid leaveEvent")
	}
	if s.EndAllEvent != "" && (!behavior.SafeToken(s.EndAllEvent) || len(s.EndAllEvent) > MaxEventKeyBytes) {
		return errors.New("rtc: invalid endAllEvent")
	}
	if len(s.Participants) > MaxParticipants {
		return fmt.Errorf("rtc: expected at most %d participants", MaxParticipants)
	}
	seen := make(map[string]struct{}, len(s.Participants))
	for i, p := range s.Participants {
		if !behavior.SafeToken(p.ID) || len(p.ID) > MaxIDBytes {
			return fmt.Errorf("rtc: participant %d has invalid id", i)
		}
		if _, dup := seen[p.ID]; dup {
			return fmt.Errorf("rtc: duplicate participant id %q", p.ID)
		}
		seen[p.ID] = struct{}{}
		if !plainLine(p.Name, MaxNameBytes) {
			return fmt.Errorf("rtc: participant %d has invalid name", i)
		}
		if p.JoinedAt < 0 {
			return fmt.Errorf("rtc: participant %d has negative joinedAt", i)
		}
	}
	return nil
}

func validSignalingSession(session string) bool {
	return strings.HasPrefix(session, "rtc-") && len(session) > 4 && len(session) <= MaxIDBytes && behavior.SafeToken(session)
}

func validateHTTPURL(raw string) error {
	if raw == "" || !plainLine(raw, MaxURLBytes) || hasForbiddenURLChars(raw) {
		return errors.New("rtc: invalid serverUrl")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.User != nil ||
		parsed.Host == "" || parsed.Hostname() == "" || strings.Contains(parsed.Host, "@") {
		return errors.New("rtc: serverUrl must be an absolute https (or loopback http) URL without userinfo")
	}
	if err := checkPort(parsed.Port()); err != nil {
		return errors.New("rtc: serverUrl has invalid port")
	}
	if hasCredentialQueryParam(parsed.RawQuery) {
		return errors.New("rtc: serverUrl must not carry credential query parameters")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return errors.New("rtc: non-loopback serverUrl must use https")
	default:
		return errors.New("rtc: serverUrl scheme must be https or loopback http")
	}
}

func validateWSURL(raw string) error {
	if raw == "" || !plainLine(raw, MaxURLBytes) || hasForbiddenURLChars(raw) {
		return errors.New("rtc: invalid wsUrl")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.User != nil ||
		parsed.Host == "" || parsed.Hostname() == "" || strings.Contains(parsed.Host, "@") {
		return errors.New("rtc: wsUrl must be an absolute wss (or loopback ws) URL without userinfo")
	}
	if parsed.Fragment != "" {
		return errors.New("rtc: wsUrl must not include a fragment")
	}
	if err := checkPort(parsed.Port()); err != nil {
		return errors.New("rtc: wsUrl has invalid port")
	}
	if hasCredentialQueryParam(parsed.RawQuery) {
		return errors.New("rtc: wsUrl must not carry credential query parameters")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "wss":
		return nil
	case "ws":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return errors.New("rtc: non-loopback wsUrl must use wss")
	default:
		return errors.New("rtc: wsUrl scheme must be wss or loopback ws")
	}
}

func hasCredentialQueryParam(rawQuery string) bool {
	if rawQuery == "" {
		return false
	}
	if strings.ContainsRune(rawQuery, ';') {
		for _, part := range strings.FieldsFunc(rawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
			key, _, _ := strings.Cut(part, "=")
			if unescaped, err := url.QueryUnescape(key); err == nil {
				key = unescaped
			}
			if _, bad := forbiddenCredentialQueryKeys[strings.ToLower(strings.TrimSpace(key))]; bad {
				return true
			}
		}
		return true
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return true
	}
	for k := range values {
		if _, bad := forbiddenCredentialQueryKeys[strings.ToLower(strings.TrimSpace(k))]; bad {
			return true
		}
	}
	return false
}

func hasForbiddenURLChars(raw string) bool {
	if !utf8.ValidString(raw) {
		return true
	}
	for _, r := range raw {
		if r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func checkPort(port string) error {
	if port == "" {
		return nil
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("invalid port")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	lower := strings.ToLower(strings.Trim(host, "[]"))
	return lower == "localhost" || lower == "127.0.0.1" || lower == "::1"
}

func plainLine(value string, limit int) bool {
	if !utf8.ValidString(value) || len(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
