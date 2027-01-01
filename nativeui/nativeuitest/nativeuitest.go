// Package nativeuitest drives a nativeui app through the same JSON command
// protocol a renderer uses, so app and extension authors can test file and
// service flows, including what their extension returns, with go test:
//
//	session := nativeuitest.Open(t, app, "/steps", "android", "example.steps/v1")
//	issued := session.Action("count", nil)
//	// issued.Response.Service.Extension is the operation the renderer would run.
//	done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"steps":12}`})
//	// done.Response is what the continuation returned.
//
// Results are checked exactly as on a device: the core policy, then the
// extension's Accept or AcceptService. No renderer, adapter or OS runs.
package nativeuitest

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Session is one simulated renderer connection showing one screen.
type Session struct {
	t          testing.TB
	runtime    *nativeui.Runtime
	connection string
	instance   string
	screen     *nativeui.Screen
	requests   int
}

// Open connects a renderer named renderer ("uikit", "android" or "webview")
// that reports navigation, editing and each of available as available, and
// opens route.
func Open(t testing.TB, app *nativeui.App, route, renderer string, available ...string) *Session {
	t.Helper()
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
	for _, capability := range available {
		capabilities[nativeui.Capability(capability)] = nativeui.SupportAvailable
	}
	session := &Session{t: t, runtime: runtime}
	hello := session.Command(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: capabilities}})
	if hello.Error != nil {
		t.Fatalf("hello: %s", hello.Error.Message)
	}
	session.connection = hello.Connection
	opened := session.Command(nativeui.Command{Kind: "open", Connection: session.connection, Route: route})
	if opened.Error != nil {
		t.Fatalf("open %s: %s", route, opened.Error.Message)
	}
	session.instance = opened.Instance
	session.screen = opened.Screen
	return session
}

// Screen returns the screen snapshot returned when the session opened.
func (session *Session) Screen() *nativeui.Screen { return session.screen }

// Command sends one protocol command and returns the runtime's reply.
func (session *Session) Command(command nativeui.Command) nativeui.Reply {
	session.t.Helper()
	command.Version = nativeui.ProtocolVersion
	encoded, err := json.Marshal(command)
	if err != nil {
		session.t.Fatal(err)
	}
	result, err := session.runtime.CommandJSON(context.Background(), string(encoded))
	if err != nil {
		session.t.Fatal(err)
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(result), &reply); err != nil {
		session.t.Fatal(err)
	}
	return reply
}

func (session *Session) next() string {
	session.requests++
	return fmt.Sprintf("nativeuitest-%d", session.requests)
}

// A response means the runtime admitted the command. Even a failed
// handler needs completion to settle its editor or release a task.
func (session *Session) settle(command nativeui.Command) nativeui.Reply {
	session.t.Helper()
	if reply := session.Command(command); reply.Error != nil && reply.Response == nil {
		return reply
	}
	command.Kind = "complete"
	return session.Command(command)
}

// Action runs a screen action and returns its settled reply. A file or
// service request appears in Response.Files or Response.Service with FileID
// or ServiceID set.
func (session *Session) Action(action string, values map[string]string) nativeui.Reply {
	session.t.Helper()
	command := nativeui.Command{Kind: "action", Connection: session.connection, Instance: session.instance, RequestID: session.next(), Action: action, Values: values}
	return session.settle(command)
}

// FileResult reports a file outcome for issued and returns the settled reply.
// A rejected result returns a reply whose Error.Code is "validation".
func (session *Session) FileResult(issued nativeui.Reply, result nativeui.FileResult) nativeui.Reply {
	session.t.Helper()
	if issued.FileID == "" {
		session.t.Fatal("nativeuitest: the reply issued no file request")
	}
	command := nativeui.Command{Kind: "file-result", Connection: session.connection, Instance: session.instance, RequestID: session.next(), FileID: issued.FileID, FileResult: &result}
	return session.settle(command)
}

// ServiceResult reports a service outcome for issued and returns the settled
// reply. A rejected result returns a reply whose Error.Code is "validation".
func (session *Session) ServiceResult(issued nativeui.Reply, result nativeui.ServiceResult) nativeui.Reply {
	session.t.Helper()
	if issued.ServiceID == "" {
		session.t.Fatal("nativeuitest: the reply issued no service request")
	}
	command := nativeui.Command{Kind: "service-result", Connection: session.connection, Instance: session.instance, RequestID: session.next(), ServiceID: issued.ServiceID, ServiceResult: &result}
	return session.settle(command)
}
