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

func TestContract(t *testing.T) {
	definition := rtc.Definition()
	extensiontest.Check(t, definition)
	if problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint: %v", problems)
	}
	m := definition.Manifest
	mustErrIf(t, m.Name != rtc.Name || m.Kind != extension.ComponentKind || m.API != extension.APIVersion || !m.HasIOS() || m.Android == nil || !m.HasWebView() ||
		!slices.Equal(m.IOS.Bind, []string{"rtcbind"}) || !slices.Equal(m.Android.Bind, []string{"rtcbind"}),
		"manifest = %+v", m)
	for _, key := range []string{"NSMicrophoneUsageDescription", "NSCameraUsageDescription"} {
		mustErrIf(t, m.IOS.UsageDescriptions[key] == "", "ios usageDescriptions missing %s", key)
	}
	for _, perm := range []string{"android.permission.RECORD_AUDIO", "android.permission.CAMERA", "android.permission.MODIFY_AUDIO_SETTINGS", "android.permission.INTERNET"} {
		if !slices.Contains(m.Android.Permissions, perm) {
			t.Fatalf("android permissions %v missing %s", m.Android.Permissions, perm)
		}
	}
	for _, src := range []string{"RTCCore.java", "GofastrRTC.java"} {
		if !slices.Contains(m.Android.Sources, src) {
			t.Fatalf("android sources %v missing %s", m.Android.Sources, src)
		}
	}
}

func TestBuildSignalWSURL(t *testing.T) {
	const srv = "https://rtc.example.com"
	for _, tc := range []struct{ name, serverURL, signalPath, want string }{
		{"https to wss with default path", srv, "", "wss://rtc.example.com/rtc/signal"},
		{"https with room query", srv + "/app/", "/rtc/signal?room=call-42", "wss://rtc.example.com/rtc/signal?room=call-42"},
		{"strips fragment from signalPath", srv, "/rtc/signal?room=call-42#frag", "wss://rtc.example.com/rtc/signal?room=call-42"},
		{"strips fragment from serverURL", srv + "#ignore", "/rtc/signal", "wss://rtc.example.com/rtc/signal"},
		{"http loopback to ws", "http://127.0.0.1:8080", "/rtc/signal?room=huddle-1", "ws://127.0.0.1:8080/rtc/signal?room=huddle-1"},
		{"ipv6 loopback", "http://[::1]:9000", "/rtc/signal", "ws://[::1]:9000/rtc/signal"},
		{"wss preserved", "wss://rtc.example.com:8443", "/rtc/signal?room=r1", "wss://rtc.example.com:8443/rtc/signal?room=r1"},
		{"ws loopback preserved", "ws://localhost:8080", "/rtc/signal?room=r1", "ws://localhost:8080/rtc/signal?room=r1"},
		{"non-loopback http rejected", "http://rtc.example.com", "/rtc/signal?room=r1", ""},
		{"non-loopback ws rejected", "ws://rtc.example.com:8080", "/rtc/signal?room=r1", ""},
		{"spoofed loopback http rejected", "http://localhost.evil.com", "/rtc/signal?room=r1", ""},
		{"empty serverURL rejected", "", "", ""},
		{"userinfo rejected", "https://user:pass@rtc.example.com", "", ""},
		{"ftp scheme rejected", "ftp://rtc.example.com", "", ""},
		{"file scheme rejected", "file:///etc/passwd", "", ""},
		{"javascript scheme rejected", "javascript:alert(1)", "", ""},
		{"empty hostname rejected", "https:///rtc/signal", "", ""},
		{"port-only empty hostname rejected", "https://:443", "", ""},
		{"zero port rejected", "https://rtc.example.com:0", "", ""},
		{"port > 65535 rejected", "https://rtc.example.com:99999", "", ""},
		{"whitespace in serverURL rejected", "https://rtc.example.com /path", "", ""},
		{"control char in serverURL rejected", "https://rtc.example.com/\x00", "", ""},
		{"invalid utf8 in serverURL rejected", "https://rtc.example.com/" + string([]byte{0xff, 0xfe}), "", ""},
		{"backslash in serverURL rejected", `https://evil.com\@localhost`, "", ""},
		{"whitespace in signalPath rejected", srv, "/rtc/sig nal", ""},
		{"control char in signalPath rejected", srv, "/rtc/signal\r\n", ""},
		{"backslash in signalPath rejected", srv, `/rtc\signal`, ""},
		{"invalid utf8 in signalPath rejected", srv, "/rtc/" + string([]byte{0xff}), ""},
		{"oversized serverURL rejected", srv + "/" + strings.Repeat("a", rtc.MaxURLBytes), "/rtc/signal", ""},
		{"oversized signalPath rejected", srv, "/" + strings.Repeat("a", rtc.MaxURLBytes), ""},
		{"absolute signalPath host hijack rejected", srv, "https://evil.example.com/steal", ""},
		{"scheme-relative signalPath hijack rejected", srv, "//evil.example.com/steal", ""},
		{"credential query token in signalPath rejected", srv, "/rtc/signal?room=r1&token=secret", ""},
		{"credential query access_token in signalPath rejected", srv, "/rtc/signal?access_token=secret", ""},
		{"credential query auth in serverURL rejected", srv + "?auth=secret", "/rtc/signal", ""},
		{"credential query key rejected", srv, "/rtc/signal?KEY=abc", ""},
		{"credential query secret rejected", srv, "/rtc/signal?secret=abc", ""},
		{"credential query password rejected", srv, "/rtc/signal?password=abc", ""},
		{"credential query jwt rejected", srv, "/rtc/signal?jwt=abc", ""},
		{"credential query session rejected", srv, "/rtc/signal?session=abc", ""},
		{"credential query bearer rejected", srv, "/rtc/signal?bearer=abc", ""},
		{"semicolon query separator rejected", srv, "/rtc/signal?room=r1;token=abc", ""},
		{"semicolon credential query foo=1;token=secret rejected", "https://example.com", "/rtc/signal?foo=1;token=secret", ""},
		{"credential query auth_token rejected", srv, "/rtc/signal?auth_token=abc", ""},
		{"credential query apikey rejected", srv, "/rtc/signal?apikey=abc", ""},
		{"credential query api_key rejected", srv, "/rtc/signal?api_key=abc", ""},
		{"clean multi-param non-credential query accepted", "https://example.com", "/rtc/signal?room=call-1&region=us", "wss://example.com/rtc/signal?room=call-1&region=us"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rtc.BuildSignalWSURL(tc.serverURL, tc.signalPath); got != tc.want {
				t.Fatalf("BuildSignalWSURL(%q, %q) = %q, want %q", tc.serverURL, tc.signalPath, got, tc.want)
			}
		})
	}
}

func TestBlockRoundTripAndDestinations(t *testing.T) {
	wsURL := rtc.BuildSignalWSURL("https://rtc.example.com", "/rtc/signal?room=huddle-7")
	sigSession, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL, AuthToken: "secret-bearer-token"})
	mustErrf(t, err, "RegisterSignaling")
	defer closeSig()
	session := rtc.Session{
		ID: "call-7", Room: "huddle-7", Title: "Design Review", Mode: rtc.ModeHuddle, Kind: rtc.KindVideo, State: rtc.StateActive,
		StartedAt: 1730000000, AnsweredAt: 1730000005, ViewerID: "u-1", ViewerName: "Alex Rivera", CanEndAll: true,
		ConnectionLabel: "Live", ServerURL: "https://rtc.example.com", WSURL: wsURL, SignalingSession: sigSession,
		StartVideo: true, ScreenShare: true, MicrophoneChoice: true, LeaveEvent: "leave_call", EndAllEvent: "end_all_call",
		Participants: []rtc.Participant{{ID: "u-1", Name: "Alex Rivera", JoinedAt: 1730000000}, {ID: "u-2", Name: "Sam Chen", JoinedAt: 1730000004}},
	}
	destinations := map[string]string{"leave_call": "/calls/7/leave", "end_all_call": "/calls/7/end"}
	component, err := rtc.Block("call_stage", session, destinations)
	mustErrf(t, err, "Block")
	for _, forbidden := range []string{"secret-bearer-token", "authToken", "signalUrl", "leaveActionId", "endAllActionId"} {
		mustErrIf(t, strings.Contains(component.Payload, forbidden), "payload leaked forbidden token/key %q: %s", forbidden, component.Payload)
	}
	registry, err := extension.New(rtc.Definition())
	mustErrf(t, err, "extension.New")
	mustErrf(t, registry.ValidateComponent(component), "ValidateComponent")
	var decoded rtc.Session
	if err := extension.DecodeComponent(component.Payload, &decoded); err != nil || !reflect.DeepEqual(decoded, session) || !reflect.DeepEqual(component.Destinations, destinations) {
		t.Fatalf("round trip mismatch: err=%v decoded=%#v dests=%v", err, decoded, component.Destinations)
	}
	for _, extra := range []string{`,"injected":true`, `,"signalUrl":"/rtc/signal"`, `,"leaveActionId":"a"`, `,"endAllActionId":"b"`, `,"authToken":"tok"`} {
		unknown := component
		unknown.Payload = strings.Replace(component.Payload, `"id":"call-7"`, `"id":"call-7"`+extra, 1)
		if err := registry.ValidateComponent(unknown); err == nil {
			t.Fatalf("unknown payload field %s accepted", extra)
		}
	}
	for _, badID := range []string{"", ".", "..", "../bad", "bad id", strings.Repeat("a", 129)} {
		if _, err := rtc.Block(badID, session, destinations); err == nil {
			t.Fatalf("Block accepted invalid id %q", badID)
		}
		badComp := component
		badComp.ID = badID
		if err := rtc.Definition().ValidateComponent(badComp); err == nil {
			t.Fatalf("ValidateComponent accepted invalid id %q", badID)
		}
	}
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
	if _, err := rtc.Block("call_stage", session, map[string]string{"end_all_call": "/calls/7/end"}); err == nil {
		t.Fatal("Block accepted missing leaveEvent destination")
	}
	for _, badDest := range []map[string]string{
		{"end_all_call": "/calls/7/end"},
		{"leave_call": "/calls/7/leave"},
		{"leave_call": "/calls/7/leave", "end_all_call": "/calls/7/end", "extra": "/other"},
		{"leave_call": "/calls/7/leave", "end_all_call": "/calls/7/end", "../bad": "/x"},
		{"leave_call": "", "end_all_call": "/calls/7/end"},
	} {
		c := component
		c.Destinations = badDest
		if err := registry.ValidateComponent(c); err == nil {
			t.Fatalf("accepted bad destinations %v", badDest)
		}
	}
	exactRoute := "/" + strings.Repeat("a", rtc.MaxDestinationRoute-1)
	if _, err := rtc.Block("call_stage", session, map[string]string{"leave_call": exactRoute, "end_all_call": "/calls/7/end"}); err != nil {
		t.Fatalf("exact max destination route rejected: %v", err)
	}
	if _, err := rtc.Block("call_stage", session, map[string]string{"leave_call": exactRoute + "x", "end_all_call": "/calls/7/end"}); err == nil {
		t.Fatal("oversized destination route accepted")
	}
	renamed := component
	renamed.Name = "gofastr.other/v1"
	if err := rtc.Definition().ValidateComponent(renamed); err == nil {
		t.Fatal("foreign component name accepted")
	}
	plain, err := rtc.Block("stage", rtc.Session{ID: "offline-1", OfflineMode: true}, nil)
	mustErrf(t, err, "minimal Block")
	mustErrIf(t, strings.Contains(plain.Payload, "screenShare") || strings.Contains(plain.Payload, "microphoneChoice"), "sharing and the microphone choice must be off unless the app asks: %s", plain.Payload)
	mustErrIf(t, !strings.Contains(component.Payload, `"screenShare":true`), "payload lacks screenShare: %s", component.Payload)
	notBool := component
	notBool.Payload = strings.Replace(component.Payload, `"screenShare":true`, `"screenShare":"yes"`, 1)
	mustErrIf(t, registry.ValidateComponent(notBool) == nil, "a screenShare that is not a boolean was accepted")
	mustErrIf(t, rtc.MaxScreenShareEdge != 1280 || rtc.MaxScreenShareFPS != 8 || rtc.MaxScreenShareFrameBytes != 512<<10, "screen share limits changed without the adapters")
}

