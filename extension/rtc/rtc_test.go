package rtc_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc/rtcbind"
)

func TestContract(t *testing.T) {
	definition := rtc.Definition()
	extensiontest.Check(t, definition)
	if problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint: %v", problems)
	}
	manifest := definition.Manifest
	if manifest.Name != rtc.Name || manifest.Kind != extension.ComponentKind || manifest.API != extension.APIVersion {
		t.Fatalf("manifest = %+v", manifest)
	}
	if !manifest.HasIOS() || manifest.Android == nil || !manifest.HasWebView() {
		t.Fatal("expected iOS, Android and WebView adapters")
	}
	if !slices.Equal(manifest.IOS.Bind, []string{"rtcbind"}) {
		t.Fatalf("ios bind = %v", manifest.IOS.Bind)
	}
	if !slices.Equal(manifest.Android.Bind, []string{"rtcbind"}) {
		t.Fatalf("android bind = %v", manifest.Android.Bind)
	}
	for _, key := range []string{"NSMicrophoneUsageDescription", "NSCameraUsageDescription"} {
		if manifest.IOS.UsageDescriptions[key] == "" {
			t.Fatalf("ios usageDescriptions missing %s", key)
		}
	}
	for _, perm := range []string{
		"android.permission.RECORD_AUDIO",
		"android.permission.CAMERA",
		"android.permission.MODIFY_AUDIO_SETTINGS",
		"android.permission.INTERNET",
	} {
		if !slices.Contains(manifest.Android.Permissions, perm) {
			t.Fatalf("android permissions %v missing %s", manifest.Android.Permissions, perm)
		}
	}
	for _, src := range []string{"RTCCore.java", "GofastrRTC.java"} {
		if !slices.Contains(manifest.Android.Sources, src) {
			t.Fatalf("android sources %v missing %s", manifest.Android.Sources, src)
		}
	}
}

func TestBuildSignalWSURL(t *testing.T) {
	cases := []struct {
		name       string
		serverURL  string
		signalPath string
		want       string
	}{
		{
			name:       "https to wss with default path",
			serverURL:  "https://rtc.example.com",
			signalPath: "",
			want:       "wss://rtc.example.com/rtc/signal",
		},
		{
			name:       "https with room query",
			serverURL:  "https://rtc.example.com/app/",
			signalPath: "/rtc/signal?room=call-42",
			want:       "wss://rtc.example.com/rtc/signal?room=call-42",
		},
		{
			name:       "strips fragment from signalPath",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?room=call-42#frag",
			want:       "wss://rtc.example.com/rtc/signal?room=call-42",
		},
		{
			name:       "strips fragment from serverURL",
			serverURL:  "https://rtc.example.com#ignore",
			signalPath: "/rtc/signal",
			want:       "wss://rtc.example.com/rtc/signal",
		},
		{
			name:       "http loopback to ws",
			serverURL:  "http://127.0.0.1:8080",
			signalPath: "/rtc/signal?room=huddle-1",
			want:       "ws://127.0.0.1:8080/rtc/signal?room=huddle-1",
		},
		{
			name:       "ipv6 loopback",
			serverURL:  "http://[::1]:9000",
			signalPath: "/rtc/signal",
			want:       "ws://[::1]:9000/rtc/signal",
		},
		{
			name:       "wss preserved",
			serverURL:  "wss://rtc.example.com:8443",
			signalPath: "/rtc/signal?room=r1",
			want:       "wss://rtc.example.com:8443/rtc/signal?room=r1",
		},
		{
			name:       "ws loopback preserved",
			serverURL:  "ws://localhost:8080",
			signalPath: "/rtc/signal?room=r1",
			want:       "ws://localhost:8080/rtc/signal?room=r1",
		},
		{
			name:       "non-loopback http rejected",
			serverURL:  "http://rtc.example.com",
			signalPath: "/rtc/signal?room=r1",
			want:       "",
		},
		{
			name:       "non-loopback ws rejected",
			serverURL:  "ws://rtc.example.com:8080",
			signalPath: "/rtc/signal?room=r1",
			want:       "",
		},
		{
			name:       "spoofed loopback http rejected",
			serverURL:  "http://localhost.evil.com",
			signalPath: "/rtc/signal?room=r1",
			want:       "",
		},
		{
			name:      "empty serverURL rejected",
			serverURL: "",
			want:      "",
		},
		{
			name:      "userinfo rejected",
			serverURL: "https://user:pass@rtc.example.com",
			want:      "",
		},
		{
			name:      "ftp scheme rejected",
			serverURL: "ftp://rtc.example.com",
			want:      "",
		},
		{
			name:      "file scheme rejected",
			serverURL: "file:///etc/passwd",
			want:      "",
		},
		{
			name:      "javascript scheme rejected",
			serverURL: "javascript:alert(1)",
			want:      "",
		},
		{
			name:      "empty hostname rejected",
			serverURL: "https:///rtc/signal",
			want:      "",
		},
		{
			name:      "port-only empty hostname rejected",
			serverURL: "https://:443",
			want:      "",
		},
		{
			name:      "zero port rejected",
			serverURL: "https://rtc.example.com:0",
			want:      "",
		},
		{
			name:      "port > 65535 rejected",
			serverURL: "https://rtc.example.com:99999",
			want:      "",
		},
		{
			name:      "whitespace in serverURL rejected",
			serverURL: "https://rtc.example.com /path",
			want:      "",
		},
		{
			name:      "control char in serverURL rejected",
			serverURL: "https://rtc.example.com/\x00",
			want:      "",
		},
		{
			name:      "invalid utf8 in serverURL rejected",
			serverURL: "https://rtc.example.com/" + string([]byte{0xff, 0xfe}),
			want:      "",
		},
		{
			name:      "backslash in serverURL rejected",
			serverURL: `https://evil.com\@localhost`,
			want:      "",
		},
		{
			name:       "whitespace in signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/sig nal",
			want:       "",
		},
		{
			name:       "control char in signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal\r\n",
			want:       "",
		},
		{
			name:       "backslash in signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: `/rtc\signal`,
			want:       "",
		},
		{
			name:       "invalid utf8 in signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/" + string([]byte{0xff}),
			want:       "",
		},
		{
			name:       "oversized serverURL rejected",
			serverURL:  "https://rtc.example.com/" + strings.Repeat("a", rtc.MaxURLBytes),
			signalPath: "/rtc/signal",
			want:       "",
		},
		{
			name:       "oversized signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/" + strings.Repeat("a", rtc.MaxURLBytes),
			want:       "",
		},
		{
			name:       "absolute signalPath host hijack rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "https://evil.example.com/steal",
			want:       "",
		},
		{
			name:       "scheme-relative signalPath hijack rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "//evil.example.com/steal",
			want:       "",
		},
		{
			name:       "credential query token in signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?room=r1&token=secret",
			want:       "",
		},
		{
			name:       "credential query access_token in signalPath rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?access_token=secret",
			want:       "",
		},
		{
			name:       "credential query auth in serverURL rejected",
			serverURL:  "https://rtc.example.com?auth=secret",
			signalPath: "/rtc/signal",
			want:       "",
		},
		{
			name:       "credential query key rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?KEY=abc",
			want:       "",
		},
		{
			name:       "credential query secret rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?secret=abc",
			want:       "",
		},
		{
			name:       "credential query password rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?password=abc",
			want:       "",
		},
		{
			name:       "credential query jwt rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?jwt=abc",
			want:       "",
		},
		{
			name:       "credential query session rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?session=abc",
			want:       "",
		},
		{
			name:       "credential query bearer rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?bearer=abc",
			want:       "",
		},
		{
			name:       "semicolon query separator rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?room=r1;token=abc",
			want:       "",
		},
		{
			name:       "semicolon credential query foo=1;token=secret rejected",
			serverURL:  "https://example.com",
			signalPath: "/rtc/signal?foo=1;token=secret",
			want:       "",
		},
		{
			name:       "credential query auth_token rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?auth_token=abc",
			want:       "",
		},
		{
			name:       "credential query apikey rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?apikey=abc",
			want:       "",
		},
		{
			name:       "credential query api_key rejected",
			serverURL:  "https://rtc.example.com",
			signalPath: "/rtc/signal?api_key=abc",
			want:       "",
		},
		{
			name:       "clean multi-param non-credential query accepted",
			serverURL:  "https://example.com",
			signalPath: "/rtc/signal?room=call-1&region=us",
			want:       "wss://example.com/rtc/signal?room=call-1&region=us",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rtc.BuildSignalWSURL(tc.serverURL, tc.signalPath)
			if got != tc.want {
				t.Fatalf("BuildSignalWSURL(%q, %q) = %q, want %q", tc.serverURL, tc.signalPath, got, tc.want)
			}
		})
	}
}

func TestBlockRoundTripAndDestinations(t *testing.T) {
	wsURL := rtc.BuildSignalWSURL("https://rtc.example.com", "/rtc/signal?room=huddle-7")
	sigSession, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{
		WSURL:     wsURL,
		AuthToken: "secret-bearer-token",
	})
	if err != nil {
		t.Fatalf("RegisterSignaling: %v", err)
	}
	defer closeSig()

	session := rtc.Session{
		ID:               "call-7",
		Room:             "huddle-7",
		Title:            "Design Review",
		Mode:             rtc.ModeHuddle,
		Kind:             rtc.KindVideo,
		State:            rtc.StateActive,
		StartedAt:        1730000000,
		AnsweredAt:       1730000005,
		ViewerID:         "u-1",
		ViewerName:       "Alex Rivera",
		CanEndAll:        true,
		ConnectionLabel:  "Live",
		ServerURL:        "https://rtc.example.com",
		WSURL:            wsURL,
		SignalingSession: sigSession,
		StartVideo:       true,
		LeaveEvent:       "leave_call",
		EndAllEvent:      "end_all_call",
		Participants: []rtc.Participant{
			{ID: "u-1", Name: "Alex Rivera", JoinedAt: 1730000000},
			{ID: "u-2", Name: "Sam Chen", JoinedAt: 1730000004},
		},
	}
	destinations := map[string]string{
		"leave_call":   "/calls/7/leave",
		"end_all_call": "/calls/7/end",
	}

	component, err := rtc.Block("call_stage", session, destinations)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	for _, forbidden := range []string{"secret-bearer-token", "authToken", "signalUrl", "leaveActionId", "endAllActionId"} {
		if strings.Contains(component.Payload, forbidden) {
			t.Fatalf("payload leaked forbidden token/key %q: %s", forbidden, component.Payload)
		}
	}

	registry, err := extension.New(rtc.Definition())
	if err != nil {
		t.Fatalf("extension.New: %v", err)
	}
	if err := registry.ValidateComponent(component); err != nil {
		t.Fatalf("ValidateComponent: %v", err)
	}

	var decoded rtc.Session
	if err := extension.DecodeComponent(component.Payload, &decoded); err != nil {
		t.Fatalf("DecodeComponent: %v", err)
	}
	if !reflect.DeepEqual(decoded, session) {
		t.Fatalf("round trip changed session\nwant %#v\ngot  %#v", session, decoded)
	}
	if !reflect.DeepEqual(component.Destinations, destinations) {
		t.Fatalf("destinations = %v", component.Destinations)
	}

	// Unknown JSON fields (including removed legacy fields) must be rejected.
	for _, extra := range []string{
		`,"injected":true`,
		`,"signalUrl":"/rtc/signal"`,
		`,"leaveActionId":"a"`,
		`,"endAllActionId":"b"`,
		`,"authToken":"tok"`,
	} {
		unknown := component
		unknown.Payload = strings.Replace(component.Payload, `"id":"call-7"`, `"id":"call-7"`+extra, 1)
		if err := registry.ValidateComponent(unknown); err == nil {
			t.Fatalf("unknown payload field %s accepted", extra)
		}
	}

	// Invalid component IDs must be rejected by BOTH Block and ValidateComponent.
	for _, badID := range []string{"", ".", "..", "../bad", "bad id", strings.Repeat("a", 129)} {
		if _, err := rtc.Block(badID, session, destinations); err == nil {
			t.Fatalf("Block accepted invalid component id %q", badID)
		}
		badComp := component
		badComp.ID = badID
		if err := rtc.Definition().ValidateComponent(badComp); err == nil {
			t.Fatalf("ValidateComponent accepted invalid component id %q", badID)
		}
	}

	// Invalid Session inside Block and ValidateComponent must fail.
	badSession := session
	badSession.ID = "../bad"
	if _, err := rtc.Block("call_stage", badSession, destinations); err == nil {
		t.Fatal("Block accepted invalid session")
	}
	badPayloadComp := component
	badPayloadComp.Payload = `{"id":"../bad"}`
	if err := rtc.Definition().ValidateComponent(badPayloadComp); err == nil {
		t.Fatal("ValidateComponent accepted invalid session payload")
	}

	// Missing destination for LeaveEvent / EndAllEvent, extra keys, bad key, empty route, route length cap.
	if _, err := rtc.Block("call_stage", session, map[string]string{"end_all_call": "/calls/7/end"}); err == nil {
		t.Fatal("Block accepted missing leaveEvent destination")
	}
	missingLeave := component
	missingLeave.Destinations = map[string]string{"end_all_call": "/calls/7/end"}
	if err := registry.ValidateComponent(missingLeave); err == nil {
		t.Fatal("missing leaveEvent destination accepted")
	}

	missingEndAll := component
	missingEndAll.Destinations = map[string]string{"leave_call": "/calls/7/leave"}
	if err := registry.ValidateComponent(missingEndAll); err == nil {
		t.Fatal("missing endAllEvent destination accepted")
	}

	extraDest := component
	extraDest.Destinations = map[string]string{
		"leave_call":   "/calls/7/leave",
		"end_all_call": "/calls/7/end",
		"extra":        "/other",
	}
	if err := registry.ValidateComponent(extraDest); err == nil {
		t.Fatal("extra destination accepted")
	}

	badKeyDest := component
	badKeyDest.Destinations = map[string]string{
		"leave_call":   "/calls/7/leave",
		"end_all_call": "/calls/7/end",
		"../bad":       "/x",
	}
	if err := registry.ValidateComponent(badKeyDest); err == nil {
		t.Fatal("unsafe destination key accepted")
	}

	emptyRoute := component
	emptyRoute.Destinations = map[string]string{
		"leave_call":   "",
		"end_all_call": "/calls/7/end",
	}
	if err := registry.ValidateComponent(emptyRoute); err == nil {
		t.Fatal("empty destination route accepted")
	}

	exactRoute := "/" + strings.Repeat("a", rtc.MaxDestinationRoute-1)
	if _, err := rtc.Block("call_stage", session, map[string]string{
		"leave_call":   exactRoute,
		"end_all_call": "/calls/7/end",
	}); err != nil {
		t.Fatalf("exact max destination route rejected: %v", err)
	}
	if _, err := rtc.Block("call_stage", session, map[string]string{
		"leave_call":   exactRoute + "x",
		"end_all_call": "/calls/7/end",
	}); err == nil {
		t.Fatal("oversized destination route accepted")
	}

	// Foreign component name must be rejected.
	renamed := component
	renamed.Name = "gofastr.other/v1"
	if err := rtc.Definition().ValidateComponent(renamed); err == nil {
		t.Fatal("foreign component name accepted")
	}

	// Minimal offline session with nil destinations succeeds.
	minimal := rtc.Session{ID: "offline-1", OfflineMode: true}
	if _, err := rtc.Block("stage", minimal, nil); err != nil {
		t.Fatalf("minimal Block: %v", err)
	}
}

