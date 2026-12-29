package rtc

import (
	"context"
	"crypto/tls"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/actionorigin"
	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func SetTestTLSConfig(fn func() *tls.Config) func() { return wsclient.SetTestTLSConfig(fn) }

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

func BackoffDelay(attempt int) time.Duration { return backoffDelay(attempt) }

type TestWSClient struct {
	c *wsclient.Conn
}

func DialTestWS(ctx context.Context, rawURL, authToken string, maxFrameBytes int) (*TestWSClient, error) {
	c, err := wsclient.Dial(ctx, rawURL, authToken, maxFrameBytes)
	if err != nil {
		return nil, err
	}
	return &TestWSClient{c: c}, nil
}

func (w *TestWSClient) ReadTextMessage() (string, int, error) { return w.c.ReadText() }

func (w *TestWSClient) WriteText(text string) error { return w.c.WriteText(text) }

func (w *TestWSClient) CloseWithCode(code uint16, reason string) { w.c.CloseWithCode(code, reason) }

func (w *TestWSClient) CloseImmediate() { w.c.CloseImmediate() }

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

func TestJoinToken(t *testing.T) {
	now := time.Now()
	token := "tap." + newJoinToken("tap.call-1", now)
	mustErrIf(t, token == "tap."+newJoinToken("tap.call-1", now), "two taps got the same token")
	for name, c := range map[string]struct {
		token, id string
		at        time.Time
		want      bool
	}{
		"fresh":        {token, "call-1", now.Add(time.Minute), true},
		"another call": {token, "call-2", now, false},
		"too old":      {token, "call-1", now.Add(joinTokenLife), false},
		"changed":      {"A" + token[1:], "call-1", now, token[0] == 'A'},
		"made up":      {"yes", "call-1", now, false},
		"none":         {"", "call-1", now, false},
	} {
		if got := joinTokenValid(c.token, c.id, c.at); got != c.want {
			t.Errorf("%s: valid = %v", name, got)
		}
	}
}

func TestJoinTokenFromBeforeARestart(t *testing.T) {
	mustErrIf(t, NewJoinToken("call-1") != "", "joined outside an action")
	end := actionorigin.Begin("start")
	token := NewJoinToken("call-1")
	other := actionorigin.Begin("unrelated")
	ambiguous := NewJoinToken("call-1")
	other()
	end()
	mustErrIf(t, ambiguous != "" || !strings.HasPrefix(token, "start."), "ambiguous or missing origin")
	mustErrIf(t, joinTokenValid("other."+strings.TrimPrefix(token, "start."), "call-1", time.Now()), "accepted replaced action")
	payload := func(id string) string {
		t.Helper()
		block, err := Block("stage", Session{ID: id, State: StateActive, JoinToken: token}, nil)
		mustErr(t, err)
		return block.Payload
	}
	mustErrIf(t, !strings.Contains(payload("call-1"), token), "left out a token the person just got")
	mustErrIf(t, strings.Contains(payload("call-2"), "joinToken"), "passed on the token of another call")
	old := joinKey
	defer func() { joinKey = old }()
	joinKey[0]++
	mustErrIf(t, strings.Contains(payload("call-1"), "joinToken"), "passed on a token from another process")
}
