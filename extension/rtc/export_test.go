package rtc

import (
	"context"
	"crypto/tls"
	"time"
)

// SetTestTLSConfig overrides the TLS configuration used by wss:// signaling
// dials in tests and returns a restore function.
func SetTestTLSConfig(fn func() *tls.Config) func() {
	testHooksMu.Lock()
	prev := testTLSConfigHook
	testTLSConfigHook = fn
	testHooksMu.Unlock()
	return func() {
		testHooksMu.Lock()
		testTLSConfigHook = prev
		testHooksMu.Unlock()
	}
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

// TestWSClient wraps wsConn for RFC 6455 framing tests in rtc_test.
type TestWSClient struct {
	c *wsConn
}

// DialTestWS opens a raw WebSocket client connection using dialWS.
func DialTestWS(ctx context.Context, rawURL, authToken string, maxFrameBytes int) (*TestWSClient, error) {
	c, err := dialWS(ctx, rawURL, authToken, maxFrameBytes)
	if err != nil {
		return nil, err
	}
	return &TestWSClient{c: c}, nil
}

// ReadTextMessage reads one text message from the test WebSocket connection.
func (w *TestWSClient) ReadTextMessage() (string, int, error) {
	return w.c.readTextMessage()
}

// WriteText writes one text frame to the test WebSocket connection.
func (w *TestWSClient) WriteText(text string) error {
	return w.c.writeText(text)
}

// CloseWithCode closes the test WebSocket connection with an RFC 6455 close code.
func (w *TestWSClient) CloseWithCode(code uint16, reason string) {
	w.c.closeWithCode(code, reason)
}

// CloseImmediate closes the underlying connection without sending a close frame.
func (w *TestWSClient) CloseImmediate() {
	w.c.closeImmediate()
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