func TestBlockWithActionsValidationAndBackwardsCompatibility(t *testing.T) {
	session := rtc.Session{
		ID:          "call-act",
		Room:        "room-act",
		Title:       "Action Call",
		Mode:        rtc.ModeHuddle,
		Kind:        rtc.KindAudio,
		State:       rtc.StateActive,
		LeaveEvent:  "leave_call",
		EndAllEvent: "end_all_call",
	}
	registry, err := extension.New(rtc.Definition())
	if err != nil {
		t.Fatalf("extension.New: %v", err)
	}

	// Both events bound in actions (no destinations).
	actions := map[string]string{
		"leave_call":   "leave_action",
		"end_all_call": "end_all_action",
	}
	comp, err := rtc.BlockWithActions("call_stage", session, nil, actions)
	if err != nil {
		t.Fatalf("BlockWithActions(actions only): %v", err)
	}
	if err := registry.ValidateComponent(comp); err != nil {
		t.Fatalf("ValidateComponent(actions only): %v", err)
	}
	if comp.Destinations != nil || !reflect.DeepEqual(comp.Actions, actions) {
		t.Fatalf("unexpected bindings: dests=%v actions=%v", comp.Destinations, comp.Actions)
	}
	// Mutating caller map must not mutate component.
	actions["leave_call"] = "mutated"
	if comp.Actions["leave_call"] != "leave_action" {
		t.Fatal("BlockWithActions did not clone actions map")
	}

	// Mixed binding: LeaveEvent in actions, EndAllEvent in destinations.
	mixed, err := rtc.BlockWithActions("call_stage", session,
		map[string]string{"end_all_call": "/calls/end"},
		map[string]string{"leave_call": "leave_action"},
	)
	if err != nil {
		t.Fatalf("BlockWithActions(mixed): %v", err)
	}
	if err := registry.ValidateComponent(mixed); err != nil {
		t.Fatalf("ValidateComponent(mixed): %v", err)
	}

	// Existing Block signature keeps Actions nil.
	legacy, err := rtc.Block("call_stage", session, map[string]string{
		"leave_call":   "/calls/leave",
		"end_all_call": "/calls/end",
	})
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if legacy.Actions != nil {
		t.Fatalf("Block unexpectedly populated Actions: %v", legacy.Actions)
	}

	// Reject overlap, missing event, extra action key, unsafe key/value.
	badCases := []struct {
		name         string
		destinations map[string]string
		actions      map[string]string
	}{
		{
			name:         "leave bound in both",
			destinations: map[string]string{"leave_call": "/calls/leave", "end_all_call": "/calls/end"},
			actions:      map[string]string{"leave_call": "leave_action"},
		},
		{
			name:         "endAll bound in both",
			destinations: map[string]string{"end_all_call": "/calls/end"},
			actions:      map[string]string{"leave_call": "leave_action", "end_all_call": "end_action"},
		},
		{
			name:    "missing endAll",
			actions: map[string]string{"leave_call": "leave_action"},
		},
		{
			name:    "missing leave",
			actions: map[string]string{"end_all_call": "end_action"},
		},
		{
			name:    "extra unreferenced action key",
			actions: map[string]string{"leave_call": "leave_action", "end_all_call": "end_action", "extra": "extra_action"},
		},
		{
			name:    "empty action id",
			actions: map[string]string{"leave_call": "", "end_all_call": "end_action"},
		},
		{
			name:    "unsafe action id",
			actions: map[string]string{"leave_call": "../bad", "end_all_call": "end_action"},
		},
		{
			name:    "unsafe action key",
			actions: map[string]string{"leave_call": "leave_action", "end_all_call": "end_action", "../bad": "x"},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := rtc.BlockWithActions("call_stage", session, tc.destinations, tc.actions); err == nil {
				t.Fatalf("BlockWithActions accepted %s", tc.name)
			}
			tampered := comp
			tampered.Destinations = tc.destinations
			tampered.Actions = tc.actions
			if err := registry.ValidateComponent(tampered); err == nil {
				t.Fatalf("ValidateComponent accepted %s", tc.name)
			}
		})
	}
}

func TestValidateComponentSessionPayloads(t *testing.T) {
	validate := rtc.Definition().ValidateComponent
	marshalPayload := func(s rtc.Session) string {
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		return string(data)
	}

	tooMany := make([]rtc.Participant, rtc.MaxParticipants+1)
	for i := range tooMany {
		tooMany[i] = rtc.Participant{ID: fmt.Sprintf("u-%d", i), Name: "Member"}
	}

	cases := map[string]extension.Component{
		"empty session id": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: ""}),
		},
		"traversal session id": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: "../bad"}),
		},
		"remote plaintext wsUrl": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: "call-1", WSURL: "ws://remote.example.com/rtc/signal"}),
		},
		"credential query wsUrl": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: "call-1", WSURL: "wss://example.com/rtc/signal?foo=1;token=secret"}),
		},
		"oversized participants": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: "call-1", Participants: tooMany}),
		},
		"remote plaintext serverUrl": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: "call-1", ServerURL: "http://remote.example.com"}),
		},
		"bad signalingSession": {
			ID:      "call_stage",
			Name:    rtc.Name,
			Payload: marshalPayload(rtc.Session{ID: "call-1", SignalingSession: "bad-session"}),
		},
	}

	for name, comp := range cases {
		t.Run(name, func(t *testing.T) {
			if err := validate(comp); err == nil {
				t.Fatalf("ValidateComponent accepted %s", name)
			}
		})
	}
}

func TestValidationSecurityAndBounds(t *testing.T) {
	base := func() rtc.Session {
		return rtc.Session{
			ID:              "call-1",
			Room:            "room-1",
			Title:           "Standup",
			Mode:            rtc.ModeDirect,
			Kind:            rtc.KindAudio,
			State:           rtc.StateActive,
			ViewerID:        "viewer-1",
			ViewerName:      "Alex",
			ConnectionLabel: "Live",
			ServerURL:       "https://rtc.example.com",
			WSURL:           "wss://rtc.example.com/rtc/signal?room=room-1",
		}
	}

	for name, mutate := range map[string]func(*rtc.Session){
		"empty id":                    func(s *rtc.Session) { s.ID = "" },
		"dot id":                      func(s *rtc.Session) { s.ID = "." },
		"dotdot id":                   func(s *rtc.Session) { s.ID = ".." },
		"unsafe id":                   func(s *rtc.Session) { s.ID = "../escape" },
		"oversized id":                func(s *rtc.Session) { s.ID = strings.Repeat("a", rtc.MaxIDBytes+1) },
		"room control char":           func(s *rtc.Session) { s.Room = "room\n1" },
		"room invalid utf8":           func(s *rtc.Session) { s.Room = string([]byte{0xff, 0xfe}) },
		"room oversized":              func(s *rtc.Session) { s.Room = strings.Repeat("r", rtc.MaxRoomBytes+1) },
		"title control char":          func(s *rtc.Session) { s.Title = "a\x00b" },
		"title invalid utf8":          func(s *rtc.Session) { s.Title = string([]byte{0xff}) },
		"title oversized":             func(s *rtc.Session) { s.Title = strings.Repeat("t", rtc.MaxTitleBytes+1) },
		"viewerId control char":       func(s *rtc.Session) { s.ViewerID = "u\t1" },
		"viewerId invalid utf8":       func(s *rtc.Session) { s.ViewerID = string([]byte{0xff}) },
		"viewerId oversized":          func(s *rtc.Session) { s.ViewerID = strings.Repeat("v", rtc.MaxIDBytes+1) },
		"viewerName control char":     func(s *rtc.Session) { s.ViewerName = "Alex\nR" },
		"viewerName invalid utf8":     func(s *rtc.Session) { s.ViewerName = string([]byte{0xff}) },
		"viewerName oversized":        func(s *rtc.Session) { s.ViewerName = strings.Repeat("n", rtc.MaxNameBytes+1) },
		"connectionLabel control":     func(s *rtc.Session) { s.ConnectionLabel = "Live\r" },
		"connectionLabel utf8":        func(s *rtc.Session) { s.ConnectionLabel = string([]byte{0xff}) },
		"connectionLabel oversized":   func(s *rtc.Session) { s.ConnectionLabel = strings.Repeat("c", rtc.MaxLabelBytes+1) },
		"unsupported mode":            func(s *rtc.Session) { s.Mode = "broadcast" },
		"unsupported kind":            func(s *rtc.Session) { s.Kind = "screenshare" },
		"unsupported state":           func(s *rtc.Session) { s.State = "zombie" },
		"negative startedAt":          func(s *rtc.Session) { s.StartedAt = -1 },
		"negative answeredAt":         func(s *rtc.Session) { s.AnsweredAt = -1 },
		"serverUrl remote http":       func(s *rtc.Session) { s.ServerURL = "http://rtc.example.com" },
		"serverUrl spoofed local":     func(s *rtc.Session) { s.ServerURL = "http://localhost.evil.com" },
		"serverUrl userinfo":          func(s *rtc.Session) { s.ServerURL = "https://user:pass@rtc.example.com" },
		"serverUrl user only":         func(s *rtc.Session) { s.ServerURL = "https://user@rtc.example.com" },
		"serverUrl empty host":        func(s *rtc.Session) { s.ServerURL = "https:///rtc" },
		"serverUrl port only":         func(s *rtc.Session) { s.ServerURL = "https://:443/rtc" },
		"serverUrl port zero":         func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com:0/rtc" },
		"serverUrl invalid port":      func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com:70000" },
		"serverUrl ws scheme":         func(s *rtc.Session) { s.ServerURL = "wss://rtc.example.com" },
		"serverUrl ftp scheme":        func(s *rtc.Session) { s.ServerURL = "ftp://rtc.example.com" },
		"serverUrl javascript":        func(s *rtc.Session) { s.ServerURL = "javascript:alert(1)" },
		"serverUrl file":              func(s *rtc.Session) { s.ServerURL = "file:///etc/passwd" },
		"serverUrl whitespace":        func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com/a b" },
		"serverUrl backslash":         func(s *rtc.Session) { s.ServerURL = `https://evil.com\@localhost` },
		"serverUrl control char":      func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com/\n" },
		"serverUrl invalid utf8":      func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com/" + string([]byte{0xff}) },
		"serverUrl oversized":         func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com/" + strings.Repeat("a", rtc.MaxURLBytes) },
		"serverUrl token param":       func(s *rtc.Session) { s.ServerURL = "https://rtc.example.com/?token=secret" },
		"wsUrl remote ws":             func(s *rtc.Session) { s.WSURL = "ws://rtc.example.com/rtc/signal" },
		"wsUrl spoofed local":         func(s *rtc.Session) { s.WSURL = "ws://localhost.evil.com/rtc/signal" },
		"wsUrl https scheme":          func(s *rtc.Session) { s.WSURL = "https://rtc.example.com/rtc/signal" },
		"wsUrl ftp scheme":            func(s *rtc.Session) { s.WSURL = "ftp://rtc.example.com/rtc/signal" },
		"wsUrl file scheme":           func(s *rtc.Session) { s.WSURL = "file:///etc/passwd" },
		"wsUrl userinfo":              func(s *rtc.Session) { s.WSURL = "wss://user:pass@rtc.example.com/rtc/signal" },
		"wsUrl empty host":            func(s *rtc.Session) { s.WSURL = "wss:///rtc/signal" },
		"wsUrl port only empty host":  func(s *rtc.Session) { s.WSURL = "wss://:443/x" },
		"wsUrl port zero":             func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com:0/x" },
		"wsUrl invalid port":          func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com:99999/rtc/signal" },
		"wsUrl javascript":            func(s *rtc.Session) { s.WSURL = "javascript:alert(1)" },
		"wsUrl whitespace":            func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com/rtc signal" },
		"wsUrl backslash":             func(s *rtc.Session) { s.WSURL = `wss://evil.com\@localhost/rtc/signal` },
		"wsUrl control char":          func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com/rtc\r\n" },
		"wsUrl invalid utf8":          func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com/" + string([]byte{0xff}) },
		"wsUrl oversized":             func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com/" + strings.Repeat("a", rtc.MaxURLBytes) },
		"wsUrl fragment":              func(s *rtc.Session) { s.WSURL = "wss://rtc.example.com/rtc/signal#frag" },
		"wsUrl loopback token param":  func(s *rtc.Session) { s.WSURL = "ws://localhost:8080/rtc/signal?token=secret" },
		"wsUrl wss token param":       func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?token=secret" },
		"wsUrl access_token param":    func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?access_token=secret" },
		"wsUrl auth param":            func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?auth=secret" },
		"wsUrl key param":             func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?key=secret" },
		"wsUrl secret param":          func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?secret=secret" },
		"wsUrl password param":        func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?password=secret" },
		"wsUrl jwt param":             func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?jwt=secret" },
		"wsUrl session param":         func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?session=secret" },
		"wsUrl bearer param":          func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?bearer=secret" },
		"wsUrl auth_token param":      func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?auth_token=secret" },
		"wsUrl apikey param":          func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?apikey=secret" },
		"wsUrl api_key param":         func(s *rtc.Session) { s.WSURL = "wss://a.example/rtc/signal?API_KEY=secret" },
		"wsUrl semicolon cred query":  func(s *rtc.Session) { s.WSURL = "wss://example.com/rtc/signal?foo=1;token=secret" },
		"serverUrl semicolon cred":    func(s *rtc.Session) { s.ServerURL = "https://example.com/rtc?foo=1;api_key=secret" },
		"signalingSession bad prefix": func(s *rtc.Session) { s.SignalingSession = "sig-1234" },
		"signalingSession bare":       func(s *rtc.Session) { s.SignalingSession = "rtc-" },
		"signalingSession unsafe":     func(s *rtc.Session) { s.SignalingSession = "rtc-../bad" },
		"signalingSession oversized":  func(s *rtc.Session) { s.SignalingSession = "rtc-" + strings.Repeat("a", rtc.MaxIDBytes) },
		"unsafe leaveEvent":           func(s *rtc.Session) { s.LeaveEvent = "bad/event" },
		"oversized leaveEvent":        func(s *rtc.Session) { s.LeaveEvent = strings.Repeat("a", rtc.MaxEventKeyBytes+1) },
		"unsafe endAllEvent":          func(s *rtc.Session) { s.EndAllEvent = "bad event" },
		"oversized endAllEvent":       func(s *rtc.Session) { s.EndAllEvent = strings.Repeat("a", rtc.MaxEventKeyBytes+1) },
		"too many participants": func(s *rtc.Session) {
			s.Participants = make([]rtc.Participant, rtc.MaxParticipants+1)
			for i := range s.Participants {
				s.Participants[i] = rtc.Participant{ID: fmt.Sprintf("u-%d", i), Name: "Member"}
			}
		},
		"duplicate participant": func(s *rtc.Session) {
			s.Participants = []rtc.Participant{
				{ID: "u-1", Name: "One"},
				{ID: "u-1", Name: "Two"},
			}
		},
		"unsafe participant id": func(s *rtc.Session) {
			s.Participants = []rtc.Participant{{ID: "../bad", Name: "Bad"}}
		},
		"participant control name": func(s *rtc.Session) {
			s.Participants = []rtc.Participant{{ID: "u-1", Name: "Bad\nName"}}
		},
		"participant negative joinedAt": func(s *rtc.Session) {
			s.Participants = []rtc.Participant{{ID: "u-1", Name: "One", JoinedAt: -5}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := base()
			mutate(&s)
			if err := rtc.Validate(s); err == nil {
				t.Fatalf("expected validation error for %s", name)
			}
		})
	}

	// Loopback URLs, exact bounds, and MaxParticipants must pass.
	for _, pair := range [][2]string{
		{"http://127.0.0.1:8080", "ws://127.0.0.1:8080/rtc/signal?room=r1"},
		{"http://localhost:3000", "ws://localhost:3000/rtc/signal"},
		{"http://[::1]:8080", "ws://[::1]:8080/rtc/signal"},
		{"https://rtc.example.com", "wss://rtc.example.com/rtc/signal?room=r1"},
		{"https://example.com", "wss://example.com/rtc/signal?room=call-1&region=us"},
	} {
		s := base()
		s.ServerURL = pair[0]
		s.WSURL = pair[1]
		if err := rtc.Validate(s); err != nil {
			t.Fatalf("expected valid URLs %v, got %v", pair, err)
		}
	}

	exact := base()
	exact.ID = strings.Repeat("a", rtc.MaxIDBytes)
	exact.Room = strings.Repeat("r", rtc.MaxRoomBytes)
	exact.Title = strings.Repeat("t", rtc.MaxTitleBytes)
	exact.ViewerID = strings.Repeat("v", rtc.MaxIDBytes)
	exact.ViewerName = strings.Repeat("n", rtc.MaxNameBytes)
	exact.ConnectionLabel = strings.Repeat("c", rtc.MaxLabelBytes)
	exact.SignalingSession = "rtc-0123456789abcdef"
	exact.Participants = make([]rtc.Participant, rtc.MaxParticipants)
	for i := range exact.Participants {
		exact.Participants[i] = rtc.Participant{ID: fmt.Sprintf("u-%d", i), Name: fmt.Sprintf("Member %d", i)}
	}
	if err := rtc.Validate(exact); err != nil {
		t.Fatalf("expected exact boundary session to succeed, got %v", err)
	}
}