func TestBlockWithActionsValidationAndBackwardsCompatibility(t *testing.T) {
	session := rtc.Session{ID: "call-act", Room: "room-act", Title: "Action Call", Mode: rtc.ModeHuddle, Kind: rtc.KindAudio, State: rtc.StateActive, LeaveEvent: "leave_call", EndAllEvent: "end_all_call"}
	registry, err := extension.New(rtc.Definition())
	mustErrf(t, err, "extension.New")
	actions := map[string]string{"leave_call": "leave_action", "end_all_call": "end_all_action"}
	comp, err := rtc.BlockWithActions("call_stage", session, nil, actions)
	mustErrIf(t, err != nil || registry.ValidateComponent(comp) != nil || comp.Destinations != nil || !reflect.DeepEqual(comp.Actions, actions),
		"BlockWithActions(actions only) failed: err=%v comp=%+v", err, comp)
	actions["leave_call"] = "mutated"
	mustErrIf(t, comp.Actions["leave_call"] != "leave_action", "BlockWithActions did not clone actions map")
	if mixed, err := rtc.BlockWithActions("call_stage", session, map[string]string{"end_all_call": "/calls/end"}, map[string]string{"leave_call": "leave_action"}); err != nil || registry.ValidateComponent(mixed) != nil {
		t.Fatalf("BlockWithActions(mixed) failed: %v", err)
	}
	if legacy, err := rtc.Block("call_stage", session, map[string]string{"leave_call": "/calls/leave", "end_all_call": "/calls/end"}); err != nil || legacy.Actions != nil {
		t.Fatalf("Block legacy failed: err=%v actions=%v", err, legacy.Actions)
	}
	for _, tc := range []struct {
		name         string
		destinations map[string]string
		actions      map[string]string
	}{
		{"leave bound in both", map[string]string{"leave_call": "/calls/leave", "end_all_call": "/calls/end"}, map[string]string{"leave_call": "leave_action"}},
		{"endAll bound in both", map[string]string{"end_all_call": "/calls/end"}, map[string]string{"leave_call": "leave_action", "end_all_call": "end_action"}},
		{"missing endAll", nil, map[string]string{"leave_call": "leave_action"}},
		{"missing leave", nil, map[string]string{"end_all_call": "end_action"}},
		{"extra unreferenced action key", nil, map[string]string{"leave_call": "leave_action", "end_all_call": "end_action", "extra": "extra_action"}},
		{"empty action id", nil, map[string]string{"leave_call": "", "end_all_call": "end_action"}},
		{"unsafe action id", nil, map[string]string{"leave_call": "../bad", "end_all_call": "end_action"}},
		{"unsafe action key", nil, map[string]string{"leave_call": "leave_action", "end_all_call": "end_action", "../bad": "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := rtc.BlockWithActions("call_stage", session, tc.destinations, tc.actions); err == nil {
				t.Fatalf("BlockWithActions accepted %s", tc.name)
			}
			tampered := comp
			tampered.Destinations, tampered.Actions = tc.destinations, tc.actions
			if err := registry.ValidateComponent(tampered); err == nil {
				t.Fatalf("ValidateComponent accepted %s", tc.name)
			}
		})
	}
}

func TestValidateComponentSessionPayloads(t *testing.T) {
	validate := rtc.Definition().ValidateComponent
	mk := func(s rtc.Session) extension.Component {
		data, err := json.Marshal(s)
		mustErrf(t, err, "json.Marshal")
		return extension.Component{ID: "call_stage", Name: rtc.Name, Payload: string(data)}
	}
	tooMany := make([]rtc.Participant, rtc.MaxParticipants+1)
	for i := range tooMany {
		tooMany[i] = rtc.Participant{ID: fmt.Sprintf("u-%d", i), Name: "Member"}
	}
	for name, comp := range map[string]extension.Component{
		"empty session id":           mk(rtc.Session{ID: ""}),
		"traversal session id":       mk(rtc.Session{ID: "../bad"}),
		"remote plaintext wsUrl":     mk(rtc.Session{ID: "call-1", WSURL: "ws://remote.example.com/rtc/signal"}),
		"credential query wsUrl":     mk(rtc.Session{ID: "call-1", WSURL: "wss://example.com/rtc/signal?foo=1;token=secret"}),
		"oversized participants":     mk(rtc.Session{ID: "call-1", Participants: tooMany}),
		"remote plaintext serverUrl": mk(rtc.Session{ID: "call-1", ServerURL: "http://remote.example.com"}),
		"bad signalingSession":       mk(rtc.Session{ID: "call-1", SignalingSession: "bad-session"}),
	} {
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
			ID: "call-1", Room: "room-1", Title: "Standup", Mode: rtc.ModeDirect, Kind: rtc.KindAudio, State: rtc.StateActive,
			ViewerID: "viewer-1", ViewerName: "Alex", ConnectionLabel: "Live",
			ServerURL: "https://rtc.example.com", WSURL: "wss://rtc.example.com/rtc/signal?room=room-1",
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
			s.Participants = []rtc.Participant{{ID: "u-1", Name: "One"}, {ID: "u-1", Name: "Two"}}
		},
		"unsafe participant id":         func(s *rtc.Session) { s.Participants = []rtc.Participant{{ID: "../bad", Name: "Bad"}} },
		"participant control name":      func(s *rtc.Session) { s.Participants = []rtc.Participant{{ID: "u-1", Name: "Bad\nName"}} },
		"participant negative joinedAt": func(s *rtc.Session) { s.Participants = []rtc.Participant{{ID: "u-1", Name: "One", JoinedAt: -5}} },
	} {
		t.Run(name, func(t *testing.T) {
			s := base()
			mutate(&s)
			if err := rtc.Validate(s); err == nil {
				t.Fatalf("expected validation error for %s", name)
			}
		})
	}
	for _, pair := range [][2]string{
		{"http://127.0.0.1:8080", "ws://127.0.0.1:8080/rtc/signal?room=r1"},
		{"http://localhost:3000", "ws://localhost:3000/rtc/signal"},
		{"http://[::1]:8080", "ws://[::1]:8080/rtc/signal"},
		{"https://rtc.example.com", "wss://rtc.example.com/rtc/signal?room=r1"},
		{"https://example.com", "wss://example.com/rtc/signal?room=call-1&region=us"},
	} {
		s := base()
		s.ServerURL, s.WSURL = pair[0], pair[1]
		if err := rtc.Validate(s); err != nil {
			t.Fatalf("expected valid URLs %v, got %v", pair, err)
		}
	}
	exact := base()
	exact.ID, exact.Room, exact.Title = strings.Repeat("a", rtc.MaxIDBytes), strings.Repeat("r", rtc.MaxRoomBytes), strings.Repeat("t", rtc.MaxTitleBytes)
	exact.ViewerID, exact.ViewerName, exact.ConnectionLabel = strings.Repeat("v", rtc.MaxIDBytes), strings.Repeat("n", rtc.MaxNameBytes), strings.Repeat("c", rtc.MaxLabelBytes)
	exact.SignalingSession = "rtc-0123456789abcdef"
	exact.Participants = make([]rtc.Participant, rtc.MaxParticipants)
	for i := range exact.Participants {
		exact.Participants[i] = rtc.Participant{ID: fmt.Sprintf("u-%d", i), Name: fmt.Sprintf("Member %d", i)}
	}
	if err := rtc.Validate(exact); err != nil {
		t.Fatalf("expected exact boundary session to succeed, got %v", err)
	}
}

