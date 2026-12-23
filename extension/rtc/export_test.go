package rtc

import (
	"context"
	"crypto/tls"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
)

// SetTestTLSConfig overrides the TLS configuration used by wss:// signaling
// dials in tests and returns a restore function.
func SetTestTLSConfig(fn func() *tls.Config) func() {
	return wsclient.SetTestTLSConfig(fn)
}

// SetTestReconnectDelay overrides the signaling reconnect base delay in tests
// and returns a restore function.
func SetTestReconnectDelay(d time.Duration) func() {
	testHooksMu.Lock()
	prev := signalReconnectBaseDelay
	signalReconnectBaseDelay = d
	testHooksMu.Unlock()
	return func() {
		testHooksMu.Lock()
		signalReconnectBaseDelay = prev
		testHooksMu.Unlock()
	}
}

// BackoffDelay exposes backoffDelay for unit tests.
func BackoffDelay(attempt int) time.Duration {
	return backoffDelay(attempt)
}

// TestWSClient wraps wsclient.Conn for RFC 6455 framing tests in rtc_test.
type TestWSClient struct {
	c *wsclient.Conn
}

// DialTestWS opens a raw WebSocket client connection using wsclient.Dial.
func DialTestWS(ctx context.Context, rawURL, authToken string, maxFrameBytes int) (*TestWSClient, error) {
	c, err := wsclient.Dial(ctx, rawURL, authToken, maxFrameBytes)
	if err != nil {
		return nil, err
	}
	return &TestWSClient{c: c}, nil
}

// ReadTextMessage reads one text message from the test WebSocket connection.
func (w *TestWSClient) ReadTextMessage() (string, int, error) {
	return w.c.ReadText()
}

// WriteText writes one text frame to the test WebSocket connection.
func (w *TestWSClient) WriteText(text string) error {
	return w.c.WriteText(text)
}

// CloseWithCode closes the test WebSocket connection with an RFC 6455 close code.
func (w *TestWSClient) CloseWithCode(code uint16, reason string) {
	w.c.CloseWithCode(code, reason)
}

// CloseImmediate closes the underlying connection without sending a close frame.
func (w *TestWSClient) CloseImmediate() {
	w.c.CloseImmediate()
}

// EnqueueInboundAtGenDeltaForTest invokes enqueueInbound with the session's
// current generation adjusted by genDelta (e.g. -1 for a stale generation).
func EnqueueInboundAtGenDeltaForTest(session string, genDelta int64, msg string) bool {
	entry, _ := lookupSignalingSession(session)
	if entry == nil {
		return false
	}
	entry.mu.Lock()
	targetGen := uint64(int64(entry.gen) + genDelta)
	entry.mu.Unlock()
	entry.enqueueInbound(targetGen, msg)
	return true
}
