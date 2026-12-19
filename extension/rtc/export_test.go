package rtc

import (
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