type testWSConn struct {
	rw *bufio.ReadWriter
	c  io.Closer
}

func computeTestAccept(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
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
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", computeTestAccept(key))
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &testWSConn{rw: rw, c: conn}, nil
}

func (w *testWSConn) writeFrame(fin bool, opcode byte, payload []byte) error {
	b0 := opcode & 0x0F
	if fin {
		b0 |= 0x80
	}
	hdr := []byte{b0}
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 65535:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(append(hdr, 127), ext[:]...)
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
	return hdr[0] & 0x0F, payload, nil
}

type pollSnap struct {
	OK        bool     `json:"ok"`
	State     string   `json:"state"`
	CloseCode int      `json:"closeCode"`
	Messages  []string `json:"messages"`
}

func pollUntil(d time.Duration, poll func() string, stop func(pollSnap) bool) pollSnap {
	var last pollSnap
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		var p pollSnap
		_ = json.Unmarshal([]byte(poll()), &p)
		last = p
		if stop(p) {
			return p
		}
	}
	return last
}

func TestSignalingAndWSClient(t *testing.T) {
	defer rtc.SetTestReconnectDelay(10 * time.Millisecond)()
	for _, cfg := range []rtc.SignalingConfig{
		{WSURL: "ws://127.0.0.1:8080/rtc/signal", AuthToken: "secret-tok"},
		{WSURL: "wss://rtc.example.com/rtc/signal", AuthToken: "bad\r\nheader"},
		{WSURL: "wss://rtc.example.com/rtc/signal?token=leaked"},
	} {
		if _, _, err := rtc.RegisterSignaling(cfg); err == nil {
			t.Fatalf("RegisterSignaling accepted invalid config %+v", cfg)
		}
	}
	var closers []func()
	defer func() {
		for _, fn := range closers {
			fn()
		}
	}()
	for i := 0; i < rtc.MaxActiveSignalingSessions; i++ {
		_, c, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "wss://rtc.example.com/rtc/signal"})
		mustErrf(t, err, "register %d", i)
		closers = append(closers, c)
	}
	if _, _, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "wss://rtc.example.com/rtc/signal"}); err == nil {
		t.Fatal("expected MaxActiveSignalingSessions rejection")
	}
	for _, fn := range closers {
		fn()
		fn()
	}
	closers = nil
	var gotAuth, gotRawQuery atomic.Value
	var gotPong atomic.Bool
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		gotRawQuery.Store(r.URL.RawQuery)
		ws, err := upgradeTestWS(w, r)
		if err != nil {
			return
		}
		defer ws.c.Close()
		_ = ws.writeFrame(true, 0x9, []byte("ping-1"))
		_ = ws.writeFrame(false, 0x1, []byte(`{"type":"snapshot",`))
		_ = ws.writeFrame(true, 0x0, []byte(`"payload":{"self":{"id":"p1","order":1},"peers":[]}}`))
		for {
			op, payload, err := ws.readMaskedFrame()
			if err != nil || op == 0x8 {
				return
			}
			if op == 0xA && string(payload) == "ping-1" {
				gotPong.Store(true)
			} else if op == 0x1 {
				_ = ws.writeFrame(true, 0x1, payload)
			}
		}
	}))
	defer tlsServer.Close()
	defer rtc.SetTestTLSConfig(func() *tls.Config { return tlsServer.Client().Transport.(*http.Transport).TLSClientConfig.Clone() })()
	wssURL := "wss://" + strings.TrimPrefix(tlsServer.URL, "https://") + "/rtc/signal?room=r1"
	sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wssURL, AuthToken: "super-secret-bearer"})
	mustErrf(t, err, "RegisterSignaling wss")
	defer closeSig()
	if res := rtcbind.Connect(sigID); !strings.Contains(res, `"ok":true`) {
		t.Fatalf("Connect = %s", res)
	}
	var gotMsgs []string
	pollUntil(3*time.Second, func() string { return rtcbind.Poll(sigID) }, func(p pollSnap) bool {
		gotMsgs = append(gotMsgs, p.Messages...)
		return len(gotMsgs) >= 1 && p.State == "open"
	})
	if len(gotMsgs) == 0 || !strings.Contains(gotMsgs[0], `"snapshot"`) || gotAuth.Load() != "Bearer super-secret-bearer" || gotRawQuery.Load() != "room=r1" {
		t.Fatalf("handshake/snapshot mismatch: msgs=%v auth=%v query=%v", gotMsgs, gotAuth.Load(), gotRawQuery.Load())
	}
	if res := rtcbind.Send(sigID, `{"kind":"status","data":{"muted":true}}`); !strings.Contains(res, `"ok":true`) {
		t.Fatalf("Send = %s", res)
	}
	for _, bad := range []string{strings.Repeat("x", rtc.MaxSignalingMessageBytes+1), string([]byte{0xff, 0xfe})} {
		if res := rtcbind.Send(sigID, bad); !strings.Contains(res, `"ok":false`) {
			t.Fatalf("invalid Send accepted: %s", res)
		}
	}
	var echoed bool
	pollUntil(3*time.Second, func() string { return rtcbind.Poll(sigID) }, func(p pollSnap) bool {
		for _, m := range p.Messages {
			if strings.Contains(m, `"muted":true`) {
				echoed = true
			}
		}
		return echoed && gotPong.Load()
	})
	if !echoed || !gotPong.Load() {
		t.Fatalf("echoed=%v pong=%v", echoed, gotPong.Load())
	}
	rtcbind.Close(sigID)
	var termHits atomic.Int32
	termSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		termHits.Add(1)
		if ws, err := upgradeTestWS(w, r); err == nil {
			defer ws.c.Close()
			_ = ws.writeClose(4401)
		}
	}))
	defer termSrv.Close()
	termID, closeTerm, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "ws://" + strings.TrimPrefix(termSrv.URL, "http://") + "/rtc/signal"})
	mustErr(t, err)
	defer closeTerm()
	rtc.Connect(termID)
	termSnap := pollUntil(2*time.Second, func() string { return rtc.Poll(termID) }, func(p pollSnap) bool { return p.State == "closed" })
	time.Sleep(60 * time.Millisecond)
	if termSnap.State != "closed" || termSnap.CloseCode != 4401 || termHits.Load() != 1 {
		t.Fatalf("terminal close = (%q, %d, hits=%d)", termSnap.State, termSnap.CloseCode, termHits.Load())
	}
	var dropHits atomic.Int32
	dropSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dropHits.Add(1)
		if ws, err := upgradeTestWS(w, r); err == nil {
			_ = ws.writeClose(1011)
			_ = ws.c.Close()
		}
	}))
	defer dropSrv.Close()
	dropID, closeDrop, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "ws://" + strings.TrimPrefix(dropSrv.URL, "http://") + "/rtc/signal"})
	mustErr(t, err)
	defer closeDrop()
	rtc.Connect(dropID)
	dropSnap := pollUntil(4*time.Second, func() string { return rtc.Poll(dropID) }, func(p pollSnap) bool { return p.State == "closed" })
	if dropSnap.State != "closed" || dropHits.Load() != int32(rtc.MaxSignalingRetries+1) {
		t.Fatalf("drop state=%q hits=%d, want closed / %d", dropSnap.State, dropHits.Load(), rtc.MaxSignalingRetries+1)
	}
}

func startRawTCPServer(t *testing.T, handler func(conn net.Conn)) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	mustErrf(t, err, "net.Listen")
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
			go func(conn net.Conn) { defer wg.Done(); defer conn.Close(); handler(conn) }(c)
		}
	}()
	return "ws://" + ln.Addr().String() + "/rtc/signal", func() { _ = ln.Close(); wg.Wait() }
}

func upgradeRawTCP(conn net.Conn) (*testWSConn, error) {
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()
	rw := bufio.NewReadWriter(br, bufio.NewWriter(conn))
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", computeTestAccept(req.Header.Get("Sec-WebSocket-Key")))
	if err := rw.Flush(); err != nil {
		return nil, err
	}
	return &testWSConn{rw: rw, c: conn}, nil
}