// ---- Local Stdlib RFC 6455 Test WebSocket Server ----

type testWSConn struct {
	rw *bufio.ReadWriter
	c  io.Closer
}

func upgradeTestWS(w http.ResponseWriter, r *http.Request) (*testWSConn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		http.Error(w, "missing key", http.StatusBadRequest)
		return nil, fmt.Errorf("missing Sec-WebSocket-Key")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, fmt.Errorf("no hijacker")
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &testWSConn{rw: rw, c: conn}, nil
}

func (w *testWSConn) writeFrame(fin bool, opcode byte, payload []byte) error {
	var b0 byte = opcode & 0x0F
	if fin {
		b0 |= 0x80
	}
	hdr := []byte{b0}
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 65535:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, 127)
		hdr = append(hdr, ext[:]...)
	}
	if _, err := w.rw.Write(hdr); err != nil {
		return err
	}
	if _, err := w.rw.Write(payload); err != nil {
		return err
	}
	return w.rw.Flush()
}

func (w *testWSConn) writeClose(code uint16) error {
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], code)
	return w.writeFrame(true, 0x8, p[:])
}

func (w *testWSConn) readMaskedFrame() (byte, []byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(w.rw, hdr[:]); err != nil {
		return 0, nil, err
	}
	op := hdr[0] & 0x0F
	if (hdr[1] & 0x80) == 0 {
		return 0, nil, fmt.Errorf("client frame not masked")
	}
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(w.rw, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(w.rw, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if _, err := io.ReadFull(w.rw, mask[:]); err != nil {
		return 0, nil, err
	}
	payload := make([]byte, int(length))
	if length > 0 {
		if _, err := io.ReadFull(w.rw, payload); err != nil {
			return 0, nil, err
		}
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return op, payload, nil
}

func TestSignalingAndWSClient(t *testing.T) {
	restoreDelay := rtc.SetTestReconnectDelay(10 * time.Millisecond)
	defer restoreDelay()

	// 1. RegisterSignaling refuses cleartext ws:// when AuthToken is non-empty!
	if _, _, err := rtc.RegisterSignaling(rtc.SignalingConfig{
		WSURL:     "ws://127.0.0.1:8080/rtc/signal",
		AuthToken: "secret-tok",
	}); err == nil {
		t.Fatal("RegisterSignaling accepted cleartext ws:// with AuthToken")
	}
	if _, _, err := rtc.RegisterSignaling(rtc.SignalingConfig{
		WSURL:     "wss://rtc.example.com/rtc/signal",
		AuthToken: "bad\r\nheader",
	}); err == nil {
		t.Fatal("RegisterSignaling accepted control char in AuthToken")
	}
	if _, _, err := rtc.RegisterSignaling(rtc.SignalingConfig{
		WSURL: "wss://rtc.example.com/rtc/signal?token=leaked",
	}); err == nil {
		t.Fatal("RegisterSignaling accepted credential query param in WSURL")
	}

	// 2. Bounded active signaling sessions cap (MaxActiveSignalingSessions).
	var closers []func()
	defer func() {
		for _, fn := range closers {
			fn()
		}
	}()
	for i := 0; i < rtc.MaxActiveSignalingSessions; i++ {
		_, c, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "wss://rtc.example.com/rtc/signal"})
		if err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
		closers = append(closers, c)
	}
	if _, _, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "wss://rtc.example.com/rtc/signal"}); err == nil {
		t.Fatal("expected MaxActiveSignalingSessions rejection")
	}
	for _, fn := range closers {
		fn()
		fn() // idempotent
	}
	closers = nil

	// 3. Authenticated wss:// end-to-end test: Authorization header, NO URL token, Ping/Pong, fragmented text, echo.
	var gotAuth atomic.Value
	var gotRawQuery atomic.Value
	var gotPong atomic.Bool
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		gotRawQuery.Store(r.URL.RawQuery)
		ws, err := upgradeTestWS(w, r)
		if err != nil {
			return
		}
		defer ws.c.Close()

		// Send Ping first, verify client responds with Pong carrying same payload.
		_ = ws.writeFrame(true, 0x9, []byte("ping-1"))
		// Send fragmented text message.
		_ = ws.writeFrame(false, 0x1, []byte(`{"type":"snapshot",`))
		_ = ws.writeFrame(true, 0x0, []byte(`"payload":{"self":{"id":"p1","order":1},"peers":[]}}`))

		for {
			op, payload, err := ws.readMaskedFrame()
			if err != nil {
				return
			}
			if op == 0xA && string(payload) == "ping-1" {
				gotPong.Store(true)
				continue
			}
			if op == 0x1 {
				_ = ws.writeFrame(true, 0x1, payload)
				continue
			}
			if op == 0x8 {
				return
			}
		}
	}))
	defer tlsServer.Close()

	restoreTLS := rtc.SetTestTLSConfig(func() *tls.Config {
		return tlsServer.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	})
	defer restoreTLS()

	wssURL := "wss://" + strings.TrimPrefix(tlsServer.URL, "https://") + "/rtc/signal?room=r1"
	sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{
		WSURL:     wssURL,
		AuthToken: "super-secret-bearer",
	})
	if err != nil {
		t.Fatalf("RegisterSignaling wss: %v", err)
	}
	defer closeSig()

	if res := rtcbind.Connect(sigID); !strings.Contains(res, `"ok":true`) {
		t.Fatalf("Connect = %s", res)
	}

	// Poll until snapshot arrives.
	var gotMsgs []string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var p struct {
			OK       bool     `json:"ok"`
			State    string   `json:"state"`
			Messages []string `json:"messages"`
		}
		_ = json.Unmarshal([]byte(rtcbind.Poll(sigID)), &p)
		gotMsgs = append(gotMsgs, p.Messages...)
		if len(gotMsgs) >= 1 && p.State == "open" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(gotMsgs) == 0 || !strings.Contains(gotMsgs[0], `"snapshot"`) {
		t.Fatalf("expected snapshot message, got %v", gotMsgs)
	}
	if gotAuth.Load() != "Bearer super-secret-bearer" {
		t.Fatalf("Authorization header = %v", gotAuth.Load())
	}
	if gotRawQuery.Load() != "room=r1" {
		t.Fatalf("RawQuery = %v (must not contain token)", gotRawQuery.Load())
	}

	// Send an outbound frame and verify echo + Pong.
	if res := rtcbind.Send(sigID, `{"kind":"status","data":{"muted":true}}`); !strings.Contains(res, `"ok":true`) {
		t.Fatalf("Send = %s", res)
	}
	// Oversized & invalid UTF-8 Send rejected.
	if res := rtcbind.Send(sigID, strings.Repeat("x", rtc.MaxSignalingMessageBytes+1)); !strings.Contains(res, `"ok":false`) {
		t.Fatalf("oversized Send = %s", res)
	}
	if res := rtcbind.Send(sigID, string([]byte{0xff, 0xfe})); !strings.Contains(res, `"ok":false`) {
		t.Fatalf("invalid utf8 Send = %s", res)
	}

	var echoed bool
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var p struct {
			Messages []string `json:"messages"`
		}
		_ = json.Unmarshal([]byte(rtcbind.Poll(sigID)), &p)
		for _, m := range p.Messages {
			if strings.Contains(m, `"muted":true`) {
				echoed = true
			}
		}
		if echoed && gotPong.Load() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !echoed {
		t.Fatal("did not receive echoed signaling frame")
	}
	if !gotPong.Load() {
		t.Fatal("client did not reply to server Ping with Pong")
	}
	rtcbind.Close(sigID)

	// 4. Terminal close code (4401) stops immediately with zero retries!
	var termHits atomic.Int32
	termSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		termHits.Add(1)
		ws, err := upgradeTestWS(w, r)
		if err != nil {
			return
		}
		defer ws.c.Close()
		_ = ws.writeClose(4401)
	}))
	defer termSrv.Close()

	termURL := "ws://" + strings.TrimPrefix(termSrv.URL, "http://") + "/rtc/signal"
	termID, closeTerm, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: termURL})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTerm()
	rtc.Connect(termID)

	deadline = time.Now().Add(2 * time.Second)
	var termState string
	var termCode int
	for time.Now().Before(deadline) {
		var p struct {
			State     string `json:"state"`
			CloseCode int    `json:"closeCode"`
		}
		_ = json.Unmarshal([]byte(rtc.Poll(termID)), &p)
		if p.State == "closed" {
			termState = p.State
			termCode = p.CloseCode
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if termState != "closed" || termCode != 4401 || termHits.Load() != 1 {
		t.Fatalf("terminal close = (state=%q code=%d hits=%d), want (closed, 4401, 1)", termState, termCode, termHits.Load())
	}

	// 5. Immediate drop without valid message hits MaxSignalingRetries (5 retries = 6 dials) and stops!
	var dropHits atomic.Int32
	dropSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dropHits.Add(1)
		ws, err := upgradeTestWS(w, r)
		if err != nil {
			return
		}
		_ = ws.writeClose(1011)
		_ = ws.c.Close()
	}))
	defer dropSrv.Close()

	dropURL := "ws://" + strings.TrimPrefix(dropSrv.URL, "http://") + "/rtc/signal"
	dropID, closeDrop, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: dropURL})
	if err != nil {
		t.Fatal(err)
	}
	defer closeDrop()
	rtc.Connect(dropID)

	deadline = time.Now().Add(4 * time.Second)
	var dropState string
	for time.Now().Before(deadline) {
		var p struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal([]byte(rtc.Poll(dropID)), &p)
		if p.State == "closed" {
			dropState = p.State
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if dropState != "closed" {
		t.Fatalf("dropState = %q, want closed", dropState)
	}
	if hits := dropHits.Load(); hits != int32(rtc.MaxSignalingRetries+1) {
		t.Fatalf("dropHits = %d, want %d (retries must NOT reset on open)", hits, rtc.MaxSignalingRetries+1)
	}
}

func startRawTCPServer(t *testing.T, handler func(conn net.Conn)) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				handler(conn)
			}(c)
		}
	}()
	return "ws://" + ln.Addr().String() + "/rtc/signal", func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func computeTestAccept(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func upgradeRawTCP(conn net.Conn) (*testWSConn, error) {
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()
	accept := computeTestAccept(req.Header.Get("Sec-WebSocket-Key"))
	rw := bufio.NewReadWriter(br, bufio.NewWriter(conn))
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)
	if err := rw.Flush(); err != nil {
		return nil, err
	}
	return &testWSConn{rw: rw, c: conn}, nil
}

