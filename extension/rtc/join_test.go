package rtc

import (
	"strings"
	"testing"
	"time"
)

func TestJoinToken(t *testing.T) {
	now := time.Now()
	token := newJoinToken("call-1", now)
	if token == newJoinToken("call-1", now) {
		t.Fatal("two taps got the same token")
	}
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
	token := NewJoinToken("call-1")
	payload := func(id string) string {
		t.Helper()
		block, err := Block("stage", Session{ID: id, State: StateActive, JoinToken: token}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return block.Payload
	}
	if !strings.Contains(payload("call-1"), token) {
		t.Fatal("left out a token the person just got")
	}
	if strings.Contains(payload("call-2"), "joinToken") {
		t.Fatal("passed on the token of another call")
	}
	old := joinKey
	defer func() { joinKey = old }()
	joinKey[0]++
	if strings.Contains(payload("call-1"), "joinToken") {
		t.Fatal("passed on a token from another process")
	}
}