func TestWSClientFramingAndHandshakeBounds(t *testing.T) {
	dialRaw := func(t *testing.T, handler func(net.Conn)) (*rtc.TestWSClient, func()) {
		t.Helper()
		wsURL, cleanup := startRawTCPServer(t, handler)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes)
		if err != nil {
			cleanup()
			t.Fatalf("DialTestWS: %v", err)
		}
		return c, func() { c.CloseImmediate(); cleanup() }
	}
	expectReadCode := func(t *testing.T, wantCode int, write func(*testWSConn)) {
		t.Helper()
		c, done := dialRaw(t, func(conn net.Conn) {
			if ws, err := upgradeRawTCP(conn); err == nil {
				write(ws)
				_, _, _ = ws.readMaskedFrame()
			}
		})
		defer done()
		if _, code, err := c.ReadTextMessage(); err == nil || code != wantCode {
			t.Fatalf("ReadTextMessage = (code=%d, err=%v), want code %d + error", code, err, wantCode)
		}
	}
	t.Run("ws-accept", func(t *testing.T) {
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			if req, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
				_ = req.Body.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: wrong-accept==\r\n\r\n")
			}
		})
		defer cleanup()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes); err == nil {
			c.CloseImmediate()
			t.Fatal("expected handshake failure for wrong Sec-WebSocket-Accept")
		}
	})
	for _, tc := range []struct{ name, headers string }{
		{"missing Upgrade", "Connection: Upgrade\r\n"},
		{"missing Connection", "Upgrade: websocket\r\n"},
	} {
		t.Run("ws-upgrade/"+tc.name, func(t *testing.T) {
			wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
				if req, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
					_ = req.Body.Close()
					fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\n%sSec-WebSocket-Accept: %s\r\n\r\n", tc.headers, computeTestAccept(req.Header.Get("Sec-WebSocket-Key")))
				}
			})
			defer cleanup()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if c, err := rtc.DialTestWS(ctx, wsURL, "", rtc.MaxSignalingMessageBytes); err == nil {
				c.CloseImmediate()
				t.Fatalf("expected handshake failure for %s", tc.name)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		length uint64
	}{{"64KiB+1", uint64(rtc.MaxSignalingMessageBytes + 1)}, {"huge-64bit", uint64(1) << 40}} {
		t.Run("ws-maxframe/"+tc.name, func(t *testing.T) {
			expectReadCode(t, 1009, func(ws *testWSConn) {
				var hdr [10]byte
				hdr[0], hdr[1] = 0x81, 127
				binary.BigEndian.PutUint64(hdr[2:], tc.length)
				_, _ = ws.rw.Write(hdr[:])
				_ = ws.rw.Flush()
			})
		})
	}
	t.Run("ws-frag-total", func(t *testing.T) {
		expectReadCode(t, 1009, func(ws *testWSConn) {
			_ = ws.writeFrame(false, 0x1, bytes.Repeat([]byte("a"), 40*1024))
			_ = ws.writeFrame(true, 0x0, bytes.Repeat([]byte("b"), 30*1024))
		})
	})
	for _, tc := range []struct {
		name   string
		opcode byte
	}{{"ping-126", 0x9}, {"close-126", 0x8}} {
		t.Run("ws-ctrl-len/"+tc.name, func(t *testing.T) {
			expectReadCode(t, 1002, func(ws *testWSConn) { _ = ws.writeFrame(true, tc.opcode, bytes.Repeat([]byte("c"), 126)) })
		})
	}
	t.Run("ws-binary", func(t *testing.T) {
		expectReadCode(t, 1003, func(ws *testWSConn) { _ = ws.writeFrame(true, 0x2, []byte{0x01, 0x02, 0x03}) })
	})
	t.Run("ws-outlimit", func(t *testing.T) {
		gotExact := make(chan int, 1)
		c, done := dialRaw(t, func(conn net.Conn) {
			if ws, err := upgradeRawTCP(conn); err == nil {
				if op, payload, err := ws.readMaskedFrame(); err == nil && op == 0x1 {
					gotExact <- len(payload)
				}
			}
		})
		defer done()
		if err := c.WriteText(strings.Repeat("x", rtc.MaxSignalingMessageBytes+1)); err == nil {
			t.Fatal("WriteText accepted message > 64 KiB")
		}
		mustErrf(t, c.WriteText(strings.Repeat("x", rtc.MaxSignalingMessageBytes)), "WriteText rejected exact 64 KiB message")
		select {
		case n := <-gotExact:
			if n != rtc.MaxSignalingMessageBytes {
				t.Fatalf("server read %d bytes, want %d", n, rtc.MaxSignalingMessageBytes)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("server did not receive exact 64 KiB frame")
		}
	})
	t.Run("ws-no-wire-1006", func(t *testing.T) {
		wireBytes := make(chan []byte, 1)
		c, done := dialRaw(t, func(conn net.Conn) {
			if ws, err := upgradeRawTCP(conn); err == nil {
				raw, _ := io.ReadAll(ws.rw)
				wireBytes <- raw
			}
		})
		defer done()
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
	t.Run("send-queuefull", func(t *testing.T) {
		accepted := make(chan struct{}, 1)
		release := make(chan struct{})
		wsURL, cleanup := startRawTCPServer(t, func(conn net.Conn) {
			select {
			case accepted <- struct{}{}:
			default:
			}
			<-release
		})
		defer func() {
			close(release)
			cleanup()
		}()
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		mustErr(t, err)
		defer closeSig()
		if res := rtc.Connect(sigID); !strings.Contains(res, `"ok":true`) {
			t.Fatalf("Connect = %s", res)
		}
		<-accepted
		for i := 0; i < rtc.MaxSignalingQueue; i++ {
			res := rtc.Send(sigID, fmt.Sprintf(`{"seq":%d}`, i))
			mustErrIf(t, !strings.Contains(res, `"ok":true`), "Send %d = %s, want ok:true", i, res)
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
		mustErr(t, err)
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
		mustErrIf(t, len(p.Messages) != rtc.MaxSignalingQueue, "len(Messages) = %d, want %d", len(p.Messages), rtc.MaxSignalingQueue)
		if p.Messages[0] != `{"seq":6}` {
			t.Fatalf("Messages[0] = %q, want oldest 6 dropped ({\"seq\":6})", p.Messages[0])
		}
		if p.Messages[len(p.Messages)-1] != `{"seq":69}` {
			t.Fatalf("Messages[last] = %q, want {\"seq\":69}", p.Messages[len(p.Messages)-1])
		}
	})
	t.Run("retry-cap1", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			http.Error(w, "unavailable", http.StatusInternalServerError)
		}))
		defer srv.Close()
		wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		mustErr(t, err)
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
		mustErrIf(t, state != "closed", "state = %q, want closed", state)
		if got := hits.Load(); got != int32(rtc.MaxSignalingRetries+1) {
			t.Fatalf("HTTP 500 handshake attempts = %d, want %d", got, rtc.MaxSignalingRetries+1)
		}
	})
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
			mustErr(t, err)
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
		mustErr(t, err)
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
				_ = ws.writeFrame(true, 0x1, []byte(`{"type":"snapshot","payload":{}}`))
			}
			_ = ws.writeClose(1011)
			_ = ws.c.Close()
		}))
		defer srv.Close()
		wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: wsURL})
		mustErr(t, err)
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
	t.Run("stale-gen-enqueue", func(t *testing.T) {
		sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "wss://rtc.example.com/rtc/signal"})
		mustErr(t, err)
		defer closeSig()
		rtc.Close(sigID)
		mustErrIf(t, !rtc.EnqueueInboundAtGenDeltaForTest(sigID, -1, `{"stale":true}`), "session lookup failed")
		mustErrIf(t, !rtc.EnqueueInboundAtGenDeltaForTest(sigID, 0, `{"fresh":true}`), "session lookup failed")
		var p struct {
			OK       bool     `json:"ok"`
			Messages []string `json:"messages"`
		}
		if err := json.Unmarshal([]byte(rtc.Poll(sigID)), &p); err != nil || !p.OK {
			t.Fatalf("Poll failed: %v %+v", err, p)
		}
		mustErrIf(t, !slices.Equal(p.Messages, []string{`{"fresh":true}`}), "Messages = %v, want only [{\"fresh\":true}]", p.Messages)
	})
}