func TestWSClientFramingAndHandshakeBounds(t *testing.T) {
	// 1. ws-accept: wrong Sec-WebSocket-Accept fails handshake.
	t.Run("ws-accept", func(t *testing.T) {
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			br := bufio.NewReader(conn)
			req, err := http.ReadRequest(br)
			if err != nil {
				return
			}
			_ = req.Body.Close()
			_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: wrong-accept==\r\n\r\n")
		})
		defer cleanup()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
		if err == nil {
			c.CloseImmediate()
			t.Fatal("expected handshake failure for wrong Sec-WebSocket-Accept")
		}
	})

	// 2. ws-upgrade: missing Upgrade: websocket or Connection: Upgrade fails handshake.
	for _, tc := range []struct {
		name    string
		headers string
	}{
		{"missing Upgrade", "Connection: Upgrade\r\n"},
		{"missing Connection", "Upgrade: websocket\r\n"},
	} {
		t.Run("ws-upgrade/"+tc.name, func(t *testing.T) {
			wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				_ = req.Body.Close()
				accept := computeTestAccept(req.Header.Get("Sec-WebSocket-Key"))
				fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\n%sSec-WebSocket-Accept: %s\r\n\r\n", tc.headers, accept)
			})
			defer cleanup()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
			if err == nil {
				c.CloseImmediate()
				t.Fatalf("expected handshake failure for %s", tc.name)
			}
		})
	}

	// 3. ws-maxframe: frame header claiming payload > 64 KiB (and huge 64-bit length)
	//    is rejected immediately with 1009 without panic/allocation.
	for _, tc := range []struct {
		name   string
		length uint64
	}{
		{"64KiB+1", uint64(rtc.MaxSignalingMessageBytes + 1)},
		{"huge-64bit", uint64(1) << 40},
	} {
		t.Run("ws-maxframe/"+tc.name, func(t *testing.T) {
			wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
				ws, err := upgradeRawTCP(conn)
				if err != nil {
					return
				}
				var hdr [10]byte
				hdr[0] = 0x81 // FIN + Text
				hdr[1] = 127  // 64-bit extended payload length
				binary.BigEndian.PutUint64(hdr[2:], tc.length)
				_, _ = ws.rw.Write(hdr[:])
				_ = ws.rw.Flush()
				_, _, _ = ws.readMaskedFrame()
			})
			defer cleanup()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
			if err != nil {
				t.Fatalf("DialTestWS: %v", err)
			}
			defer c.CloseImmediate()

			_, code, err := c.ReadTextMessage()
			if err == nil || code != 1009 {
				t.Fatalf("ReadTextMessage = (code=%d, err=%v), want code 1009 + error", code, err)
			}
		})
	}

	// 4. ws-frag-total: fragmented text frames whose combined length exceeds 64 KiB are rejected with 1009.
	t.Run("ws-frag-total", func(t *testing.T) {
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			ws, err := upgradeRawTCP(conn)
			if err != nil {
				return
			}
			_ = ws.writeFrame(false, 0x1, bytes.Repeat([]byte("a"), 40*1024))
			_ = ws.writeFrame(true, 0x0, bytes.Repeat([]byte("b"), 30*1024))
			_, _, _ = ws.readMaskedFrame()
		})
		defer cleanup()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
		if err != nil {
			t.Fatalf("DialTestWS: %v", err)
		}
		defer c.CloseImmediate()

		_, code, err := c.ReadTextMessage()
		if err == nil || code != 1009 {
			t.Fatalf("ReadTextMessage = (code=%d, err=%v), want code 1009 + error", code, err)
		}
	})

	// 5. ws-ctrl-len: ping and close control frames with payload > 125 bytes are rejected with 1002.
	for _, tc := range []struct {
		name   string
		opcode byte
	}{
		{"ping-126", 0x9},
		{"close-126", 0x8},
	} {
		t.Run("ws-ctrl-len/"+tc.name, func(t *testing.T) {
			wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
				ws, err := upgradeRawTCP(conn)
				if err != nil {
					return
				}
				_ = ws.writeFrame(true, tc.opcode, bytes.Repeat([]byte("c"), 126))
				_, _, _ = ws.readMaskedFrame()
			})
			defer cleanup()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
			if err != nil {
				t.Fatalf("DialTestWS: %v", err)
			}
			defer c.CloseImmediate()

			_, code, err := c.ReadTextMessage()
			if err == nil || code != 1002 {
				t.Fatalf("ReadTextMessage = (code=%d, err=%v), want code 1002 + error", code, err)
			}
		})
	}

	// 6. ws-binary: binary frame (opcode 2) is rejected with 1003.
	t.Run("ws-binary", func(t *testing.T) {
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			ws, err := upgradeRawTCP(conn)
			if err != nil {
				return
			}
			_ = ws.writeFrame(true, 0x2, []byte{0x01, 0x02, 0x03})
			_, _, _ = ws.readMaskedFrame()
		})
		defer cleanup()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
		if err != nil {
			t.Fatalf("DialTestWS: %v", err)
		}
		defer c.CloseImmediate()

		_, code, err := c.ReadTextMessage()
		if err == nil || code != 1003 {
			t.Fatalf("ReadTextMessage = (code=%d, err=%v), want code 1003 + error", code, err)
		}
	})

	// 7. ws-outlimit: WriteText rejects > 64 KiB and accepts exact 64 KiB boundary.
	t.Run("ws-outlimit", func(t *testing.T) {
		gotExact := make(chan int, 1)
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			ws, err := upgradeRawTCP(conn)
			if err != nil {
				return
			}
			op, payload, err := ws.readMaskedFrame()
			if err == nil && op == 0x1 {
				gotExact <- len(payload)
			}
		})
		defer cleanup()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
		if err != nil {
			t.Fatalf("DialTestWS: %v", err)
		}
		defer c.CloseImmediate()

		if err := c.WriteText(strings.Repeat("x", rtc.MaxSignalingMessageBytes+1)); err == nil {
			t.Fatal("WriteText accepted message > 64 KiB")
		}
		if err := c.WriteText(strings.Repeat("x", rtc.MaxSignalingMessageBytes)); err != nil {
			t.Fatalf("WriteText rejected exact 64 KiB message: %v", err)
		}
		select {
		case n := <-gotExact:
			if n != rtc.MaxSignalingMessageBytes {
				t.Fatalf("server read %d bytes, want %d", n, rtc.MaxSignalingMessageBytes)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("server did not receive exact 64 KiB frame")
		}
	})

	// 8. RFC 6455 close code 1006 must NEVER be sent in an outgoing close frame.
	t.Run("ws-no-wire-1006", func(t *testing.T) {
		wireBytes := make(chan []byte, 1)
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			ws, err := upgradeRawTCP(conn)
			if err != nil {
				return
			}
			raw, _ := io.ReadAll(ws.rw)
			wireBytes <- raw
		})
		defer cleanup()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
		if err != nil {
			t.Fatalf("DialTestWS: %v", err)
		}
		c.CloseWithCode(1006, "write error")

		select {
		case raw := <-wireBytes:
			if len(raw) != 0 {
				t.Fatalf("client sent %d wire bytes on close code 1006, want 0", len(raw))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("server did not observe EOF after CloseWithCode(1006)")
		}
	})
}

func TestSignalingBoundsAndRetryPolicy(t *testing.T) {
	// 1. backoff: verify exponential growth and 8s cap at default 600ms base delay.
	t.Run("backoff", func(t *testing.T) {
		want := []struct {
			attempt int
			delay   time.Duration
		}{
			{-1, 600 * time.Millisecond},
			{0, 600 * time.Millisecond},
			{1, 1200 * time.Millisecond},
			{2, 2400 * time.Millisecond},
			{3, 4800 * time.Millisecond},
			{4, 8 * time.Second},
			{5, 8 * time.Second},
			{10, 8 * time.Second},
		}
		for _, tc := range want {
			if got := rtc.BackoffDelay(tc.attempt); got != tc.delay {
				t.Fatalf("BackoffDelay(%d) = %v, want %v", tc.attempt, got, tc.delay)
			}
		}
	})

	restoreDelay := rtc.SetTestReconnectDelay(5 * time.Millisecond)
	defer restoreDelay()

	// 2. send-queuefull: fill outbound queue (64) without draining -> 65th Send errors immediately without hanging.
	t.Run("send-queuefull", func(t *testing.T) {
		accepted := make(chan struct{}, 1)
		release := make(chan struct{})
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			select {
			case accepted <- struct{}{}:
			default:
			}
			// Hold handshake open so writer goroutine never starts draining outbound.
			<-release
		})
		defer func() {
			close(release)
			cleanup()
		}()

		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		if err != nil {
			t.Fatal(err)
		}
		defer closeSig()

		if res := rtc.Connect(sigID); !strings.Contains(res, `"ok":true`) {
			t.Fatalf("Connect = %s", res)
		}
		<-accepted

		for i := 0; i < rtc.MaxSignalingQueue; i++ {
			res := rtc.Send(sigID, fmt.Sprintf(`{"seq":%d}`, i))
			if !strings.Contains(res, `"ok":true`) {
				t.Fatalf("Send %d = %s, want ok:true", i, res)
			}
		}

		done65 := make(chan string, 1)
		go func() {
			done65 <- rtc.Send(sigID, `{"seq":64}`)
		}()
		select {
		case res65 := <-done65:
			if !strings.Contains(res65, `"ok":false`) || !strings.Contains(res65, "queue full") {
				t.Fatalf("65th Send = %s, want queue full error", res65)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("65th Send blocked instead of failing immediately")
		}
	})

	// 3. inbound-cap: deliver > 64 inbound messages before Poll -> capped at 64, oldest dropped.
	t.Run("inbound-cap", func(t *testing.T) {
		pongReceived := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := upgradeTestWS(w, r)
			if err != nil {
				return
			}
			defer ws.c.Close()

			const total = rtc.MaxSignalingQueue + 6
			for i := 0; i < total; i++ {
				if err := ws.writeFrame(true, 0x1, []byte(fmt.Sprintf(`{"seq":%d}`, i))); err != nil {
					return
				}
			}
			// Send Ping after all 70 frames; client's Pong proves all 70 were enqueued.
			if err := ws.writeFrame(true, 0x9, []byte("cap-sync")); err != nil {
				return
			}
			for {
				op, payload, err := ws.readMaskedFrame()
				if err != nil {
					return
				}
				if op == 0xA && string(payload) == "cap-sync" {
					select {
					case pongReceived <- struct{}{}:
					default:
					}
					continue
				}
				if op == 0x8 {
					return
				}
			}
		}))
		defer srv.Close()

		wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		if err != nil {
			t.Fatal(err)
		}
		defer closeSig()

		rtc.Connect(sigID)
		select {
		case <-pongReceived:
		case <-time.After(3 * time.Second):
			t.Fatal("client did not reply to cap-sync Ping")
		}

		var p struct {
			OK       bool     `json:"ok"`
			Messages []string `json:"messages"`
		}
		if err := json.Unmarshal([]byte(rtc.Poll(sigID)), &p); err != nil || !p.OK {
			t.Fatalf("Poll failed: %v %+v", err, p)
		}
		if len(p.Messages) != rtc.MaxSignalingQueue {
			t.Fatalf("len(Messages) = %d, want %d", len(p.Messages), rtc.MaxSignalingQueue)
		}
		if p.Messages[0] != `{"seq":6}` {
			t.Fatalf("Messages[0] = %q, want oldest 6 dropped ({\"seq\":6})", p.Messages[0])
		}
		if p.Messages[len(p.Messages)-1] != `{"seq":69}` {
			t.Fatalf("Messages[last] = %q, want {\"seq\":69}", p.Messages[len(p.Messages)-1])
		}
	})

	// 4. retry-cap1: repeated HTTP 500 handshake rejections stop after MaxSignalingRetries (5 retries = 6 attempts).
	t.Run("retry-cap1", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			http.Error(w, "unavailable", http.StatusInternalServerError)
		}))
		defer srv.Close()

		wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		if err != nil {
			t.Fatal(err)
		}
		defer closeSig()

		rtc.Connect(sigID)
		deadline := time.Now().Add(4 * time.Second)
		var state string
		for time.Now().Before(deadline) {
			var p struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal([]byte(rtc.Poll(sigID)), &p)
			if p.State == "closed" {
				state = p.State
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		if state != "closed" {
			t.Fatalf("state = %q, want closed", state)
		}
		if got := hits.Load(); got != int32(rtc.MaxSignalingRetries+1) {
			t.Fatalf("HTTP 500 handshake attempts = %d, want %d", got, rtc.MaxSignalingRetries+1)
		}
	})

	// 5. terminal-hs: HTTP 401 and 403 on handshake are terminal (exactly 1 attempt, 0 retries).
	for _, tc := range []struct {
		httpCode int
		wsCode   int
	}{
		{http.StatusUnauthorized, 4401},
		{http.StatusForbidden, 4403},
	} {
		t.Run(fmt.Sprintf("terminal-hs/%d", tc.httpCode), func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				http.Error(w, "refused", tc.httpCode)
			}))
			defer srv.Close()

			wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
			sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
			if err != nil {
				t.Fatal(err)
			}
			defer closeSig()

			rtc.Connect(sigID)
			deadline := time.Now().Add(2 * time.Second)
			var state string
			var code int
			for time.Now().Before(deadline) {
				var p struct {
					State     string `json:"state"`
					CloseCode int    `json:"closeCode"`
				}
				_ = json.Unmarshal([]byte(rtc.Poll(sigID)), &p)
				if p.State == "closed" {
					state = p.State
					code = p.CloseCode
					break
				}
				time.Sleep(15 * time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			if state != "closed" || code != tc.wsCode || hits.Load() != 1 {
				t.Fatalf("terminal HTTP %d = (state=%q code=%d hits=%d), want (closed, %d, 1)", tc.httpCode, state, code, hits.Load(), tc.wsCode)
			}
		})
	}

	// 6. retry-reset-json: non-JSON does NOT reset retry counter; valid JSON DOES reset retry counter.
	t.Run("retry-reset-json/non-json", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			ws, err := upgradeTestWS(w, r)
			if err != nil {
				return
			}
			_ = ws.writeFrame(true, 0x1, []byte("not-valid-json"))
			_ = ws.writeClose(1011)
			_ = ws.c.Close()
		}))
		defer srv.Close()

		wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		if err != nil {
			t.Fatal(err)
		}
		defer closeSig()

		rtc.Connect(sigID)
		deadline := time.Now().Add(4 * time.Second)
		var state string
		for time.Now().Before(deadline) {
			var p struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal([]byte(rtc.Poll(sigID)), &p)
			if p.State == "closed" {
				state = p.State
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if state != "closed" || hits.Load() != int32(rtc.MaxSignalingRetries+1) {
			t.Fatalf("non-JSON retry = (state=%q hits=%d), want (closed, %d)", state, hits.Load(), rtc.MaxSignalingRetries+1)
		}
	})

	t.Run("retry-reset-json/valid-json", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := hits.Add(1)
			ws, err := upgradeTestWS(w, r)
			if err != nil {
				return
			}
			if n == 5 {
				// Valid JSON on attempt 5 resets retries back to 0 before the 1011 close.
				_ = ws.writeFrame(true, 0x1, []byte(`{"type":"snapshot","payload":{}}`))
			}
			_ = ws.writeClose(1011)
			_ = ws.c.Close()
		}))
		defer srv.Close()

		wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		if err != nil {
			t.Fatal(err)
		}
		defer closeSig()

		rtc.Connect(sigID)
		deadline := time.Now().Add(4 * time.Second)
		var state string
		for time.Now().Before(deadline) {
			var p struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal([]byte(rtc.Poll(sigID)), &p)
			if p.State == "closed" {
				state = p.State
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		// Attempts 1..4 -> retries 1..4; attempt 5 -> JSON resets retries=0, then close sets retries=1;
		// attempts 6..10 -> retries 2..6 (closed on attempt 10). Total = 10 > 6.
		const wantHits = 10
		if state != "closed" || hits.Load() != wantHits {
			t.Fatalf("valid-JSON reset = (state=%q hits=%d), want (closed, %d)", state, hits.Load(), wantHits)
		}
	})

	// 7. stale-gen-enqueue: stale reader goroutine from an earlier generation does NOT enqueue into a newer generation.
	t.Run("stale-gen-enqueue", func(t *testing.T) {
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "wss://rtc.example.com/rtc/signal"})
		if err != nil {
			t.Fatal(err)
		}
		defer closeSig()

		// Bump generation once via Close (gen becomes 1) so gen-1=0 is a distinct prior generation.
		rtc.Close(sigID)
		if !rtc.EnqueueInboundAtGenDeltaForTest(sigID, -1, `{"stale":true}`) {
			t.Fatal("session lookup failed")
		}
		if !rtc.EnqueueInboundAtGenDeltaForTest(sigID, 0, `{"fresh":true}`) {
			t.Fatal("session lookup failed")
		}

		var p struct {
			OK       bool     `json:"ok"`
			Messages []string `json:"messages"`
		}
		if err := json.Unmarshal([]byte(rtc.Poll(sigID)), &p); err != nil || !p.OK {
			t.Fatalf("Poll failed: %v %+v", err, p)
		}
		if !slices.Equal(p.Messages, []string{`{"fresh":true}`}) {
			t.Fatalf("Messages = %v, want only [{\"fresh\":true}]", p.Messages)
		}
	})
}

