package rtc_test

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
const fetch = (url, opts) => {
  fetchCalls.push({ url, opts });
  const body = JSON.parse(opts.body);
  if (body.op === 'connect') {
    return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true, state: 'open' }) });
  }
  if (body.op === 'poll') {
    const msgs = pollMessagesQueue.splice(0);
    return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true, state: 'open', messages: msgs }) });
  }
  return Promise.resolve({ ok: true, type: 'basic', json: async () => ({ ok: true }) });
};

const document = { createElement: tag => new MockNode(tag) };
const window = {};
const context = vm.createContext({
  window, document, navigator, fetch, TextEncoder, URL,
  WebSocket: MockWebSocket,
  RTCPeerConnection: MockRTCPeerConnection,
  MediaStream: MockMediaStream,
  JSON, Set, Map, Object, Array, Boolean, Number, String, Error, Promise, Math, Date,
  setTimeout, clearTimeout, setInterval, clearInterval,
});
window.window = window;
vm.runInContext(process.env.RTC_JS, context);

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

// Destination check before open(eventKey): clicking End All when end_all_call is missing from destinations must NOT emit!
endAllBtn.dispatch('click');
assert.deepEqual(emitted, [], 'missing destination must not call open(eventKey)');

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

// 4. Terminal close code (4409) and bounded retries (NOT reset blindly on onopen!).
const cRetry = new MockNode('div');
const origSetTimeout = context.setTimeout;
let queuedTimers = [];
context.setTimeout = (fn) => { queuedTimers.push(fn); return queuedTimers.length; };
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
const retryStatus = cRetry.findAll(n => 'data-gfw-rtc-status-text' in n.attributes)[0];
assert.equal(retryStatus.textContent, 'Disconnected');
instRetry.dispose();

// Terminal code 4409 stops immediately with 0 retries.
queuedTimers = [];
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

// 5. Security & bounds rejections in parsePayload (including credential query params & negative startedAt).
const badPayloads = [
  { id: '' },
  { id: '../bad' },
  { id: 'c1', startedAt: -1 },
  { id: 'c1', answeredAt: -2 },
  { id: 'c1', title: 'bad\ntitle' },
  { id: 'c1', room: 'a'.repeat(257) },
  { id: 'c1', participants: [{ id: 'u-1', name: 'bad\u0000name' }] },
  { id: 'c1', mode: 'invalid' },
  { id: 'c1', kind: 'invalid' },
  { id: 'c1', state: 'invalid' },
  { id: 'c1', serverUrl: 'http://rtc.example.com' },
  { id: 'c1', serverUrl: 'https://user:pass@rtc.example.com' },
  { id: 'c1', wsUrl: 'ws://rtc.example.com/rtc/signal' },
  { id: 'c1', wsUrl: 'wss://user:pass@rtc.example.com/rtc/signal' },
  { id: 'c1', wsUrl: 'wss://rtc.example.com/rtc/signal?token=secret' },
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
	cmd := exec.Command(node, "-e", harness)
	cmd.Env = append(os.Environ(), "RTC_JS="+string(script))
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
	swiftJS = strings.ReplaceAll(swiftJS, `\(cfgJSON)`, `{}`)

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
		trimmed = strings.ReplaceAll(trimmed, `" + cfgJson + "`, `{}`)
		trimmed = strings.ReplaceAll(trimmed, `\"`, `"`)
		javaJS.WriteString(trimmed)
		javaJS.WriteByte('\n')
	}

	checkScript := `'use strict';
const vm = require('node:vm');
new vm.Script(process.env.SWIFT_JS, { filename: 'GofastrRTC.swift.js' });
new vm.Script(process.env.JAVA_JS, { filename: 'GofastrRTC.java.js' });
`
	cmd := exec.Command(node, "-e", checkScript)
	cmd.Env = append(os.Environ(), "SWIFT_JS="+swiftJS, "JAVA_JS="+javaJS.String())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("embedded JS syntax check failed: %v\n%s", err, output)
	}
}
