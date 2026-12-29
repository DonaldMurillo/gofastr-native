// Package rtcroom holds what Go clients of a GoFastr battery/rtc room share:
// the address check, the room's messages and the order of its peers.
package rtcroom

import (
	"encoding/json"
	"net"
	"net/url"
	"strings"

	"github.com/pion/webrtc/v4"
)

// URLProblem says what is wrong with a signaling address.
type URLProblem int

const (
	URLOK URLProblem = iota
	// URLInvalid is an address that does not parse, has no host, or carries
	// user information or a fragment.
	URLInvalid
	// URLCredential is an address with a credential in its query.
	URLCredential
	// URLInsecure is an address that is neither wss nor ws to this computer.
	URLInsecure
)

// CheckURL accepts wss addresses, and ws addresses to this computer, that
// carry no credential.
func CheckURL(raw string) URLProblem {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return URLInvalid
	}
	for key := range u.Query() {
		switch strings.ToLower(key) {
		case "token", "access_token", "auth_token", "auth", "key", "apikey", "api_key", "secret", "password", "jwt", "session", "bearer":
			return URLCredential
		}
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme == "wss" || u.Scheme == "ws" && (host == "localhost" || ip != nil && ip.IsLoopback()) {
		return URLOK
	}
	return URLInsecure
}

// ValidToken reports whether token can go in an Authorization header.
func ValidToken(token string) bool {
	return !strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' })
}

// PeerInfo is a room member as the server describes it.
type PeerInfo struct {
	ID     string `json:"id"`
	User   string `json:"user"`
	Name   string `json:"name"`
	Order  int64  `json:"order"`
	Status *struct {
		Muted bool `json:"muted"`
	} `json:"status"`
}

// Before reports whether a sorts before b in the room: by join order, then
// by ID. The later one is the polite side and waits for the offer.
func Before(a, b PeerInfo) bool {
	return a.Order < b.Order || a.Order == b.Order && a.ID < b.ID
}

// Message is one message from the room.
type Message struct {
	Type    string `json:"type"`
	Payload *struct {
		PeerInfo
		Self       *PeerInfo          `json:"self"`
		Peers      []PeerInfo         `json:"peers"`
		ICEServers []webrtc.ICEServer `json:"iceServers"`
		From       string             `json:"from"`
		Type       string             `json:"type"`
		Data       json.RawMessage    `json:"data"`
	} `json:"payload"`
}

// Decode returns the message in text, or nil when it is not one a client
// acts on.
func Decode(text string) *Message {
	var message Message
	if json.Unmarshal([]byte(text), &message) != nil || message.Payload == nil {
		return nil
	}
	switch message.Type {
	case "snapshot":
		if message.Payload.Self == nil || message.Payload.Self.ID == "" {
			return nil
		}
	case "join", "leave", "status":
		if message.Payload.ID == "" {
			return nil
		}
	case "signal":
		if message.Payload.From == "" || message.Payload.Type == "" {
			return nil
		}
	case "roster", "iceServers":
	default:
		return nil
	}
	return &message
}

// End is why a room closed a connection for good.
type End int

const (
	// EndNone is a close that a client may retry after.
	EndNone End = iota
	// EndElsewhere is the same peer joining from another device.
	EndElsewhere
	// EndFull is a room with no free place.
	EndFull
	// EndOver is a room that is gone.
	EndOver
	// EndSignedOut is a session that ended or was never valid.
	EndSignedOut
	// EndRefused is any other refusal by the server.
	EndRefused
)

// CloseReason sorts a WebSocket close code. A refused upgrade counts as
// 4000 plus its HTTP status, which is also what the server closes with.
func CloseReason(code int) End {
	switch code {
	case 1000:
		return EndElsewhere
	case 4409:
		return EndFull
	case 4404, 4410:
		return EndOver
	case 4401:
		return EndSignedOut
	}
	if code >= 4400 && code < 4500 {
		return EndRefused
	}
	return EndNone
}

// Fingerprint returns the first certificate fingerprint line of an SDP. A
// description with another fingerprint comes from another connection.
func Fingerprint(sdp string) string {
	_, rest, _ := strings.Cut(sdp, "a=fingerprint:")
	line, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(line)
}