func TestWebViewHandler(t *testing.T) {
	handler := rtc.WebViewHandler()

	// GET -> 405 with Allow: POST and Cache-Control: no-store.
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, rtc.WebViewPath, nil))
	if getRec.Code != http.StatusMethodNotAllowed || getRec.Header().Get("Allow") != http.MethodPost || getRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET = %d %v", getRec.Code, getRec.Header())
	}

	// Bad JSON / unknown field / trailing tokens / bad session / invalid op -> 400.
	for name, body := range map[string]string{
		"bad json":    `{bad`,
		"unknown fld": `{"op":"poll","session":"rtc-1234","extra":true}`,
		"trailing":    `{"op":"poll","session":"rtc-1234"}{}`,
		"bad session": `{"op":"poll","session":"bad"}`,
		"bad op":      `{"op":"drop","session":"rtc-1234"}`,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, rtc.WebViewPath, strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", name, rec.Code)
		}
	}

	// Oversized body -> 413.
	bigBody := bytes.Repeat([]byte("a"), rtc.MaxSignalingMessageBytes+8192)
	bigRec := httptest.NewRecorder()
	handler.ServeHTTP(bigRec, httptest.NewRequest(http.MethodPost, rtc.WebViewPath, bytes.NewReader(bigBody)))
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", bigRec.Code)
	}

	// Unknown session close -> 404.
	unkRec := httptest.NewRecorder()
	handler.ServeHTTP(unkRec, httptest.NewRequest(http.MethodPost, rtc.WebViewPath, strings.NewReader(`{"op":"close","session":"rtc-unknown1234"}`)))
	if unkRec.Code != http.StatusNotFound {
		t.Fatalf("unknown close status = %d, want 404", unkRec.Code)
	}

	// Valid connect/send/poll/close relay flow.
	var mu sync.Mutex
	var received []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgradeTestWS(w, r)
		if err != nil {
			return
		}
		defer ws.c.Close()
		_ = ws.writeFrame(true, 0x1, []byte(`{"type":"snapshot","payload":{"self":{"id":"u1","order":1},"peers":[]}}`))
		for {
			op, p, err := ws.readMaskedFrame()
			if err != nil || op == 0x8 {
				return
			}
			if op == 0x1 {
				mu.Lock()
				received = append(received, string(p))
				mu.Unlock()
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
	sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
	if err != nil {
		t.Fatal(err)
	}
	defer closeSig()

	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, rtc.WebViewPath, strings.NewReader(body)))
		return rec
	}

	if rec := post(fmt.Sprintf(`{"op":"connect","session":%q}`, sigID)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body.String())
	}

	var gotSnap bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rec := post(fmt.Sprintf(`{"op":"poll","session":%q}`, sigID))
		var p struct {
			OK       bool     `json:"ok"`
			Messages []string `json:"messages"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &p) == nil && p.OK {
			for _, m := range p.Messages {
				if strings.Contains(m, `"snapshot"`) {
					gotSnap = true
					break
				}
			}
		}
		if gotSnap {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !gotSnap {
		t.Fatal("WebViewHandler poll did not return snapshot")
	}

	if rec := post(fmt.Sprintf(`{"op":"send","session":%q,"message":"{\"kind\":\"status\"}"}`, sigID)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("send = %d %s", rec.Code, rec.Body.String())
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(received)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	gotRecv := slices.Clone(received)
	mu.Unlock()
	if len(gotRecv) != 1 || gotRecv[0] != `{"kind":"status"}` {
		t.Fatalf("server received = %v", gotRecv)
	}
	if rec := post(fmt.Sprintf(`{"op":"close","session":%q}`, sigID)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"closed"`) {
		t.Fatalf("close = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWebViewAdapterRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	script, err := os.ReadFile("rtc.js")
	if err != nil {
		t.Fatal(err)
	}
	harness := `'use strict';
const assert = require('node:assert/strict');
const vm = require('node:vm');

class MockNode {
  constructor(tag) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.attributes = {};
    this.listeners = {};
    this.textContent = '';
    this.hidden = false;
    this.disabled = false;
    this.parent = null;
    this.srcObject = null;
    this.readyState = 0;
  }
  play() { return Promise.resolve(); }
  setAttribute(k, v) {
    this.attributes[k] = String(v);
    if (k === 'hidden') this.hidden = true;
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n.parent) n.parent.children = n.parent.children.filter(c => c !== n);
      n.parent = this;
      this.children.push(n);
    }
  }
  replaceChildren(...nodes) {
    for (const c of this.children) c.parent = null;
    this.children = [];
    this.append(...nodes);
  }
  remove() {
    if (this.parent) {
      this.parent.children = this.parent.children.filter(c => c !== this);
      this.parent = null;
    }
  }
  addEventListener(type, fn) {
    (this.listeners[type] ||= []).push(fn);
  }
  dispatch(type, event) {
    for (const fn of this.listeners[type] || []) fn(event);
  }
  findAll(pred) {
    const out = [];
    if (pred(this)) out.push(this);
    for (const c of this.children) out.push(...c.findAll(pred));
    return out;
  }
}

class MockTrack {
  constructor(kind) {
    this.kind = kind;
    this.enabled = true;
    this.readyState = 'live';
    this.stopped = false;
  }
  stop() { this.stopped = true; this.readyState = 'ended'; }
  addEventListener() {}
}

class MockMediaStream {
  constructor(tracks = []) { this._tracks = [...tracks]; }
  addTrack(t) { this._tracks.push(t); }
  removeTrack(t) { this._tracks = this._tracks.filter(x => x !== t); }
  getTracks() { return [...this._tracks]; }
  getAudioTracks() { return this._tracks.filter(t => t.kind === 'audio'); }
  getVideoTracks() { return this._tracks.filter(t => t.kind === 'video'); }
}

const createdWS = [];
class MockWebSocket {
  static OPEN = 1;
  static CLOSED = 3;
  constructor(url) {
    this.url = url;
    this.readyState = MockWebSocket.OPEN;
    this.sent = [];
    this.closed = false;
    createdWS.push(this);
  }
  send(data) { this.sent.push(JSON.parse(data)); }
  close(code, reason) {
    this.readyState = MockWebSocket.CLOSED;
    this.closed = true;
    this.closeCode = code;
    this.closeReason = reason;
  }
}

const createdPCs = [];
class MockRTCPeerConnection {
  constructor(cfg) {
    this.cfg = cfg;
    this.connectionState = 'new';
    this.signalingState = 'stable';
    this.localDescription = null;
    this.remoteDescription = null;
    this.iceCandidates = [];
    this.closed = false;
    this.senders = [];
    createdPCs.push(this);
  }
  addTrack(track) {
    const sender = {
      track,
      replacedWith: null,
      async replaceTrack(next) { this.track = next; this.replacedWith = next; },
    };
    this.senders.push(sender);
  }
  removeTrack(sender) { this.senders = this.senders.filter(s => s !== sender); }
  getSenders() { return this.senders; }
  async setLocalDescription() { this.localDescription = { type: 'answer', sdp: 'v=0' }; }
  async setRemoteDescription(desc) { this.remoteDescription = desc; }
  async addIceCandidate(cand) { this.iceCandidates.push(cand); }
  setConfiguration(cfg) { this.cfg = cfg; }
  close() { this.closed = true; this.connectionState = 'closed'; }
}

const createdTracks = [];
const gumCalls = [];
let gumOverride = null;
let rejectExactOnce = false;
const navigator = {
  mediaDevices: {
    async getUserMedia(constraints) {
      gumCalls.push(constraints);
      if (gumOverride) return gumOverride(constraints);
      if (rejectExactOnce && constraints.video && constraints.video.facingMode && constraints.video.facingMode.exact) {
        rejectExactOnce = false;
        throw new Error('OverconstrainedError');
      }
      const tracks = [];
      if (constraints.audio) { const t = new MockTrack('audio'); createdTracks.push(t); tracks.push(t); }
      if (constraints.video) { const t = new MockTrack('video'); createdTracks.push(t); tracks.push(t); }
      return new MockMediaStream(tracks);
    },
  },
};

const fetchCalls = [];
let pollMessagesQueue = [];
let pollOverride = null;
let connectOverride = null;
const fetch = (url, opts) => {
  fetchCalls.push({ url, opts });
  const body = JSON.parse(opts.body);
  if (body.op === 'connect' && connectOverride) return connectOverride();
  if (body.op === 'connect') {
    return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true, state: 'open' }) });
  }
  if (body.op === 'poll') {
    if (pollOverride) return pollOverride(body);
    const msgs = pollMessagesQueue.splice(0);
    return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true, state: 'open', messages: msgs }) });
  }
  return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true }) });
};

const pageListeners = {};
const document = {
  createElement: tag => new MockNode(tag),
  addEventListener: (type, fn) => (pageListeners[type] ||= []).push(fn),
};
const page = type => { for (const fn of pageListeners[type] || []) fn(); };
const window = {};
const kept = new Map();
const localStorage = { getItem: k => kept.has(k) ? kept.get(k) : null, setItem: (k, v) => kept.set(k, String(v)) };
const context = vm.createContext({
  window, document, navigator, fetch, TextEncoder, URL, localStorage,
  WebSocket: MockWebSocket,
  RTCPeerConnection: MockRTCPeerConnection,
  MediaStream: MockMediaStream,
  JSON, Set, Map, Object, Array, Boolean, Number, String, Error, Promise, Math, Date,
  setTimeout, clearTimeout, setInterval, clearInterval,
});
window.window = window;
vm.runInContext(require('node:fs').readFileSync(process.env.RTC_JS_FILE, 'utf8'), context);

(async () => {
const defs = window.__gofastr_component_extension_definitions;
assert.equal(defs.length, 1);
assert.equal(defs[0].name, 'gofastr.rtc/v1');
assert.equal(defs[0].capabilities()['gofastr.rtc/v1'], 'available');

// 1. P1 Explicit Join/Answer gate: mount MUST NOT call getUserMedia or open WS!
const container = new MockNode('div');
const emitted = [];
const instance = defs[0].mount(container, {
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-1',
    room: 'call-1',
    title: 'Design Huddle',
    mode: 'huddle',
    kind: 'audio',
    state: 'active',
    viewerId: 'u-1',
    viewerName: 'Alex',
    canEndAll: false,
    wsUrl: 'wss://rtc.example.com/rtc/signal?room=call-1',
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  destinations: { leave_call: '/calls/1/leave', end_all_call: '/calls/1/end' },
}, { open: key => emitted.push(key) });

await new Promise(r => setImmediate(r));
assert.equal(gumCalls.length, 0, 'mount must NOT call getUserMedia automatically');
assert.equal(createdWS.length, 0, 'mount must NOT open WebSocket automatically');

// Accessibility & no no-op Speaker button.
assert.equal(container.findAll(n => 'data-gfw-rtc-speaker' in n.attributes).length, 0, 'no Speaker button in WebView');
const statusPill = container.findAll(n => 'data-gfw-rtc-status' in n.attributes)[0];
const noticeEl = container.findAll(n => 'data-gfw-rtc-notice' in n.attributes)[0];
assert.equal(statusPill.attributes.role, 'status');
assert.equal(statusPill.attributes['aria-live'], 'polite');
assert.equal(noticeEl.attributes.role, 'status');
assert.equal(noticeEl.attributes['aria-live'], 'polite');
const allButtons = container.findAll(n => n.tagName === 'BUTTON');
assert.ok(allButtons.every(b => typeof b.attributes['aria-label'] === 'string' && b.attributes['aria-label'].length > 0), 'every button needs aria-label');

const titleEl = container.findAll(n => 'data-gfw-rtc-title' in n.attributes)[0];
const statusText = container.findAll(n => 'data-gfw-rtc-status-text' in n.attributes)[0];
const endAllBtn = container.findAll(n => 'data-gfw-rtc-endall' in n.attributes)[0];
const joinBtn = container.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0];
const joinVideoBtn = container.findAll(n => 'data-gfw-rtc-join-video' in n.attributes)[0];
const muteBtn = container.findAll(n => 'data-gfw-rtc-mute' in n.attributes)[0];
const cameraBtn = container.findAll(n => 'data-gfw-rtc-camera' in n.attributes)[0];
const flipBtn = container.findAll(n => 'data-gfw-rtc-flip' in n.attributes)[0];
const pipEl = container.findAll(n => 'data-gfw-rtc-pip' in n.attributes)[0];
const leaveBtn = container.findAll(n => 'data-gfw-rtc-hangup' in n.attributes)[0];

assert.equal(titleEl.textContent, 'Design Huddle');
assert.equal(endAllBtn.hidden, true);
assert.equal(joinBtn.hidden, false);
assert.equal(joinBtn.textContent, 'Join Huddle');
assert.equal(statusText.textContent, 'Ready to Join Huddle');

// Pre-join mute toggle must carry into acquired micTrack.enabled!
muteBtn.dispatch('click');
assert.equal(muteBtn.attributes['aria-pressed'], 'true');

// Explicit user click on Join Huddle acquires media and connects WS!
joinBtn.dispatch('click');
await new Promise(r => setImmediate(r));
assert.equal(gumCalls.length, 1);
assert.equal(createdWS.length, 1);
assert.equal(createdWS[0].url, 'wss://rtc.example.com/rtc/signal?room=call-1');
assert.equal(joinBtn.hidden, true);
const firstMicTrack = createdTracks[createdTracks.length - 1];
assert.equal(firstMicTrack.enabled, false, 'pre-join muted state must set micTrack.enabled = false');
muteBtn.dispatch('click');
assert.equal(firstMicTrack.enabled, true, 'unmuting must set micTrack.enabled = true');

// Snapshot + roster + peer cap (16) + audioEl.remove() on leave + signal offer/answer/ICE.
const ws1 = createdWS[0];
const manyPeers = Array.from({ length: 20 }, (_, i) => ({
  id: 'p-' + (i + 2), name: 'Peer ' + (i + 2), order: i + 2, status: { muted: false, video: false },
}));
ws1.onmessage({ data: JSON.stringify({
  type: 'snapshot',
  payload: { self: { id: 'p-self', order: 1 }, iceServers: [{ urls: 'stun:stun.example.com:3478' }], peers: manyPeers },
}) });
assert.equal(createdPCs.length, 16, 'peer connections must be capped at MAX_PEERS=16');

// Reduce to 1 peer and verify audio elements were removed from audioSink.
const audioSink = container.findAll(n => 'data-gfw-rtc-audio-sink' in n.attributes)[0];
assert.equal(audioSink.findAll(n => n.tagName === 'AUDIO').length, 16);
ws1.onmessage({ data: JSON.stringify({
  type: 'roster',
  payload: { peers: [{ id: 'p-2', name: 'Sam Chen', order: 2, status: { muted: false, video: false } }] },
}) });
assert.equal(audioSink.findAll(n => n.tagName === 'AUDIO').length, 1, 'removePeer must remove audioEl from sink');
assert.equal(createdPCs[0].closed, false, 'surviving PC stays open across roster update');

// ICE buffering + offer -> answer.
ws1.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-2', type: 'ice', data: { candidate: { candidate: 'cand-1' } } },
}) });
ws1.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-2', type: 'offer', data: { sdp: { type: 'offer', sdp: 'v=0' } } },
}) });
await new Promise(r => setImmediate(r));
assert.equal(createdPCs[0].iceCandidates.length, 1);
assert.equal(ws1.sent.some(m => m.kind === 'signal' && m.to === 'p-2' && m.type === 'answer'), true);

createdPCs[0].connectionState = 'connected';
createdPCs[0].onconnectionstatechange();
assert.equal(statusText.textContent, 'Huddle \u00b7 2 people');

// Camera on -> flip -> camera off (verifies old.stop() and camOpSeq fence!).
cameraBtn.dispatch('click');
await new Promise(r => setImmediate(r));
assert.equal(cameraBtn.attributes['aria-pressed'], 'true');
assert.equal(flipBtn.hidden, false);

rejectExactOnce = true;
const callsBeforeFlip = gumCalls.length;
flipBtn.dispatch('click');
assert.equal(flipBtn.disabled, true);
assert.equal(pipEl.hidden, true);
flipBtn.dispatch('click'); // ignored while flipping
await new Promise(r => setTimeout(r, 170));
assert.equal(flipBtn.disabled, false);
assert.equal(pipEl.attributes['data-facing'], 'environment');
assert.equal(gumCalls.slice(callsBeforeFlip).length, 2);
assert.ok(createdPCs[0].senders.some(s => s.replacedWith));

// Camera off must stop the active camera track!
const activeCamTrack = createdTracks.filter(t => t.kind === 'video' && !t.stopped)[0];
assert.ok(activeCamTrack, 'expected active video track');
cameraBtn.dispatch('click');
assert.equal(activeCamTrack.stopped, true, 'turning camera off must call old.stop()');

// camOpSeq fence: rapid camera ON -> OFF before getUserMedia resolves must stop the late stream!
let resolveLateCam;
const lateCamTrack = new MockTrack('video');
gumOverride = () => new Promise(res => { resolveLateCam = res; });
cameraBtn.dispatch('click'); // ON
cameraBtn.dispatch('click'); // OFF immediately
resolveLateCam(new MockMediaStream([lateCamTrack]));
await new Promise(r => setImmediate(r));
assert.equal(lateCamTrack.stopped, true, 'camOpSeq fence must stop late camera track');
gumOverride = null;

// Same-ID update preserves active WS; changing wsUrl tears down & restarts into pre-join gate!
instance.update({
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-1',
    room: 'call-1',
    title: 'Design Huddle (Updated)',
    mode: 'huddle',
    kind: 'audio',
    state: 'active',
    canEndAll: true,
    wsUrl: 'wss://rtc.example.com/rtc/signal?room=call-1',
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  destinations: { leave_call: '/calls/1/leave', end_all_call: '/calls/1/end' },
});
assert.equal(ws1.closed, false, 'same-session update keeps WS open');
assert.equal(titleEl.textContent, 'Design Huddle (Updated)');

// handleSignal generation fence: stall setRemoteDescription on an offer, switch session (changing wsUrl), then resolve -> stale offer must NOT send answer!
let resolveStaleOffer;
const pc0 = createdPCs[0];
const origSetRemote = pc0.setRemoteDescription.bind(pc0);
pc0.setRemoteDescription = () => new Promise(res => { resolveStaleOffer = res; });
const answersBeforeFence = ws1.sent.filter(m => m.type === 'answer').length;
ws1.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-2', type: 'offer', data: { sdp: { type: 'offer', sdp: 'v=0' } } },
}) });
await new Promise(r => setImmediate(r));
// Same-ID update with different wsUrl must tear down ws1 and advance generation!
instance.update({
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-1',
    room: 'call-1',
    title: 'Design Huddle (New WS)',
    mode: 'huddle',
    kind: 'audio',
    state: 'active',
    canEndAll: true,
    wsUrl: 'wss://rtc2.example.com/rtc/signal?room=call-1',
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  destinations: { leave_call: '/calls/1/leave', end_all_call: '/calls/1/end' },
});
assert.equal(ws1.closed, true, 'changing wsUrl on same session ID must tear down old WS');
resolveStaleOffer();
pc0.setRemoteDescription = origSetRemote;
await new Promise(r => setImmediate(r));
assert.equal(ws1.sent.filter(m => m.type === 'answer').length, answersBeforeFence, 'generation fence must prevent stale offer from sending answer');

// Rejoin new wsUrl then test same-session transition to state='ended' calling teardownEngine()!
joinBtn.dispatch('click');
await new Promise(r => setImmediate(r));
const ws1b = createdWS[createdWS.length - 1];
const micTrack1b = createdTracks[createdTracks.length - 1];
assert.equal(ws1b.url, 'wss://rtc2.example.com/rtc/signal?room=call-1');
instance.update({
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-1',
    room: 'call-1',
    title: 'Design Huddle (New WS)',
    mode: 'huddle',
    kind: 'audio',
    state: 'ended',
    wsUrl: 'wss://rtc2.example.com/rtc/signal?room=call-1',
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  destinations: { leave_call: '/calls/1/leave', end_all_call: '/calls/1/end' },
});
assert.equal(ws1b.closed, true, 'same-session ended update must tear down WS');
assert.equal(micTrack1b.stopped, true, 'same-session ended update must stop media tracks');

// 2. Ringing video call shows Answer + Answer Video; Go-owned signalingSession relays via /_rtc/signal!
instance.update({
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-ring',
    title: 'Incoming Video Call',
    mode: 'direct',
    kind: 'video',
    state: 'ringing',
    startVideo: true,
    signalingSession: 'rtc-0123456789abcdef',
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  destinations: { leave_call: '/calls/ring/leave' }, // intentionally omit end_all_call
});
assert.equal(joinBtn.hidden, false);
assert.equal(joinBtn.textContent, 'Answer');
assert.equal(joinVideoBtn.hidden, false);
assert.equal(leaveBtn.textContent, 'Decline');
assert.equal(fetchCalls.length, 0, 'ringing session must NOT connect signaling before Answer');

// Queue a snapshot message for the relay poll and click Answer Video!
pollMessagesQueue.push(JSON.stringify({
  type: 'snapshot',
  payload: { self: { id: 'me', order: 1 }, peers: [{ id: 'caller', name: 'Pat', order: 2 }] },
}));
joinVideoBtn.dispatch('click');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.ok(fetchCalls.some(c => c.url === '/_rtc/signal' && c.opts.credentials === 'same-origin' && c.opts.redirect === 'manual' && JSON.parse(c.opts.body).op === 'connect'));
assert.ok(fetchCalls.some(c => c.url === '/_rtc/signal' && JSON.parse(c.opts.body).op === 'poll'));

// Changing signalingSession tears down old relay (with keepalive:true close)!
instance.update({
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-ring',
    title: 'Incoming Video Call',
    mode: 'direct',
    kind: 'video',
    state: 'active',
    signalingSession: 'rtc-fedcba9876543210',
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  destinations: { leave_call: '/calls/ring/leave' },
});
assert.ok(fetchCalls.some(c => c.opts.keepalive === true && JSON.parse(c.opts.body).op === 'close' && JSON.parse(c.opts.body).session === 'rtc-0123456789abcdef'));

// Destination check before open(eventKey): clicking End All when end_all_call is missing from both destinations and actions must NOT emit!
endAllBtn.dispatch('click');
assert.deepEqual(emitted, [], 'missing destination/action must not call open(eventKey)');

// Action-bound hangup events must emit through open(eventKey) even when destinations is empty!
instance.update({
  id: 'call_stage',
  name: 'gofastr.rtc/v1',
  payload: JSON.stringify({
    id: 'call-action-only',
    title: 'Action-Bound Huddle',
    mode: 'huddle',
    kind: 'audio',
    state: 'active',
    canEndAll: true,
    leaveEvent: 'leave_call',
    endAllEvent: 'end_all_call',
  }),
  actions: { leave_call: 'leave_action', end_all_call: 'end_all_action' },
});
leaveBtn.dispatch('click');
endAllBtn.dispatch('click');
assert.deepEqual(emitted, ['leave_call', 'end_all_call'], 'action-bound leave/endAll events must call open(eventKey)');
emitted.length = 0;

// 3. Late-stream stopStream + audio-only fallback stopStream + handleSignal generation fence!
let resolvePrimary;
const latePrimaryTrack = new MockTrack('audio');
gumOverride = () => new Promise(res => { resolvePrimary = res; });
const cLate = new MockNode('div');
const instLate = defs[0].mount(cLate, {
  id: 'late', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'late-1', state: 'active', wsUrl: 'wss://rtc.example.com/rtc/signal' }),
  destinations: {},
}, { open: () => {} });
cLate.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
instLate.dispose();
resolvePrimary(new MockMediaStream([latePrimaryTrack]));
await new Promise(r => setImmediate(r));
assert.equal(latePrimaryTrack.stopped, true, 'late primary stream after dispose must be stopped');

// Audio-only fallback late stream after dispose must also be stopped!
let resolveFallback;
const lateFallbackTrack = new MockTrack('audio');
let attempt = 0;
gumOverride = () => {
  attempt++;
  if (attempt === 1) return Promise.reject(new Error('no camera'));
  return new Promise(res => { resolveFallback = res; });
};
const cFb = new MockNode('div');
const instFb = defs[0].mount(cFb, {
  id: 'fb', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'fb-1', kind: 'video', state: 'active', wsUrl: 'wss://rtc.example.com/rtc/signal' }),
  destinations: {},
}, { open: () => {} });
cFb.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
instFb.dispose();
resolveFallback(new MockMediaStream([lateFallbackTrack]));
await new Promise(r => setImmediate(r));
assert.equal(lateFallbackTrack.stopped, true, 'late audio-only fallback stream after dispose must be stopped');
gumOverride = null;

// 4. Terminal close code (4409), bounded retries (NOT reset blindly on onopen!), and exponential backoff cap (js-backoff).
const cRetry = new MockNode('div');
const origSetTimeout = context.setTimeout;
let queuedTimers = [];
let recordedDelays = [];
context.setTimeout = (fn, delay) => {
  queuedTimers.push(fn);
  recordedDelays.push(delay);
  return queuedTimers.length;
};
const instRetry = defs[0].mount(cRetry, {
  id: 'retry', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'retry-1', state: 'active', wsUrl: 'wss://rtc.example.com/rtc/signal' }),
  destinations: {},
}, { open: () => {} });
const wsStartIdx = createdWS.length;
cRetry.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
// Simulate 6 closes after onopen WITHOUT receiving any valid server message -> stops after 5 retries!
for (let i = 0; i < 6; i++) {
  const ws = createdWS[createdWS.length - 1];
  if (ws.onopen) ws.onopen();
  ws.onclose({ code: 1006 });
  if (queuedTimers.length > 0) {
    const fn = queuedTimers.shift();
    fn();
  }
}
assert.equal(createdWS.length - wsStartIdx, 6, 'must cap reconnects at 5 retries even if onopen fired');
assert.deepEqual(recordedDelays, [600, 1200, 2400, 4800, 8000], 'backoff must grow exponentially and cap at 8000ms');
const retryStatus = cRetry.findAll(n => 'data-gfw-rtc-status-text' in n.attributes)[0];
assert.equal(retryStatus.textContent, 'Disconnected');
instRetry.dispose();

// Terminal code 4409 stops immediately with 0 retries.
queuedTimers = [];
recordedDelays = [];
const cTerm = new MockNode('div');
const instTerm = defs[0].mount(cTerm, {
  id: 'term', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'term-1', state: 'active', wsUrl: 'wss://rtc.example.com/rtc/signal' }),
  destinations: {},
}, { open: () => {} });
cTerm.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
createdWS[createdWS.length - 1].onclose({ code: 4409 });
assert.equal(queuedTimers.length, 0, 'terminal close code 4409 must not schedule retry');
instTerm.dispose();
context.setTimeout = origSetTimeout;

// 5. JS signaling bounds & generation fences (js-inbound-size, js-signal-depth, js-pending-ice, js-signal-gen, js-poll-gen).
// 5a. js-inbound-size: direct wsUrl ignores inbound WS messages > 64 KiB.
const cBounds = new MockNode('div');
const instBounds = defs[0].mount(cBounds, {
  id: 'bounds', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'bounds-1', state: 'active', wsUrl: 'wss://rtc.example.com/rtc/signal' }),
  destinations: {},
}, { open: () => {} });
cBounds.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
const wsBounds = createdWS[createdWS.length - 1];
const pcsBeforeOversized = createdPCs.length;
wsBounds.onmessage({ data: JSON.stringify({
  type: 'join',
  payload: { id: 'p-oversized', name: 'x'.repeat(65600), order: 99 },
}) });
assert.equal(createdPCs.length, pcsBeforeOversized, 'inbound WS message > 64 KiB must be ignored');

// 5b. js-signal-depth: flooding > 64 signals for one peer bounds signalChain depth at 64.
wsBounds.onmessage({ data: JSON.stringify({
  type: 'snapshot',
  payload: { self: { id: 'me-b', order: 1 }, peers: [{ id: 'p-depth', name: 'Depth', order: 2 }] },
}) });
const pcDepth = createdPCs[createdPCs.length - 1];
// Set remoteDescription first so ICE signals go directly to addIceCandidate (isolating signalDepth from pendingIce).
wsBounds.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-depth', type: 'offer', data: { sdp: { type: 'offer', sdp: 'v=0' } } },
}) });
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.ok(pcDepth.remoteDescription, 'expected remoteDescription before depth flood');

let releaseFirstIce;
let firstIceIntercepted = false;
const origAddIce = pcDepth.addIceCandidate.bind(pcDepth);
pcDepth.addIceCandidate = async cand => {
  if (!firstIceIntercepted) {
    firstIceIntercepted = true;
    await new Promise(res => { releaseFirstIce = res; });
  }
  return origAddIce(cand);
};
for (let i = 0; i < 80; i++) {
  wsBounds.onmessage({ data: JSON.stringify({
    type: 'signal',
    payload: { from: 'p-depth', type: 'ice', data: { candidate: { candidate: 'depth-' + i } } },
  }) });
}
await new Promise(r => setImmediate(r));
assert.equal(typeof releaseFirstIce, 'function', 'first ICE signal must be awaiting inside signalChain');
releaseFirstIce();
for (let i = 0; i < 85; i++) await new Promise(r => setImmediate(r));
assert.equal(pcDepth.iceCandidates.length, 64, 'signalDepth must cap queued signals per peer at 64');

// 5c. js-pending-ice: flooding > 64 ICE candidates before remoteDescription caps pendingIce at 64.
wsBounds.onmessage({ data: JSON.stringify({
  type: 'join',
  payload: { id: 'p-icecap', name: 'IceCap', order: 3 },
}) });
const pcIce = createdPCs[createdPCs.length - 1];
assert.equal(pcIce.remoteDescription, null);
// Send in two batches of 40 (draining signalChain in between) so only MAX_PENDING_ICE=64 caps them.
for (let i = 0; i < 40; i++) {
  wsBounds.onmessage({ data: JSON.stringify({
    type: 'signal',
    payload: { from: 'p-icecap', type: 'ice', data: { candidate: { candidate: 'pre-a-' + i } } },
  }) });
}
for (let i = 0; i < 50; i++) await new Promise(r => setImmediate(r));
for (let i = 0; i < 40; i++) {
  wsBounds.onmessage({ data: JSON.stringify({
    type: 'signal',
    payload: { from: 'p-icecap', type: 'ice', data: { candidate: { candidate: 'pre-b-' + i } } },
  }) });
}
for (let i = 0; i < 50; i++) await new Promise(r => setImmediate(r));
wsBounds.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-icecap', type: 'offer', data: { sdp: { type: 'offer', sdp: 'v=0' } } },
}) });
for (let i = 0; i < 80; i++) await new Promise(r => setImmediate(r));
assert.equal(pcIce.iceCandidates.length, 64, 'pendingIce must be capped at 64 before remoteDescription');

// 5d. js-signal-gen: stale signal queued from generation 1 is ignored by handleSignal entry fence even when same peer ID exists in generation 2.
wsBounds.onmessage({ data: JSON.stringify({
  type: 'join',
  payload: { id: 'p-gen', name: 'GenPeer', order: 4 },
}) });
const pcGen1 = createdPCs[createdPCs.length - 1];
let releaseGen1Offer;
pcGen1.setRemoteDescription = () => new Promise(res => { releaseGen1Offer = res; });
wsBounds.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-gen', type: 'offer', data: { sdp: { type: 'offer', sdp: 'v=0' } } },
}) });
// Queue a second signal behind the stalled gen-1 offer so handleSignal(p, gen1) runs AFTER gen 2 starts.
wsBounds.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-gen', type: 'ice', data: { candidate: { candidate: 'stale-gen1-ice' } } },
}) });
await new Promise(r => setImmediate(r));
assert.equal(typeof releaseGen1Offer, 'function');

// Bump generation by switching session ID, rejoin, and re-add the SAME peer ID 'p-gen' in gen 2!
instBounds.update({
  id: 'bounds', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'bounds-2', state: 'active', wsUrl: 'wss://rtc.example.com/rtc/signal' }),
  destinations: {},
});
cBounds.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
const wsBoundsGen2 = createdWS[createdWS.length - 1];
wsBoundsGen2.onmessage({ data: JSON.stringify({
  type: 'snapshot',
  payload: { self: { id: 'me-b2', order: 1 }, peers: [{ id: 'p-gen', name: 'GenPeer2', order: 4 }] },
}) });
const pcGen2 = createdPCs[createdPCs.length - 1];
wsBoundsGen2.onmessage({ data: JSON.stringify({
  type: 'signal',
  payload: { from: 'p-gen', type: 'offer', data: { sdp: { type: 'offer', sdp: 'v=0' } } },
}) });
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(pcGen2.iceCandidates.length, 0);

// Now unblock gen-1 signal chain -> queued gen-1 ICE signal enters handleSignal(p, gen1) and MUST be ignored!
releaseGen1Offer();
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(pcGen2.iceCandidates.length, 0, 'stale gen-1 signal must not touch gen-2 peer with same ID');
instBounds.dispose();

// 5e. js-poll-gen: stale /_rtc/signal poll response resolving after generation bump is ignored even for same signalingSession.
let resolveStalePoll;
let interceptFirstPoll = true;
pollOverride = () => {
  if (interceptFirstPoll) {
    interceptFirstPoll = false;
    return new Promise(res => { resolveStalePoll = res; });
  }
  return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true, state: 'open', messages: [] }) });
};
const cPollGen = new MockNode('div');
const instPollGen = defs[0].mount(cPollGen, {
  id: 'pollgen', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'poll-gen-1', state: 'active', signalingSession: 'rtc-pollgen00001' }),
  destinations: {},
}, { open: () => {} });
cPollGen.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(typeof resolveStalePoll, 'function', 'expected pending gen-1 poll fetch');

// Switch session ID while keeping the SAME signalingSession, then rejoin so S.relaySession matches but S.generation bumped!
instPollGen.update({
  id: 'pollgen', name: 'gofastr.rtc/v1',
  payload: JSON.stringify({ id: 'poll-gen-2', state: 'active', signalingSession: 'rtc-pollgen00001' }),
  destinations: {},
});
cPollGen.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
const pcsBeforeStalePoll = createdPCs.length;

// Resolve stale gen-1 poll with terminal closed state + peer join -> MUST be ignored by gen fence!
resolveStalePoll({
  ok: true,
  type: 'basic',
  json: async () => ({
    ok: true,
    state: 'closed',
    closeCode: 4401,
    error: 'stale-poll-error',
    messages: [JSON.stringify({ type: 'join', payload: { id: 'stale-poll-peer', name: 'Stale', order: 9 } })],
  }),
});
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
const pollGenStatus = cPollGen.findAll(n => 'data-gfw-rtc-status-text' in n.attributes)[0];
const pollGenNotice = cPollGen.findAll(n => 'data-gfw-rtc-notice' in n.attributes)[0];
assert.notEqual(pollGenStatus.textContent, 'Disconnected', 'stale poll must not disconnect newer generation');
assert.notEqual(pollGenNotice.textContent, 'stale-poll-error', 'stale poll must not overwrite notice');
assert.equal(createdPCs.length, pcsBeforeStalePoll, 'stale poll messages must not add peers');
pollOverride = null;
instPollGen.dispose();

// 6. Security & bounds rejections in parsePayload (including credential query params & negative startedAt).
const badPayloads = [
  { id: '' },
  { id: '../bad' },
  { id: 'c1', startedAt: -1 },
  { id: 'c1', answeredAt: -2 },
  { id: 'c1', title: 'bad\ntitle' },
  { id: 'c1', room: 'a'.repeat(257) },
  { id: 'c1', participants: [{ id: 'u-1', name: 'bad\u0000name' }] },
  { id: 'c1', mode: 'invalid' },
  { id: 'c1', joinToken: 'a b' },
  { id: 'c1', kind: 'invalid' },
  { id: 'c1', state: 'invalid' },
  { id: 'c1', serverUrl: 'http://rtc.example.com' },
  { id: 'c1', serverUrl: 'https://user:pass@rtc.example.com' },
  { id: 'c1', wsUrl: 'ws://rtc.example.com/rtc/signal' },
  { id: 'c1', wsUrl: 'wss://user:pass@rtc.example.com/rtc/signal' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal?token=secret' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal?auth_token=secret' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal?apikey=secret' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal?api_key=secret' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal?foo=1;token=secret' },
  { id: 'c1', wsUrl: 'ws://localhost:8080/rtc/signal?token=secret' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal#frag' },
  { id: 'c1', wsUrl: 'https://rtc.example.com/rtc/signal' },
  { id: 'c1', wsUrl: 'javascript:alert(1)' },
  { id: 'c1', wsUrl: 'ws://localhost.evil.com/rtc/signal' },
  { id: 'c1', signalingSession: 'bad-123' },
  { id: 'c1', signalingSession: 'rtc-' },
  { id: 'c1', participants: Array.from({ length: 33 }, (_, i) => ({ id: 'u-' + i, name: 'P' })) },
  { id: 'c1', participants: [{ id: 'u-1', name: 'A' }, { id: 'u-1', name: 'B' }] },
];
// A join token joins without a tap, once in this browser.
const chosen = {
  id: 'call-auto', state: 'ringing', serverUrl: 'https://rtc.example.com',
  wsUrl: 'wss://rtc.example.com/rtc/signal?room=call-auto', joinToken: 'token-1',
};
const asComponent = session => ({ id: 'auto', name: 'gofastr.rtc/v1', payload: JSON.stringify(session), destinations: {} });
const settle = () => new Promise(r => setImmediate(r));
const gumBefore = gumCalls.length, wsBefore = createdWS.length;
const joins = () => {
  assert.equal(gumCalls.length - gumBefore, createdWS.length - wsBefore, 'a join uses the microphone and connects');
  return createdWS.length - wsBefore;
};
const part = name => autoBox.findAll(n => name in n.attributes)[0];
let autoBox = new MockNode('div');
let auto = defs[0].mount(autoBox, asComponent({ ...chosen, joinToken: 'token-0' }), { open: () => {} });
await settle();
assert.equal(joins(), 0, 'a slow answer to a tap on an earlier page must not join');
page('click');
auto.update(asComponent({ ...chosen, joinToken: 'token-00' }));
await settle();
assert.equal(joins(), 0, 'nor after a tap that sent no action');
page('gofastr:action');
auto.update(asComponent(chosen));
await settle();
assert.equal(joins(), 1, 'a new token joins');
assert.equal(part('data-gfw-rtc-status-text').textContent, 'Ringing\u2026');
auto.update(asComponent({ ...chosen, state: 'active' }));
await settle();
assert.equal(joins(), 1, 'an update must not join again');
part('data-gfw-rtc-hangup').dispatch('click');
auto.update(asComponent({ ...chosen, state: 'active', answeredAt: 5 }));
await settle();
assert.equal(joins(), 1, 'an update after Leave must not join');
auto.dispose();

autoBox = new MockNode('div');
auto = defs[0].mount(autoBox, asComponent({ ...chosen, state: 'active' }), { open: () => {} });
await settle();
assert.equal(joins(), 1, 'going back to a call the person left must not join');
const reloaded = { ...context, window: { __gofastrNative: window.__gofastrNative } };
reloaded.window.window = reloaded.window;
vm.runInNewContext(require('node:fs').readFileSync(process.env.RTC_JS_FILE, 'utf8'), reloaded);
reloaded.window.__gofastr_component_extension_definitions[0]
  .mount(new MockNode('div'), asComponent({ ...chosen, state: 'active' }), { open: () => {} }).dispose();
await settle();
assert.equal(joins(), 1, 'a reload must not join');
auto.update(asComponent({ ...chosen, state: 'active', joinToken: 'token-2' }));
await settle();
assert.equal(joins(), 2, "tapping the app's button again joins again");
auto.update(asComponent({ ...chosen, id: 'call-next', joinToken: 'token-3' }));
await settle();
assert.equal(joins(), 3, 'another call joins');
auto.update(asComponent(chosen));
await settle();
assert.equal(joins(), 3, 'going back to an earlier call must not join');
const incoming = { ...chosen, id: 'call-in', joinToken: '' };
auto.update(asComponent(incoming));
await settle();
assert.equal(joins(), 3, 'an incoming call waits for an answer');
part('data-gfw-rtc-hangup').dispatch('click');
auto.update(asComponent({ ...incoming, joinToken: 'token-1' }));
await settle();
assert.equal(joins(), 3, 'a declined call must not join with a used token');
auto.update(asComponent({ ...incoming, state: 'active', joinToken: 'token-4' }));
await settle();
assert.equal(joins(), 4, 'answering in the app joins the shown call');
document.visibilityState = 'hidden';
auto.update(asComponent({ ...chosen, id: 'call-hidden', joinToken: 'token-5' }));
document.visibilityState = 'visible';
auto.update(asComponent({ ...chosen, id: 'call-hidden', joinToken: 'token-5' }));
await settle();
assert.equal(joins(), 4, 'a call that opens in the background waits for a tap');
document.visibilityState = 'hidden';
page('visibilitychange');
document.visibilityState = 'visible';
page('visibilitychange');
auto.update(asComponent({ ...chosen, id: 'call-late', joinToken: 'token-6' }));
await settle();
assert.equal(joins(), 4, 'a slow answer to a tap must not join after the person left the page and came back');
page('gofastr:action');
auto.update(asComponent({ ...chosen, id: 'call-late', joinToken: 'token-6' }));
await settle();
assert.equal(joins(), 4, 'and that token is used up');
auto.update(asComponent({ ...chosen, id: 'call-late', joinToken: 'token-7' }));
await settle();
assert.equal(joins(), 5, 'the next tap joins');
const setItem = localStorage.setItem;
localStorage.setItem = () => { throw new Error('site data is blocked'); };
auto.update(asComponent({ ...chosen, id: 'call-private', joinToken: 'token-8' }));
await settle();
assert.equal(joins(), 5, 'a token that would work again after a reload must not join');
localStorage.setItem = setItem;
for (let i = 0; i < 70; i++) auto.update(asComponent({ ...chosen, id: 'call-many', joinToken: 'many-' + i }));
await settle();
const storedTokens = JSON.parse([...kept.values()][0]);
assert.equal(storedTokens.length, 64);
assert.equal(storedTokens[63], 'many-69', 'the newest tokens are the ones to remember');
auto.update(asComponent({ ...chosen, id: 'call-out', joinToken: '', outgoing: true }));
await settle();
assert.equal(part('data-gfw-rtc-status-text').textContent, 'Ready to Join', 'the person called, so nobody is calling them');
assert.equal(part('data-gfw-rtc-join').textContent, 'Join Call');
assert.equal(part('data-gfw-rtc-hangup').textContent, 'End');
for (const [code, said] of [[1000, 'You are no longer in this call'], [4410, 'This call has ended'], [4409, 'This call is full'],
  [4401, 'Sign in again to join this call'], [4403, 'You cannot join this call']]) {
  auto.update(asComponent({ ...chosen, id: 'call-close-' + code, state: 'active', joinToken: 'token-' + code }));
  await settle();
  const mic = createdTracks[createdTracks.length - 1];
  assert.equal(mic.stopped, false, 'the call must use the microphone');
  createdWS[createdWS.length - 1].onclose({ code });
  assert.equal(part('data-gfw-rtc-notice').textContent, said);
  assert.equal(mic.stopped, true, 'a closed call must release the microphone');
}
const asked = gumCalls.length;
part('data-gfw-rtc-camera').dispatch('click');
await settle();
assert.equal(gumCalls.length, asked, 'a closed call must not open the camera');

// The same when reconnecting gave up, when Go owns the connection, and for a
// camera that is still opening.
const over = async (id, session, close) => {
  auto.update(asComponent({ ...chosen, id, state: 'active', joinToken: 'over-' + id, ...session }));
  await settle();
  const mic = createdTracks[createdTracks.length - 1];
  assert.equal(mic.stopped, false, id + ' must use the microphone');
  await close();
  for (let i = 0; i < 5; i++) await settle();
  assert.equal(mic.stopped, true, id + ' must release the microphone');
};
const timers = [];
const realSetTimeout = context.setTimeout;
context.setTimeout = fn => timers.push(fn);
await over('gave-up', {}, () => {
  for (let i = 0; i < 6; i++) {
    createdWS[createdWS.length - 1].onclose({ code: 1006 });
    if (timers.length) timers.pop()();
  }
});
assert.match(part('data-gfw-rtc-notice').textContent, /reconnect limit reached/);
context.setTimeout = realSetTimeout;
const relayed = { signalingSession: 'rtc-0123456789abcdef', wsUrl: '' };
const reply = body => () => Promise.resolve({ ok: true, type: 'basic', json: async () => body });
const wait = ms => new Promise(r => setTimeout(r, ms));
for (const [id, body] of [['relay-closed', { ok: true, state: 'closed', closeCode: 4410 }], ['relay-gave-up', { ok: true, state: 'closed', closeCode: 1006 }],
  ['relay-lost', { ok: false, error: 'unknown signaling session' }]]) {
  pollOverride = reply({ ok: true, state: 'open' });
  await over(id, relayed, async () => { pollOverride = reply(body); await wait(200); });
}
// One lost request does not end a call whose media still works.
const ticks = [];
const realSetInterval = context.setInterval;
context.setInterval = (fn, ms) => { if (ms === 80) ticks.push(fn); return 0; };
const lost = () => Promise.reject(new Error('offline'));
pollOverride = reply({ ok: true, state: 'open' });
const polls = async n => { for (let i = 0; i < n; i++) { ticks[ticks.length - 1](); await settle(); await settle(); } };
await over('relay-blip', relayed, async () => {
  const mic = createdTracks[createdTracks.length - 1];
  const status = () => part('data-gfw-rtc-status-text').textContent;
  const before = status();
  pollOverride = lost;
  await polls(13);
  assert.equal(status(), before, 'one lost poll says nothing');
  await polls(13);
  assert.equal(status(), 'Reconnecting\u2026');
  pollOverride = reply({ ok: true, state: 'open' });
  await polls(13);
  assert.equal(status(), before, 'an answer goes on with the call');
  assert.equal(part('data-gfw-rtc-notice').textContent, '');
  pollOverride = lost;
  await polls(9 * 13 + 1);
  assert.equal(mic.stopped, false, 'the microphone stays on while it retries');
  await polls(20);
  assert.equal(status(), 'Disconnected');
});
context.setInterval = realSetInterval;
pollOverride = null;
let refuse;
connectOverride = () => new Promise(resolve => { refuse = resolve; });
await over('relay-refused', relayed, () => refuse({ ok: true, type: 'basic', json: async () => ({ ok: false, error: 'no such session' }) }));
connectOverride = null;
await over('camera', {}, async () => {
  let opened;
  gumOverride = () => new Promise(resolve => { opened = resolve; });
  part('data-gfw-rtc-camera').dispatch('click');
  await settle();
  createdWS[createdWS.length - 1].onclose({ code: 4410 });
  const camera = new MockTrack('video');
  opened(new MockMediaStream([camera]));
  await settle();
  gumOverride = null;
  assert.equal(camera.stopped, true, 'a camera that opens after the call closed must be stopped');
});
auto.dispose();

for (const bad of badPayloads) {
  assert.throws(() => defs[0].mount(new MockNode('div'), {
    id: 'bad', name: 'gofastr.rtc/v1', payload: JSON.stringify(bad), destinations: {},
  }, { open: () => {} }), 'expected reject: ' + JSON.stringify(bad));
}

instance.dispose();
assert.equal(container.children.length, 0);
assert.equal(createdTracks.every(t => t.stopped), true, 'all media tracks must be stopped on dispose');
})().catch(err => { console.error(err); process.exit(1); });
`
	// Windows can't pass this much text as an argument or a variable.
	dir := t.TempDir()
	file, adapter := filepath.Join(dir, "harness.cjs"), filepath.Join(dir, "rtc.js")
	if err := errors.Join(os.WriteFile(file, []byte(harness), 0o600), os.WriteFile(adapter, script, 0o600)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, file)
	cmd.Env = append(os.Environ(), "RTC_JS_FILE="+adapter)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("WebView adapter test: %v\n%s", err, output)
	}
}