func TestWebViewHandler(t *testing.T) {
	handler := rtc.WebViewHandler()
	do := func(method string, body []byte) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var req *http.Request
		if body == nil {
			req = httptest.NewRequest(method, rtc.WebViewPath, nil)
		} else {
			req = httptest.NewRequest(method, rtc.WebViewPath, bytes.NewReader(body))
		}
		handler.ServeHTTP(rec, req)
		return rec
	}
	post := func(body string) *httptest.ResponseRecorder { return do(http.MethodPost, []byte(body)) }
	if rec := do(http.MethodGet, nil); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET = %d %v", rec.Code, rec.Header())
	}
	for name, body := range map[string]string{
		"bad json": `{bad`, "unknown fld": `{"op":"poll","session":"rtc-1234","extra":true}`,
		"trailing": `{"op":"poll","session":"rtc-1234"}{}`, "bad session": `{"op":"poll","session":"bad"}`, "bad op": `{"op":"drop","session":"rtc-1234"}`,
	} {
		if rec := post(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", name, rec.Code)
		}
	}
	if rec := do(http.MethodPost, bytes.Repeat([]byte("a"), rtc.MaxSignalingMessageBytes+8192)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", rec.Code)
	}
	if rec := post(`{"op":"close","session":"rtc-unknown1234"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown close status = %d, want 404", rec.Code)
	}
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
	sigID, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{WSURL: "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rtc/signal"})
	mustErr(t, err)
	defer closeSig()
	if rec := post(fmt.Sprintf(`{"op":"connect","session":%q}`, sigID)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body.String())
	}
	var gotSnap bool
	for deadline := time.Now().Add(2 * time.Second); !gotSnap && time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		var p struct {
			OK       bool     `json:"ok"`
			Messages []string `json:"messages"`
		}
		if json.Unmarshal(post(fmt.Sprintf(`{"op":"poll","session":%q}`, sigID)).Body.Bytes(), &p) == nil && p.OK {
			gotSnap = slices.ContainsFunc(p.Messages, func(m string) bool { return strings.Contains(m, `"snapshot"`) })
		}
	}
	mustErrIf(t, !gotSnap, "WebViewHandler poll did not return snapshot")
	if rec := post(fmt.Sprintf(`{"op":"send","session":%q,"message":"{\"kind\":\"status\"}"}`, sigID)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("send = %d %s", rec.Code, rec.Body.String())
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		mu.Lock()
		n := len(received)
		mu.Unlock()
		if n > 0 {
			break
		}
	}
	mu.Lock()
	gotRecv := slices.Clone(received)
	mu.Unlock()
	mustErrIf(t, !slices.Equal(gotRecv, []string{`{"kind":"status"}`}), "server received = %v", gotRecv)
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
	mustErr(t, err)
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
    this.style = {};
    this.value = '';
    this.clientWidth = 300;
    this.clientHeight = 200;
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
  addEventListener(type, fn) { (this.listeners ||= {})[type] = fn; }
  end() { this.readyState = 'ended'; this.listeners?.ended?.(); }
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
    async enumerateDevices() { return microphones; },
    addEventListener(type, fn) { deviceListeners.push(fn); },
    removeEventListener(type, fn) { deviceListeners = deviceListeners.filter(x => x !== fn); },
  },
};
let microphones = [];
let deviceListeners = [];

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
const page = (type, detail = 'tap') => { for (const fn of pageListeners[type] || []) fn({detail}); };
const window = {};
const kept = new Map();
const localStorage = { getItem: k => kept.has(k) ? kept.get(k) : null, setItem: (k, v) => kept.set(k, String(v)), removeItem: k => kept.delete(k) };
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

const pc = createdPCs[0];
pc.iceGatheringState = 'complete';
pc.onicegatheringstatechange();
assert.equal(statusText.textContent, 'No media connection');
assert.match(noticeEl.textContent, /rejoin the call/);
pc.iceGatheringState = 'gathering';
pc.onicegatheringstatechange();
assert.equal(noticeEl.hidden, true);
pc.localDescription.sdp += '\r\na=candidate:1 1 udp 1 127.0.0.1 9 typ host\r\n';
pc.iceGatheringState = 'complete';
pc.onicegatheringstatechange();
assert.notEqual(statusText.textContent, 'No media connection');
pc.connectionState = 'connected';
pc.onconnectionstatechange();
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

// Install the native transport after the component has loaded.
const bridged = [];
window.__gofastr_transport = (url, opts) => {
  bridged.push(JSON.parse(opts.body).op);
  return fetch(url, opts);
};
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

for (const op of ['connect', 'poll', 'close']) assert.ok(bridged.includes(op), 'missing bridged ' + op);
delete window.__gofastr_transport;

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
  wsUrl: 'wss://rtc.example.com/rtc/signal?room=call-auto', joinToken: 'tap.token-1',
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
let auto = defs[0].mount(autoBox, asComponent({ ...chosen, joinToken: 'tap.token-0' }), { open: () => {} });
await settle();
assert.equal(joins(), 0, 'a slow answer to a tap on an earlier page must not join');
page('click');
auto.update(asComponent({ ...chosen, joinToken: 'tap.token-00' }));
await settle();
assert.equal(joins(), 0, 'nor after a tap that sent no action');
document.visibilityState = 'hidden';
page('gofastr:action');
document.visibilityState = 'visible';
auto.update(asComponent({ ...chosen, joinToken: 'tap.hidden' }));
await settle();
assert.equal(joins(), 0, 'an action while hidden cannot authorize a join');
page('gofastr:action', 'unrelated');
auto.update(asComponent({ ...chosen, joinToken: 'tap.delayed' }));
await settle();
assert.equal(joins(), 0, 'an unrelated action cannot authorize a delayed token');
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
auto.update(asComponent({ ...chosen, state: 'active', joinToken: 'tap.token-2' }));
await settle();
assert.equal(joins(), 2, "tapping the app's button again joins again");
auto.update(asComponent({ ...chosen, id: 'call-next', joinToken: 'tap.token-3' }));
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
auto.update(asComponent({ ...incoming, joinToken: 'tap.token-1' }));
await settle();
assert.equal(joins(), 3, 'a declined call must not join with a used token');
auto.update(asComponent({ ...incoming, state: 'active', joinToken: 'tap.token-4' }));
await settle();
assert.equal(joins(), 4, 'answering in the app joins the shown call');
document.visibilityState = 'hidden';
auto.update(asComponent({ ...chosen, id: 'call-hidden', joinToken: 'tap.token-5' }));
document.visibilityState = 'visible';
auto.update(asComponent({ ...chosen, id: 'call-hidden', joinToken: 'tap.token-5' }));
await settle();
assert.equal(joins(), 4, 'a call that opens in the background waits for a tap');
document.visibilityState = 'hidden';
page('visibilitychange');
document.visibilityState = 'visible';
page('visibilitychange');
auto.update(asComponent({ ...chosen, id: 'call-late', joinToken: 'tap.token-6' }));
await settle();
assert.equal(joins(), 4, 'a slow answer to a tap must not join after the person left the page and came back');
page('gofastr:action');
auto.update(asComponent({ ...chosen, id: 'call-late', joinToken: 'tap.token-6' }));
await settle();
assert.equal(joins(), 4, 'and that token is used up');
auto.update(asComponent({ ...chosen, id: 'call-late', joinToken: 'tap.token-7' }));
await settle();
assert.equal(joins(), 5, 'the next tap joins');
const setItem = localStorage.setItem;
localStorage.setItem = () => { throw new Error('site data is blocked'); };
auto.update(asComponent({ ...chosen, id: 'call-private', joinToken: 'tap.token-8' }));
await settle();
assert.equal(joins(), 5, 'a token that would work again after a reload must not join');
localStorage.setItem = setItem;
for (let i = 0; i < 70; i++) auto.update(asComponent({ ...chosen, id: 'call-many', joinToken: 'tap.many-' + i }));
await settle();
const storedTokens = JSON.parse([...kept.values()][0]);
assert.equal(storedTokens.length, 64);
assert.equal(storedTokens[63], 'tap.many-69', 'the newest tokens are the ones to remember');
auto.update(asComponent({ ...chosen, id: 'call-out', joinToken: '', outgoing: true }));
await settle();
assert.equal(part('data-gfw-rtc-status-text').textContent, 'Ready to Join', 'the person called, so nobody is calling them');
assert.equal(part('data-gfw-rtc-join').textContent, 'Join Call');
assert.equal(part('data-gfw-rtc-hangup').textContent, 'End');
for (const [code, said] of [[1000, 'You are no longer in this call'], [4410, 'This call has ended'], [4409, 'This call is full'],
  [4401, 'Sign in again to join this call'], [4403, 'You cannot join this call']]) {
  auto.update(asComponent({ ...chosen, id: 'call-close-' + code, state: 'active', joinToken: 'tap.token-' + code }));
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
  auto.update(asComponent({ ...chosen, id, state: 'active', joinToken: 'tap.over-' + id, ...session }));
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

// ---- Screen sharing and the microphone choice ----
{
  const box = new MockNode('div');
  const at = name => box.findAll(n => name in n.attributes)[0];
  const call = extra => ({ id: 'share', name: 'gofastr.rtc/v1', destinations: {}, payload: JSON.stringify({
    id: 'call-share', state: 'active', mode: 'huddle', kind: 'video', viewerName: 'Alex', microphoneChoice: true,
    wsUrl: 'wss://rtc.example.com/rtc/signal?room=share', ...extra }) });
  const mic = (id, label) => ({ kind: 'audioinput', deviceId: id, label });
  microphones = [mic('default', 'Default'), mic('a', 'Built-in microphone'), { kind: 'videoinput', deviceId: 'v', label: 'Camera' }];
  const asked = gumCalls.length, listening = deviceListeners.length;
  const stage = defs[0].mount(box, call({}), { open: () => {} });
  await settle();
  assert.equal(gumCalls.length, asked, 'listing microphones must not open one');
  assert.equal(at('data-gfw-rtc-mic-wrap').hidden, true, 'one microphone leaves nothing to choose');
  microphones = [mic('a', ''), mic('b', '')];
  deviceListeners.forEach(fn => fn());
  await settle();
  assert.equal(at('data-gfw-rtc-mic-wrap').hidden, true, 'microphones without a name are not offered');
  microphones = [mic('a', 'Built-in microphone'), mic('b', 'Headset')];
  deviceListeners.forEach(fn => fn());
  await settle();
  const select = at('data-gfw-rtc-mic');
  assert.equal(at('data-gfw-rtc-mic-wrap').hidden, false, 'two microphones can be chosen before joining');
  assert.deepEqual(select.children.map(o => o.textContent), ['System default', 'Built-in microphone', 'Headset']);
  assert.deepEqual(select.children.filter(o => 'selected' in o.attributes).map(o => o.textContent), ['System default'], 'the current one is marked');
  assert.equal(select.attributes['aria-label'], 'Microphone');
  select.value = 'b';
  select.dispatch('change');
  await settle();
  assert.equal(gumCalls.length, asked, 'choosing before the call opens nothing');
  assert.equal(kept.get('gofastr.rtc.microphone'), 'b', 'the choice is remembered on this device');
  assert.deepEqual(select.children.filter(o => 'selected' in o.attributes).map(o => o.textContent), ['Headset']);
  assert.equal(at('data-gfw-rtc-share').hidden, true, 'no share control before joining');

  // While the call opens its first microphone nothing else may open one or
  // start a share: a second track would keep sending after Mute.
  let firstOpen;
  gumOverride = () => new Promise(resolve => { firstOpen = () => resolve(new MockMediaStream([new MockTrack('audio'), new MockTrack('video')])); });
  at('data-gfw-rtc-join').dispatch('click');
  await settle();
  const opening = gumCalls.length;
  assert.equal(select.disabled, true, 'the microphone control waits for the first microphone');
  select.value = 'a';
  select.dispatch('change');
  await settle();
  assert.equal(gumCalls.length, opening, 'a change during the first open opens nothing');
  assert.equal(kept.get('gofastr.rtc.microphone'), 'b');
  gumOverride = null;
  firstOpen();
  await settle();
  assert.equal(select.disabled, false);
  assert.equal(select.value, 'b');
  const lastAsk = () => JSON.stringify(gumCalls[gumCalls.length - 1]);
  assert.equal(JSON.stringify(gumCalls[gumCalls.length - 1].audio), '{"deviceId":{"exact":"b"}}', 'the call opens the chosen microphone');
  const ws = createdWS[createdWS.length - 1];
  ws.onmessage({ data: JSON.stringify({ type: 'snapshot', payload: { self: { id: 'me', order: 1 },
    peers: [{ id: 'p-2', name: 'Sam Chen', order: 2, status: { muted: false, video: false } }] } }) });
  await settle();
  const pc = createdPCs[createdPCs.length - 1];
  const pcs = createdPCs.length;
  const sent = () => ws.sent.filter(m => m.kind === 'status').pop().data;
  assert.deepEqual(sent(), { muted: false, video: true, sharing: false }, 'the status has exactly the fields a browser sends');
  assert.equal(at('data-gfw-rtc-share').hidden, true, 'an app that did not ask for sharing has no control');

  // Sharing takes the camera's place on the wire.
  stage.update(call({ screenShare: true }));
  await settle();
  assert.equal(at('data-gfw-rtc-share').hidden, true, 'a browser without getDisplayMedia has no control');
  const screens = [];
  let refuseShare = null;
  navigator.mediaDevices.getDisplayMedia = async constraints => {
    if (refuseShare) throw Object.assign(new Error('no'), { name: refuseShare });
    assert.equal(constraints.audio, false);
    assert.equal(JSON.stringify(constraints.video), '{"frameRate":{"max":8},"width":{"max":1280},"height":{"max":1280}}');
    const t = new MockTrack('video');
    screens.push(t);
    createdTracks.push(t);
    return new MockMediaStream([t]);
  };
  stage.update(call({ screenShare: true }));
  await settle();
  const share = at('data-gfw-rtc-share');
  assert.equal(share.hidden, false);
  assert.equal(share.textContent, 'Share screen');
  assert.equal(share.attributes['aria-label'], 'Share your screen');
  assert.equal(at('data-gfw-rtc-sharing').hidden, true);
  refuseShare = 'NotAllowedError';
  share.dispatch('click');
  await settle();
  assert.equal(at('data-gfw-rtc-notice').textContent, 'Screen sharing was not allowed');
  assert.deepEqual(sent(), { muted: false, video: true, sharing: false }, 'a refused share changes nothing');
  refuseShare = null;
  const camera = pc.senders.find(x => x.track && x.track.kind === 'video');
  const cameraTrack = camera.track;
  share.dispatch('click');
  await settle();
  assert.equal(camera.replacedWith, screens[0], 'the screen replaces the camera on the same sender');
  assert.equal(pc.senders.filter(x => x.track && x.track.kind === 'video').length, 1, 'one video track on the wire');
  assert.equal(cameraTrack.stopped, true, 'the camera rests while sharing');
  assert.deepEqual(sent(), { muted: false, video: false, sharing: true });
  assert.equal(share.textContent, 'Stop sharing');
  assert.equal(share.attributes['aria-pressed'], 'true');
  assert.equal(share.attributes['aria-label'], 'Stop sharing your screen');
  assert.equal(at('data-gfw-rtc-sharing').hidden, false, 'a clear mark that others see the screen');
  assert.equal(at('data-gfw-rtc-sharing').attributes['aria-live'], 'polite');
  assert.equal(at('data-gfw-rtc-camera').disabled, true);

  // Stop brings the camera back.
  share.dispatch('click');
  await settle();
  assert.equal(screens[0].stopped, true);
  const back = pc.senders.filter(x => x.track && x.track.kind === 'video');
  assert.equal(back.length, 1, 'the camera comes back after a stop');
  assert.notEqual(back[0].track, screens[0]);
  assert.deepEqual(sent(), { muted: false, video: true, sharing: false });
  assert.equal(at('data-gfw-rtc-sharing').hidden, true);

  // The browser's own Stop control, and a replaceTrack that fails.
  back[0].replaceTrack = async () => { throw new Error('refused'); };
  share.dispatch('click');
  await settle();
  assert.deepEqual(pc.senders.filter(x => x.track && x.track.kind === 'video').map(x => x.track), [screens[1]], 'falls back to remove and add');
  screens[1].end();
  await settle();
  assert.equal(at('data-gfw-rtc-notice').textContent, 'Screen sharing stopped');
  assert.deepEqual(sent(), { muted: false, video: true, sharing: false });

  // A share waits for a camera flip, and consent that comes after the app
  // turned sharing off sends nothing.
  let flipped;
  gumOverride = () => new Promise(resolve => { flipped = resolve; });
  at('data-gfw-rtc-flip').dispatch('click');
  await new Promise(r => setTimeout(r, 150));
  assert.equal(share.disabled, true, 'no share while the camera is flipped');
  share.dispatch('click');
  await settle();
  assert.equal(screens.length, 2, 'a click during a flip asks for nothing');
  at('data-gfw-rtc-mute').dispatch('click');
  at('data-gfw-rtc-mute').dispatch('click');
  assert.equal(sent().video, false, 'no camera is sent in the middle of a flip');
  flipped(new MockMediaStream([new MockTrack('video')]));
  gumOverride = null;
  await settle();
  assert.equal(at('data-gfw-rtc-camera').disabled, false, 'the camera control works after the flip');
  assert.deepEqual(sent(), { muted: false, video: true, sharing: false }, 'the others hear that the camera is back after a flip');
  const realDisplay = navigator.mediaDevices.getDisplayMedia;
  let consent;
  navigator.mediaDevices.getDisplayMedia = () => new Promise(resolve => { consent = resolve; });
  share.dispatch('click');
  await settle();
  stage.update(call({ screenShare: false }));
  await settle();
  const late = new MockTrack('video');
  consent(new MockMediaStream([late]));
  await settle();
  assert.equal(late.stopped, true, 'consent after sharing was turned off is not used');
  assert.deepEqual(sent(), { muted: false, video: true, sharing: false });
  navigator.mediaDevices.getDisplayMedia = realDisplay;
  stage.update(call({ screenShare: true }));
  await settle();
  assert.equal(share.hidden, false);
  assert.equal(share.disabled, false);

  // Switching the microphone keeps the call and the mute.
  at('data-gfw-rtc-mute').dispatch('click');
  const audio = pc.senders.find(x => x.track && x.track.kind === 'audio');
  const firstMic = audio.track;
  select.value = 'a';
  select.dispatch('change');
  await settle();
  assert.equal(lastAsk(), '{"audio":{"deviceId":{"exact":"a"}},"video":false}');
  assert.notEqual(audio.replacedWith, null, 'the new microphone goes on the same sender');
  assert.equal(audio.replacedWith.enabled, false, 'switching must not unmute');
  assert.equal(firstMic.stopped, true);
  assert.equal(createdPCs.length, pcs, 'the call is not dropped');
  assert.equal(ws.closed, false);
  assert.equal(kept.get('gofastr.rtc.microphone'), 'a');

  // The chosen microphone disappears.
  microphones = [mic('b', 'Headset'), mic('c', 'Speakerphone')];
  deviceListeners.forEach(fn => fn());
  await settle();
  await settle();
  assert.equal(lastAsk(), '{"audio":true,"video":false}', 'the default microphone takes over');
  assert.equal(at('data-gfw-rtc-notice').textContent, 'The microphone you chose is not available. Using the default microphone.');
  assert.equal(audio.replacedWith.enabled, false, 'still muted');
  assert.deepEqual(select.children.filter(o => 'selected' in o.attributes).map(o => o.textContent), ['System default']);

  // Someone else shares: whole picture, large, named, with zoom.
  const remote = new MockTrack('video');
  pc.ontrack({ track: remote });
  ws.onmessage({ data: JSON.stringify({ type: 'status', payload: { id: 'p-2', status: { muted: false, video: false, sharing: true } } }) });
  await settle();
  const tile = box.findAll(n => n.attributes['data-peer-id'] === 'p-2')[0];
  assert.equal(tile.attributes['data-sharing'], 'true');
  assert.equal(tile.findAll(n => n.attributes.class === 'gfw-rtc-caption')[0].textContent, 'Sam Chen is sharing their screen');
  assert.match(at('data-gfw-rtc-notice').textContent, /^Sam Chen is sharing their screen\. /);
  const video = tile.findAll(n => n.tagName === 'VIDEO')[0];
  const onButton = { pointerId: 9, clientX: 1, clientY: 1, target: { closest: sel => sel === '.gfw-rtc-zoom' } };
  tile.dispatch('pointerdown', onButton);
  tile.dispatch('pointerup', onButton);
  at('data-gfw-rtc-zoom-in').dispatch('click');
  tile.dispatch('pointerdown', onButton);
  tile.dispatch('pointerup', onButton);
  assert.equal(video.style.transform, 'translate(0px, 0px) scale(1.5)', 'two quick taps on a zoom button are not a double tap');
  const point = (id, x, y) => ({ pointerId: id, clientX: x, clientY: y });
  tile.dispatch('pointerdown', point(1, 100, 100));
  tile.dispatch('pointermove', point(1, 500, 100));
  assert.equal(video.style.transform, 'translate(75px, 0px) scale(1.5)', 'a pan never moves the picture out of its tile');
  tile.dispatch('pointerdown', point(2, 200, 100));
  tile.dispatch('pointermove', point(2, 9000, 100));
  assert.match(video.style.transform, /scale\(4\)$/, 'a pinch zooms, up to four times');
  tile.dispatch('pointerup', point(1, 0, 0));
  tile.dispatch('pointerup', point(2, 0, 0));
  assert.equal(at('data-gfw-rtc-zoom-out').attributes['aria-label'], 'Zoom out');
  ws.onmessage({ data: JSON.stringify({ type: 'status', payload: { id: 'p-2', status: { muted: false, video: true, sharing: false } } }) });
  await settle();
  assert.equal(tile.attributes['data-sharing'], 'false', 'a camera is not shown as a screen');
  assert.equal(video.style.transform, '', 'the zoom ends with the share');
  assert.equal(at('data-gfw-rtc-notice').textContent, '');
  video.readyState = 4;
  const shown = () => box.findAll(n => n.attributes['data-peer-id'] === 'p-2')[0].findAll(n => n.tagName === 'VIDEO').length === 1;
  for (const [status, want] of [[{ muted: false, video: false, sharing: false }, false], [{ muted: false }, true], [{ muted: false, video: true, sharing: false }, true]]) {
    ws.onmessage({ data: JSON.stringify({ type: 'status', payload: { id: 'p-2', status } }) });
    await settle();
    assert.equal(shown(), want, 'the last frame of a stopped picture is not a picture: ' + JSON.stringify(status));
  }

  // The share ends with the call, and with the component.
  share.dispatch('click');
  await settle();
  ws.onclose({ code: 4410 });
  await settle();
  assert.equal(screens[2].stopped, true, 'a call that ends stops the share');
  assert.equal(at('data-gfw-rtc-sharing').hidden, true);
  assert.equal(share.hidden, true);
  stage.update(call({ screenShare: true, id: 'call-share-2' }));
  await settle();
  // The saved microphone is gone when the next call starts.
  kept.set('gofastr.rtc.microphone', 'gone');
  stage.dispose();
  const next = defs[0].mount(box, call({ screenShare: true, kind: 'audio' }), { open: () => {} });
  await settle();
  let defaultOpens;
  gumOverride = async constraints => {
    if (constraints.audio !== true) throw Object.assign(new Error('gone'), { name: 'OverconstrainedError' });
    await new Promise(resolve => { defaultOpens = resolve; });
    const t = new MockTrack('audio');
    createdTracks.push(t);
    return new MockMediaStream([t]);
  };
  at('data-gfw-rtc-join').dispatch('click');
  await settle();
  at('data-gfw-rtc-share').dispatch('click');
  await settle();
  assert.equal(screens.length, 3, 'no share while the first microphone is opened');
  assert.equal(at('data-gfw-rtc-share').disabled, true);
  defaultOpens();
  await settle();
  gumOverride = null;
  assert.equal(at('data-gfw-rtc-notice').textContent, 'The microphone you chose is not available. Using the default microphone.');
  at('data-gfw-rtc-share').dispatch('click');
  await settle();
  next.dispose();
  assert.equal(screens[3].stopped, true, 'a disposed stage stops the share');
  assert.equal(deviceListeners.length, listening, 'a disposed stage stops listening for devices');
  assert.throws(() => defs[0].mount(new MockNode('div'), call({ screenShare: 'yes' }), { open: () => {} }), /screenShare/);
  assert.throws(() => defs[0].mount(new MockNode('div'), call({ microphoneChoice: 1 }), { open: () => {} }), /microphoneChoice/);
  // An app that did not ask for the microphone choice gets none of it.
  kept.set('gofastr.rtc.microphone', 'b');
  const plainBox = new MockNode('div');
  const plain = defs[0].mount(plainBox, call({ microphoneChoice: false, kind: 'audio' }), { open: () => {} });
  await settle();
  plainBox.findAll(n => 'data-gfw-rtc-join' in n.attributes)[0].dispatch('click');
  await settle();
  assert.equal(plainBox.findAll(n => 'data-gfw-rtc-mic-wrap' in n.attributes)[0].hidden, true, 'no control without the option');
  assert.equal(lastAsk(), '{"audio":true,"video":false}', 'and the default microphone, whatever was remembered');
  plain.dispose();
  defs[0].mount(new MockNode('div'), call({ addedLater: true }), { open: () => {} }).dispose();
  kept.delete('gofastr.rtc.microphone');
}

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
	dir := t.TempDir()
	file, adapter := filepath.Join(dir, "harness.cjs"), filepath.Join(dir, "rtc.js")
	mustErr(t, errors.Join(os.WriteFile(file, []byte(harness), 0o600), os.WriteFile(adapter, script, 0o600)))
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
	mustErr(t, err)
	_, afterScript, ok := strings.Cut(string(swiftRaw), "<script>\n")
	mustErrIf(t, !ok, "missing <script> block in GofastrRTC.swift")
	swiftJS, _, ok := strings.Cut(afterScript, "\n        </script>")
	mustErrIf(t, !ok, "missing </script> block in GofastrRTC.swift")
	swiftJS = strings.ReplaceAll(swiftJS, `\(cfgJSON)`, `testConfig`)
	javaRaw, err := os.ReadFile("GofastrRTC.java")
	mustErr(t, err)
	_, afterJavaScript, ok := strings.Cut(string(javaRaw), `+ "<script>"`)
	mustErrIf(t, !ok, "missing <script> block in GofastrRTC.java")
	javaBlock, _, ok := strings.Cut(afterJavaScript, `</script></body></html>";`)
	mustErrIf(t, !ok,
		"missing </script> block in GofastrRTC.java")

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
// Sharing puts the screen on the camera's sender, says so in the status a
// browser understands, drops frames outside the limits, and ends with the call.
async function shareRun(code) {
  const posted = [], sent = [], asked = [], tracks = [], pcs = [];
  let acks = 0, drawn = 0, pending = [];
  const track = kind => { const t = { kind, enabled: true, readyState: 'live', stopped: false, stop() { t.stopped = true; }, addEventListener() {}, requestFrame() { t.frames = (t.frames || 0) + 1; } }; tracks.push(t); return t; };
  const stream = list => ({ getTracks: () => list, getAudioTracks: () => list.filter(t => t.kind === 'audio'), getVideoTracks: () => list.filter(t => t.kind === 'video') });
  const element = () => ({ style: {}, listeners: {}, className: '', readyState: 4, append() {}, remove() {}, replaceChildren(...kids) { this.kids = kids; }, play: () => Promise.resolve(),
    addEventListener(type, fn) { this.listeners[type] = fn; }, getContext: () => ({ drawImage() { drawn++; } }), captureStream: () => stream([track('video')]) });
  const grid = element();
  const note = m => { if (m.screenFrameDone) acks++; posted.push(m); };
  const context = {
    testConfig: { wsUrl: 'wss://rtc.example.com', startVideo: true, mode: 'huddle' }, console, clearTimeout() {}, setTimeout() {}, setInterval: () => 0, clearInterval() {}, Uint8Array,
    atob, Blob, createImageBitmap: async () => ({ width: pending.shift(), height: 720, close() {} }),
    MediaStream: class { constructor(list = []) { this.t = [...list]; } getTracks() { return [...this.t]; } getVideoTracks() { return this.t.filter(x => x.kind === 'video'); }
      getAudioTracks() { return this.t.filter(x => x.kind === 'audio'); } addTrack(x) { this.t.push(x); } removeTrack(x) { this.t = this.t.filter(y => y !== x); } },
    RTCPeerConnection: class { constructor() { this.senders = []; this.connectionState = 'new'; this.signalingState = 'stable'; pcs.push(this); }
      addTrack(t) { this.senders.push({ track: t, replaceTrack(next) { this.track = next; return Promise.resolve(); } }); } removeTrack(sd) { this.senders = this.senders.filter(x => x !== sd); }
      getSenders() { return this.senders; } setConfiguration() {} close() {} setLocalDescription() { return Promise.resolve(); } },
    document: { getElementById: id => id === 'grid' ? grid : element(), createElement: element },
    navigator: { mediaDevices: { getUserMedia: async c => { asked.push(c); return stream([...(c.audio ? [track('audio')] : []), ...(c.video ? [track('video')] : [])]); } } },
    webkit: { messageHandlers: { gofastrRTC: { postMessage: note }, gofastrRTCSignal: { postMessage() {} } } },
    WebSocket: class { constructor() { context.socket = this; this.readyState = 1; } close() {} send(raw) { sent.push(JSON.parse(raw)); } },
    GofastrRTCBridge: { postState: raw => note(JSON.parse(raw)), sendSignal() {}, takeScreenFrame: () => 'AAAA', screenFrameDone() { acks++; } },
  };
  context.WebSocket.OPEN = 1;
  context.window = context;
  vm.runInNewContext(code, context);
  await settle();
  const rtc = context.__gofastrRTC, status = () => JSON.stringify(sent.filter(m => m.kind === 'status').pop().data), state = () => posted.filter(m => m.phase).pop();
  const peer = sharing => ({ id: 'p-2', name: 'Sam', order: 2, status: { muted: false, video: !sharing, sharing } });
  context.socket.onmessage({ data: JSON.stringify({ type: 'snapshot', payload: { self: { id: 'me', order: 1 }, peers: [peer(false)] } }) });
  await settle();
  const want = (ok, what) => { if (!ok) throw new Error(what + ': ' + status() + ' ' + JSON.stringify(state())); };
  want(status() === '{"muted":false,"video":true,"sharing":false}', 'status before sharing');
  const sender = pcs[0].senders.find(x => x.track.kind === 'video'), camera = sender.track;
  rtc.startScreen(1);
  await settle();
  const screen = sender.track;
  want(screen !== camera && camera.stopped && pcs[0].senders.filter(x => x.track && x.track.kind === 'video').length === 1, 'the screen replaces the camera on its sender');
  want(status() === '{"muted":false,"video":false,"sharing":true}' && state().sharing === true && state().localCamera === false, 'status while sharing');
  void rtc.setCamera(true, 2);
  await settle();
  want(asked.filter(c => c.video).length === 1 && sender.track === screen, 'the camera stays off while sharing');
  await rtc.screenFrame('A'.repeat(699061));
  want(acks === 1 && drawn === 0, 'a frame over the byte limit is dropped');
  pending = [1281, 1280];
  await rtc.screenFrame('AAAA');
  want(acks === 2 && drawn === 0, 'a frame over the size limit is dropped');
  await rtc.screenFrame('AAAA');
  want(acks === 3 && drawn === 1 && screen.frames === 1, 'a frame within the limits is drawn and sent');
  // Someone else shares: their tile is shown alone, whole and named.
  pcs[0].ontrack({ track: track('video') });
  context.socket.onmessage({ data: JSON.stringify({ type: 'status', payload: { id: 'p-2', status: peer(true).status } }) });
  await settle();
  want(state().sharingPeer === 'Sam' && grid.kids.length === 1 && grid.kids[0].className === 'tile share' && /^Sam is sharing their screen\. /.test(state().notice), 'watching a shared screen');
  grid.kids[0].listeners.pointerdown({ pointerId: 1, clientX: 5, clientY: 5 });
  grid.kids[0].listeners.pointerdown({ pointerId: 2, clientX: 15, clientY: 5 });
  grid.kids[0].listeners.pointermove({ pointerId: 2, clientX: 25, clientY: 5 });
  context.socket.onmessage({ data: JSON.stringify({ type: 'status', payload: { id: 'p-2', status: peer(false).status } }) });
  await settle();
  want(state().sharingPeer === '' && grid.kids[0].className === 'tile' && state().notice === '', 'a camera is not shown as a screen');
  // The video element keeps the last frame of a picture that stopped.
  const seen = () => state().peers.find(p => p.id === 'p-2').video;
  for (const [status, shown] of [[{ muted: false, video: false, sharing: false }, false], [{ muted: false }, true], [peer(false).status, true]]) {
    context.socket.onmessage({ data: JSON.stringify({ type: 'status', payload: { id: 'p-2', status } }) });
    await settle();
    want(seen() === shown, 'the picture of someone whose status is ' + JSON.stringify(status));
  }
  rtc.stopScreen(3, false);
  await settle();
  want(screen.stopped && asked.filter(c => c.video).length === 1 && status() === '{"muted":false,"video":false,"sharing":false}', 'a stop behind another app does not open the camera');
  await rtc.setCamera(true, 3);
  rtc.startScreen(3);
  await settle();
  const again = sender.track;
  rtc.stopScreen(3);
  await settle();
  want(again.stopped && asked.filter(c => c.video).length === 3 && status() === '{"muted":false,"video":true,"sharing":false}' && state().sharing === false, 'the camera comes back after a stop');
  // A status sent in the middle of a camera flip says the camera is off; the end of the flip corrects it.
  const open = context.navigator.mediaDevices.getUserMedia;
  context.setTimeout = fn => { fn(); };
  for (const refused of [0, 2]) {
    let left = refused, go;
    const wait = new Promise(resolve => { go = resolve; });
    context.navigator.mediaDevices.getUserMedia = async c => { await wait; if (left-- > 0) throw new Error('refused'); return open(c); };
    const flip = rtc.flipCamera(4);
    await settle();
    rtc.setMuted(true, 4);
    rtc.setMuted(false, 4);
    want(status() === '{"muted":false,"video":false,"sharing":false}', 'status in the middle of a flip');
    go();
    await flip;
    want(status() === '{"muted":false,"video":true,"sharing":false}', 'status after a flip with ' + refused + ' refused cameras');
  }
  context.navigator.mediaDevices.getUserMedia = open;
  context.setTimeout = () => {};
  rtc.startScreen(4);
  await settle();
  const second = tracks.filter(t => t.frames !== undefined || t.requestFrame).filter(t => t.kind === 'video').pop();
  context.socket.onclose({ code: 4410 });
  await settle();
  want(second.stopped && state().sharing === false && state().phase === 'disconnected', 'a call that ends stops the share');
  const failures = () => posted.filter(m => m.screenFailed).length, refused = failures();
  rtc.startScreen(5);
  want(state().sharing === false && failures() === refused + 1, 'a share after the call is refused, and the stage hears of it');
}
(async () => {
  for (const [name, code] of [['Swift', process.env.SWIFT_JS], ['Java', process.env.JAVA_JS]]) {
    try { await shareRun(code); } catch (err) { throw new Error(name + ' engine, sharing: ' + err.message); }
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

	if output, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(output), "checked") {
		t.Fatalf("embedded JS check failed: %v\n%s", err, output)
	}
}

func TestNativeStagesGuardTheMicrophone(t *testing.T) {
	java, swift := "GofastrRTC.java", "GofastrRTC.swift"
	activity := filepath.Join("..", "..", "render", "android", "GofastrActivity.java")
	app := filepath.Join("..", "..", "render", "ios", "GofastrNative.swift")
	web := filepath.Join("..", "..", "render", "webview", "webview.js")
	for _, c := range []struct{ file, after, want, why string }{
		{web, "const completeResponse = async (root, state, kind, requestId, extra) => {", "if (kind === 'action') document.dispatchEvent(new CustomEvent('gofastr:action', { detail: requestId }));", "the stage hears of every action"},
		{java, "private void takeJoinToken() {", "if (core.takeJoinToken(resumed && !host.leftSinceAction(), host.lastActionID())) {", "joins only while the app is in front since the tap"},
		{java, "public void suspend() {", "resumed = false;", "a paused stage does not join"},
		{java, "if (resumed) {\ntakeJoinToken();\n} else {", "host.post(this::takeJoinToken);", "a stage that opens while paused uses the token up"},
		{java, `if (!res.optBoolean("ok", false)) {`, `closed.put("state", "closed");`, "a lost connection releases the microphone"},
		{java, `closed.put("state", "closed");`, "evalEngine(\"window.__gofastrRTC && window.__gofastrRTC.onGoSignalState(\"\n+ RTCCore.escapeJSONForScript(closed.toString()) + \");\");", "and the call page hears of it"},
		{activity, "private boolean appVisible;", "private boolean leftSinceAction=true;", "a new activity is one the person came back to"},
		{activity, "@Override public boolean leftSinceAction()", "{ return leftSinceAction; }", "extensions can ask"},
		{activity, "protected void onPause() {", "leftSinceAction=true;", "a pause is remembered"},
		{activity, "Long orientationReceipt,Runnable settledAccepted) {", `if("action".equals(kind))leftSinceAction=!foreground;`, "the next tap starts over"},
		{swift, "private func joinWithToken() {", "core.takeJoinToken(visible: UIApplication.shared.applicationState != .background && !MobileComponentExtensions.leftSinceAction, actionID: MobileComponentExtensions.lastActionID)", "joins only if the app stayed open since the tap"},
		{swift, "if !res.ok {", `postSignalState(["state": "closed", "error": res.error ?? ""], to: wv)`, "a lost connection releases the microphone"},
		{"GofastrRTCScreen.java", "if (running == this) {", "enterForeground();\n} catch (RuntimeException e) {", "a started capture service goes to the foreground before it can return"},
		{"GofastrRTCScreen.java", "if (running != null || sink == null) {", "stopForeground(STOP_FOREGROUND_REMOVE);", "and leaves it when the call ended meanwhile"},
		{java, "if (headset && mic.kind == RTCCore.Mic.BLUETOOTH) {", "if (!scoStarted) {\nscoStarted = true;\naudio.startBluetoothSco();", "Bluetooth is started once for its one stop"},
		{java, "core.setCameraOwed(!resumed && cameraBeforeShare);", `sendEngineControl(seq, "stopScreen(" + seq + "," + (resumed ? "true" : "false") + ")");`, "no camera behind another app"},
		{java, "core.resume();", "if (core.takeCameraOwed() && !core.isCameraOn() && !core.isSharing() && !core.isSharePending()) {\ntoggleCamera();", "the camera returns with the person"},
		{java, "} else if (!next.microphoneChoice && micChoice != null) {", "stopMicChoice();\nmicChoice = null;", "no microphone choice unless the app asks"},
		{swift, "}, completionHandler: { [weak self] error in", "guard let self else {\nif error == nil { recorder.stopCapture { _ in } }\nreturn\n}", "an answer after the stage is gone stops the capture"},
		{swift, "let wasRunning = running", "if wasRunning {\nrecorder.stopCapture { _ in }\n}", "only a capture the stage started is stopped"},
		{swift, "pending share is counted too while ReplayKit asks.", "var awaitingSystemPermission: Bool { core.waitsForSystemQuestion }", "the stage stays while ReplayKit asks"},
		{swift, "private func joinCall(wantVideo: Bool) {", "configureAudioSession(callStarts: true)", "a remembered headset is weighed against the speaker when the call starts"},
		{app, "UIApplication.didEnterBackgroundNotification", "MobileComponentExtensions.leftSinceAction = true", "the background is remembered"},
		{app, "let submissionValues = secureStore.actionValues(merging: submitted, snapshot: secureSnapshot)", "MobileComponentExtensions.lastActionID = request", "the next tap starts over"},
	} {
		raw, err := os.ReadFile(c.file)
		mustErr(t, err)
		var lines []string
		for line := range strings.Lines(string(raw)) {
			lines = append(lines, strings.TrimSpace(line))
		}
		_, body, ok := strings.Cut(strings.Join(lines, "\n"), c.after)
		if !ok {
			t.Errorf("%s: %q is gone", c.file, c.after)
			continue
		}
		mustErrLogIf(t, !strings.Contains(body[:min(len(body), 700)], c.want), "%s: %q must follow %q: %s", c.file, c.want, c.after, c.why)
	}
}
