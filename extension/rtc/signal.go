package rtc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
)

// reconnect delay, guarded for tests that shorten it.
var (
	testHooksMu              sync.RWMutex
	signalReconnectBaseDelay = 600 * time.Millisecond
)

func getReconnectBaseDelay() time.Duration {
	testHooksMu.RLock()
	defer testHooksMu.RUnlock()
	return signalReconnectBaseDelay
}

// SignalingConfig configures a Go-owned signaling WebSocket session.
// AuthToken is stored exclusively in Go process memory and sent in the HTTP
// Authorization header during the wss:// WebSocket handshake; it never enters
// Component.Payload or WebSocket URLs.
type SignalingConfig struct {
	WSURL     string
	AuthToken string
}

type signalResult struct {
	OK        bool     `json:"ok"`
	State     string   `json:"state,omitempty"`
	Messages  []string `json:"messages,omitempty"`
	CloseCode int      `json:"closeCode,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type signalSessionEntry struct {
	wsURL     string
	authToken string

	mu            sync.Mutex
	state         string
	lastCloseCode int
	lastError     string
	gen           uint64
	cancel        context.CancelFunc
	conn          *wsclient.Conn
	outbound      chan string
	inbound       []string
}

var signalRegistry = struct {
	mu       sync.Mutex
	sessions map[string]*signalSessionEntry
}{
	sessions: make(map[string]*signalSessionEntry),
}

// RegisterSignaling binds a Go-owned signaling WebSocket configuration behind
// an opaque SignalingSession token ("rtc-<hex>") to place in
// Session.SignalingSession. Cleartext ws:// URLs are refused whenever AuthToken
// is non-empty. Calling the returned close function is idempotent, closes any
// active socket, stops reconnects, and unregisters the session.
func RegisterSignaling(cfg SignalingConfig) (sessionID string, close func(), err error) {
	if err := validateWSURL(cfg.WSURL); err != nil {
		return "", nil, err
	}
	parsed, err := url.Parse(cfg.WSURL)
	if err != nil {
		return "", nil, errors.New("rtc: invalid wsUrl")
	}
	authToken := strings.TrimSpace(cfg.AuthToken)
	if authToken != "" {
		if !plainLine(authToken, MaxURLBytes) {
			return "", nil, errors.New("rtc: invalid signaling auth token")
		}
		if !strings.EqualFold(parsed.Scheme, "wss") {
			return "", nil, errors.New("rtc: authenticated signaling requires wss://")
		}
	}

	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", nil, err
	}
	id := "rtc-" + hex.EncodeToString(token[:])

	signalRegistry.mu.Lock()
	if len(signalRegistry.sessions) >= MaxActiveSignalingSessions {
		signalRegistry.mu.Unlock()
		return "", nil, errors.New("rtc: too many active signaling sessions")
	}
	entry := &signalSessionEntry{
		wsURL:     cfg.WSURL,
		authToken: authToken,
		state:     "idle",
	}
	signalRegistry.sessions[id] = entry
	signalRegistry.mu.Unlock()

	var once sync.Once
	closeFn := func() {
		once.Do(func() {
			signalRegistry.mu.Lock()
			existing, ok := signalRegistry.sessions[id]
			if ok && existing == entry {
				delete(signalRegistry.sessions, id)
			}
			signalRegistry.mu.Unlock()
			entry.stop()
		})
	}
	return id, closeFn, nil
}

// Connect opens (or reconnects) the Go-owned WebSocket for session.
func Connect(session string) string {
	entry, errMsg := lookupSignalingSession(session)
	if entry == nil {
		return encodeSignalResult(signalResult{OK: false, Error: errMsg})
	}
	entry.start()
	return encodeSignalResult(signalResult{OK: true, State: "connecting"})
}

// Send queues one UTF-8 signaling text frame (at most MaxSignalingMessageBytes)
// for delivery on session's Go-owned WebSocket.
func Send(session, msg string) string {
	entry, errMsg := lookupSignalingSession(session)
	if entry == nil {
		return encodeSignalResult(signalResult{OK: false, Error: errMsg})
	}
	if msg == "" || len(msg) > MaxSignalingMessageBytes || !utf8.ValidString(msg) {
		return encodeSignalResult(signalResult{OK: false, Error: "invalid signaling message"})
	}
	entry.mu.Lock()
	ch := entry.outbound
	st := entry.state
	entry.mu.Unlock()
	if ch == nil || st == "idle" || st == "closed" {
		return encodeSignalResult(signalResult{OK: false, Error: "signaling not connected"})
	}
	select {
	case ch <- msg:
		return encodeSignalResult(signalResult{OK: true})
	default:
		return encodeSignalResult(signalResult{OK: false, Error: "signaling outbound queue full"})
	}
}

// Poll drains queued inbound signaling messages and reports the current state
// for session without blocking.
func Poll(session string) string {
	entry, errMsg := lookupSignalingSession(session)
	if entry == nil {
		return encodeSignalResult(signalResult{OK: false, Error: errMsg})
	}
	entry.mu.Lock()
	msgs := entry.inbound
	entry.inbound = nil
	res := signalResult{
		OK:        true,
		State:     entry.state,
		Messages:  msgs,
		CloseCode: entry.lastCloseCode,
		Error:     entry.lastError,
	}
	entry.mu.Unlock()
	return encodeSignalResult(res)
}

// Close closes any active signaling connection and stops reconnect attempts for
// session without unregistering the session token.
func Close(session string) {
	closeSignalingSession(session)
}

func closeSignalingSession(session string) bool {
	entry, _ := lookupSignalingSession(session)
	if entry == nil {
		return false
	}
	entry.stop()
	return true
}

func lookupSignalingSession(session string) (*signalSessionEntry, string) {
	if !validSignalingSession(session) {
		return nil, "invalid signaling session"
	}
	signalRegistry.mu.Lock()
	entry, ok := signalRegistry.sessions[session]
	signalRegistry.mu.Unlock()
	if !ok {
		return nil, "unknown signaling session"
	}
	return entry, ""
}

func (e *signalSessionEntry) start() {
	e.mu.Lock()
	prevCancel := e.cancel
	prevConn := e.conn
	e.gen++
	gen := e.gen
	ctx, cancel := context.WithCancel(context.Background())
	outbound := make(chan string, MaxSignalingQueue)
	e.cancel = cancel
	e.conn = nil
	e.outbound = outbound
	e.inbound = nil
	e.state = "connecting"
	e.lastCloseCode = 0
	e.lastError = ""
	e.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevConn != nil {
		prevConn.CloseWithCode(1000, "reconnect")
	}

	go e.runLoop(ctx, gen, outbound)
}

func (e *signalSessionEntry) stop() {
	e.mu.Lock()
	prevCancel := e.cancel
	prevConn := e.conn
	e.gen++
	e.cancel = nil
	e.conn = nil
	e.outbound = nil
	e.inbound = nil
	e.state = "closed"
	e.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevConn != nil {
		prevConn.CloseWithCode(1000, "hangup")
	}
}

func isTerminalCloseCode(code int) bool {
	switch code {
	case 1000, 4003, 4401, 4403, 4404, 4409, 4410:
		return true
	default:
		return false
	}
}

// closedNotice says why the room closed the connection for good. Rooms close
// with 1000 both when a call ends and when the person joins somewhere else.
func closedNotice(code int) string {
	switch code {
	case 1000:
		return "You are no longer in this call"
	case 4404, 4410:
		return "This call has ended"
	case 4409:
		return "This call is full"
	case 4401:
		return "Sign in again to join this call"
	case 4003, 4403:
		return "You cannot join this call"
	}
	return fmt.Sprintf("Signaling refused (code %d)", code)
}

func handshakeTerminalCode(err error) (int, bool) {
	var hsErr *wsclient.HandshakeError
	if !errors.As(err, &hsErr) {
		return 0, false
	}
	switch hsErr.StatusCode {
	case 401:
		return 4401, true
	case 403:
		return 4403, true
	case 404:
		return 4404, true
	case 409:
		return 4409, true
	case 410:
		return 4410, true
	default:
		return 0, false
	}
}

func (e *signalSessionEntry) runLoop(ctx context.Context, gen uint64, outbound <-chan string) {
	retries := 0

	for {
		if ctx.Err() != nil {
			return
		}
		conn, err := wsclient.Dial(ctx, e.wsURL, e.authToken, MaxSignalingMessageBytes)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if code, terminal := handshakeTerminalCode(err); terminal {
				e.setClosed(gen, code, closedNotice(code))
				return
			}
			retries++
			if retries > MaxSignalingRetries {
				e.setClosed(gen, 1006, "Signaling disconnected · reconnect limit reached")
				return
			}
			e.setReconnecting(gen, 1006, "Signaling disconnected · retrying…")
			if !waitBackoff(ctx, retries-1) {
				return
			}
			continue
		}

		e.mu.Lock()
		if e.gen != gen || ctx.Err() != nil {
			e.mu.Unlock()
			conn.CloseWithCode(1000, "closed")
			return
		}
		e.conn = conn
		e.state = "open"
		e.lastCloseCode = 0
		e.mu.Unlock()

		// Start writer goroutine for this connection.
		connDone := make(chan struct{})
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			for {
				select {
				case <-ctx.Done():
					conn.CloseWithCode(1000, "hangup")
					return
				case <-connDone:
					return
				case msg := <-outbound:
					if err := conn.WriteText(msg); err != nil {
						conn.CloseImmediate()
						return
					}
				}
			}
		}()

		var closeCode int
		for {
			msg, code, readErr := conn.ReadText()
			if readErr != nil {
				closeCode = code
				break
			}
			// Reset retry counter ONLY after receiving a valid server message.
			if json.Valid([]byte(msg)) {
				retries = 0
			}
			e.enqueueInbound(gen, msg)
		}

		close(connDone)
		conn.CloseWithCode(1000, "")
		<-writerDone

		e.mu.Lock()
		if e.conn == conn {
			e.conn = nil
		}
		stale := e.gen != gen
		e.mu.Unlock()

		if stale || ctx.Err() != nil {
			return
		}
		if closeCode == 0 {
			closeCode = 1006
		}
		if isTerminalCloseCode(closeCode) {
			e.setClosed(gen, closeCode, closedNotice(closeCode))
			return
		}
		retries++
		if retries > MaxSignalingRetries {
			e.setClosed(gen, closeCode, "Signaling disconnected · reconnect limit reached")
			return
		}
		e.setReconnecting(gen, closeCode, fmt.Sprintf("Signaling disconnected (code %d) · retrying…", closeCode))
		if !waitBackoff(ctx, retries-1) {
			return
		}
	}
}

func (e *signalSessionEntry) enqueueInbound(gen uint64, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gen != gen {
		return
	}
	if len(e.inbound) >= MaxSignalingQueue {
		// Drop oldest frame to keep inbound buffer strictly bounded.
		copy(e.inbound, e.inbound[1:])
		e.inbound[len(e.inbound)-1] = msg
		return
	}
	e.inbound = append(e.inbound, msg)
}

func (e *signalSessionEntry) setReconnecting(gen uint64, code int, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gen != gen {
		return
	}
	e.state = "reconnecting"
	e.lastCloseCode = code
	e.lastError = sanitizeSignalError(msg)
}

func (e *signalSessionEntry) setClosed(gen uint64, code int, msg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gen != gen {
		return
	}
	e.state = "closed"
	e.lastCloseCode = code
	e.lastError = sanitizeSignalError(msg)
}

func backoffDelay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if attempt > 6 {
		attempt = 6
	}
	delay := getReconnectBaseDelay() << uint(attempt)
	if maxDelay := 8 * time.Second; delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

func waitBackoff(ctx context.Context, attempt int) bool {
	timer := time.NewTimer(backoffDelay(attempt))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func encodeSignalResult(res signalResult) string {
	if !res.OK {
		res.Error = sanitizeSignalError(res.Error)
	}
	data, err := json.Marshal(res)
	if err != nil {
		return `{"ok":false,"error":"signaling error"}`
	}
	return string(data)
}

func sanitizeSignalError(raw string) string {
	if raw == "" {
		return "signaling error"
	}
	var b strings.Builder
	b.Grow(min(len(raw), MaxErrorBytes))
	for _, r := range raw {
		if r == utf8.RuneError && !utf8.ValidString(raw) {
			continue
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		rl := utf8.RuneLen(r)
		if rl <= 0 || b.Len()+rl > MaxErrorBytes {
			break
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "signaling error"
	}
	return out
}