func TestEmbeddedEngineJSSyntax(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}

	swiftRaw, err := os.ReadFile("GofastrRTC.swift")
	if err != nil {
		t.Fatal(err)
	}
	_, afterScript, ok := strings.Cut(string(swiftRaw), "<script>\n")
	if !ok {
		t.Fatal("missing <script> block in GofastrRTC.swift")
	}
	swiftJS, _, ok := strings.Cut(afterScript, "\n        </script>")
	if !ok {
		t.Fatal("missing </script> block in GofastrRTC.swift")
	}
	swiftJS = strings.ReplaceAll(swiftJS, `\(cfgJSON)`, `testConfig`)

	javaRaw, err := os.ReadFile("GofastrRTC.java")
	if err != nil {
		t.Fatal(err)
	}
	_, afterJavaScript, ok := strings.Cut(string(javaRaw), `+ "<script>"`)
	if !ok {
		t.Fatal("missing <script> block in GofastrRTC.java")
	}
	javaBlock, _, ok := strings.Cut(afterJavaScript, `</script></body></html>";`)
	if !ok {
		t.Fatal("missing </script> block in GofastrRTC.java")
	}
	var javaJS strings.Builder
	for _, line := range strings.Split(javaBlock, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, `+ "`) {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, `+ "`)
		trimmed = strings.TrimSuffix(trimmed, `"`)
		trimmed = strings.ReplaceAll(trimmed, `" + cfgJson + "`, `testConfig`)
		trimmed = strings.ReplaceAll(trimmed, `\"`, `"`)
		javaJS.WriteString(trimmed)
		javaJS.WriteByte('\n')
	}

	checkScript := `'use strict';
const vm = require('node:vm');
new vm.Script(process.env.SWIFT_JS, { filename: 'GofastrRTC.swift.js' });
new vm.Script(process.env.JAVA_JS, { filename: 'GofastrRTC.java.js' });

// Signaling may start only after the page has loaded and the microphone has
// settled. Each engine says so once.
const element = () => ({ style: {}, append() {}, remove() {}, replaceChildren() {}, play: () => Promise.resolve() });
const settle = () => new Promise(resolve => setTimeout(resolve, 5));
async function readyMessages(code, testConfig, close, notice) {
  const posted = [], sockets = [], timers = [];
  let allow;
  const context = {
    testConfig, console, clearTimeout() {}, setTimeout: fn => timers.push(fn), setInterval: () => 0, clearInterval() {}, Uint8Array,
    MediaStream: class { constructor() { this.t = []; } getTracks() { return this.t; } getVideoTracks() { return []; }
      getAudioTracks() { return this.t; } addTrack(x) { this.t.push(x); } removeTrack() {} },
    document: { getElementById: element, createElement: element },
    navigator: { mediaDevices: { getUserMedia: () => new Promise(resolve => { allow = resolve; }) } },
    webkit: { messageHandlers: { gofastrRTC: { postMessage: m => posted.push(m) }, gofastrRTCSignal: { postMessage() {} } } },
    WebSocket: class { constructor() { sockets.push(this); } close() {} send() {} },
    GofastrRTCBridge: { postState: raw => posted.push(JSON.parse(raw)), sendSignal() {} },
  };
  context.window = context;
  vm.runInNewContext(code, context);
  await settle();
  const before = posted.filter(m => m.engineReady).length;
  let stopped = 0;
  const mic = { enabled: true, kind: 'audio', stop() { stopped++; } };
  allow({ getTracks: () => [mic], getAudioTracks: () => [mic], getVideoTracks: () => [] });
  await settle();
  const ready = posted.filter(m => m.engineReady).length;
  // The call page must let go of the microphone when the room closes the call.
  allow = null;
  close(context.__gofastrRTC, sockets, timers);
  const last = posted.filter(m => m.phase).pop();
  // Not awaited: a camera that was asked for never answers here.
  void context.__gofastrRTC.setCamera(true, 1);
  await settle();
  if (stopped !== 1 || last.phase !== 'disconnected' || !notice.test(last.notice) || !last.localMuted || allow) {
    throw new Error('closed call: stopped ' + stopped + ' ' + JSON.stringify(last) + (allow ? ' and opened the camera' : ''));
  }
  return [before, ready];
}
(async () => {
  for (const [name, code] of [['Swift', process.env.SWIFT_JS], ['Java', process.env.JAVA_JS]]) {
    for (const [how, config, close, notice] of [
      ['Go, room closed', { useGoSignaling: true }, rtc => rtc.onGoSignalState({ state: 'closed', closeCode: 4410 }), /^This call has ended$/],
      ['Go, gave up', { useGoSignaling: true }, rtc => rtc.onGoSignalState({ state: 'closed', closeCode: 1006, error: 'Gave up' }), /^Gave up$/],
      ['socket, room closed', { wsUrl: 'wss://rtc.example.com' }, (_, sockets) => sockets[0].onclose({ code: 4410 }), /^This call has ended$/],
      ['socket, gave up', { wsUrl: 'wss://rtc.example.com' }, (_, sockets, timers) => {
        for (let i = 0; i < 6; i++) {
          sockets[sockets.length - 1].onclose({ code: 1006 });
          if (i < 5) timers.pop()();
        }
      }, /reconnect limit reached/],
    ]) {
      try {
        const [before, after] = await readyMessages(code, config, close, notice);
        if (before !== 0 || after !== 1) throw new Error('reported ready ' + before + ' times before the microphone and ' + after + ' in all');
      } catch (err) {
        throw new Error(name + ' engine, ' + how + ': ' + err.message);
      }
    }
  }
  console.log('checked');
})().catch(err => { console.error(err); process.exit(1); });
`
	cmd := exec.Command(node, "-e", checkScript)
	cmd.Env = append(os.Environ(), "SWIFT_JS="+swiftJS, "JAVA_JS="+javaJS.String())
	// Node exits with 0 when it runs out of work before the last check.
	if output, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(output), "checked") {
		t.Fatalf("embedded JS check failed: %v\n%s", err, output)
	}
}

