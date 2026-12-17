package devtrace

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TestLogsOmitSecureViewInput sends a secure view text input's value
// through a runtime and checks the trace log lines and JSONL export.
func TestLogsOmitSecureViewInput(t *testing.T) {
	const secret = "hunter2-log-secret"
	app, err := nativeui.New("/login", nativeui.Route{Path: "/login",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			root := nativeui.VStack(8, nativeui.TextInputNode("Password", "", "", "login", nil).AsSecure())
			return nativeui.Screen{Title: "Sign in", View: &root}, nil
		},
		Actions: map[string]nativeui.Handle{"login": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			if request.Values["value"] != secret {
				t.Error("the action did not receive the secure input")
			}
			return nativeui.Result{Announcement: "Signed in"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var lines bytes.Buffer
	logger := NewLogger(&lines, DefaultSize)
	recorder := NewRecorder(DefaultSize)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Observer: func(event nativeui.TraceEvent) {
		logger.Observe(event)
		recorder.Observe(event)
	}})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		command.Version = nativeui.ProtocolVersion
		encoded, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := rt.CommandJSON(context.Background(), string(encoded))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Error != nil {
			t.Fatalf("%s: %+v", command.Kind, reply.Error)
		}
		return reply
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityView: nativeui.SupportAvailable,
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}}})
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/login"})
	send(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1,
		RequestID: "login", Action: "login", Values: map[string]string{"value": secret}})
	logger.Close()
	var exported bytes.Buffer
	if err := recorder.WriteJSONL(&exported); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lines.String(), "kind=action") {
		t.Fatalf("no action line was logged:\n%s", lines.String())
	}
	for name, text := range map[string]string{"log lines": lines.String(), "JSONL export": exported.String()} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s contained the secure input", name)
		}
	}
}