// The native stages don't run here, so these lines are checked in the source.
// Each one keeps the microphone closed until the person asks for it.
func TestNativeStagesGuardTheMicrophone(t *testing.T) {
	java, swift := "GofastrRTC.java", "GofastrRTC.swift"
	activity := filepath.Join("..", "..", "render", "android", "GofastrActivity.java")
	app := filepath.Join("..", "..", "render", "ios", "GofastrNative.swift")
	web := filepath.Join("..", "..", "render", "webview", "webview.js")
	for _, c := range []struct{ file, after, want, why string }{
		{web, "const completeResponse = async (root, state, kind, requestId, extra) => {", "if (kind === 'action') document.dispatchEvent(new CustomEvent('gofastr:action'));", "the stage hears of every action"},
		{java, "private void takeJoinToken() {", "if (core.takeJoinToken(resumed && !host.leftSinceAction())) {", "joins only while the app is in front since the tap"},
		{java, "public void suspend() {", "resumed = false;", "a paused stage does not join"},
		{java, "if (resumed) {\ntakeJoinToken();\n} else {", "host.post(this::takeJoinToken);", "a stage that opens while paused uses the token up"},
		{java, `if (!res.optBoolean("ok", false)) {`, `closed.put("state", "closed");`, "a lost connection releases the microphone"},
		{java, `closed.put("state", "closed");`, "evalEngine(\"window.__gofastrRTC && window.__gofastrRTC.onGoSignalState(\"\n+ RTCCore.escapeJSONForScript(closed.toString()) + \");\");", "and the call page hears of it"},
		{activity, "private boolean appVisible;", "private boolean leftSinceAction=true;", "a new activity is one the person came back to"},
		{activity, "@Override public boolean leftSinceAction()", "{ return leftSinceAction; }", "extensions can ask"},
		{activity, "protected void onPause() {", "leftSinceAction=true;", "a pause is remembered"},
		{activity, "Long orientationReceipt,Runnable settledAccepted) {", `if("action".equals(kind))leftSinceAction=!foreground;`, "the next tap starts over"},
		{swift, "private func joinWithToken() {", "core.takeJoinToken(visible: UIApplication.shared.applicationState != .background && !MobileComponentExtensions.leftSinceAction)", "joins only if the app stayed open since the tap"},
		{swift, "if !res.ok {", `postSignalState(["state": "closed", "error": res.error ?? ""], to: wv)`, "a lost connection releases the microphone"},
		{app, "UIApplication.didEnterBackgroundNotification", "MobileComponentExtensions.leftSinceAction = true", "the background is remembered"},
		{app, "guard !navigationBlocked, !listLoading, !modalBlocking else", "MobileComponentExtensions.leftSinceAction = false", "the next tap starts over"},
	} {
		raw, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for line := range strings.Lines(string(raw)) {
			lines = append(lines, strings.TrimSpace(line))
		}
		_, body, ok := strings.Cut(strings.Join(lines, "\n"), c.after)
		if !ok {
			t.Errorf("%s: %q is gone", c.file, c.after)
			continue
		}
		if !strings.Contains(body[:min(len(body), 700)], c.want) {
			t.Errorf("%s: %q must follow %q: %s", c.file, c.want, c.after, c.why)
		}
	}
}
