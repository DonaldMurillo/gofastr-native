package starter

import (
	"encoding/json"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestLifecycle(t *testing.T) {
	defer Stop()
	if _, err := Render(Root(), "{}"); err == nil {
		t.Fatal("Render worked before Start")
	}
	if err := Start("relative"); err == nil {
		t.Fatal("Start accepted a relative data directory")
	}
	directory := t.TempDir()
	if err := Start(directory); err != nil {
		t.Fatal(err)
	}
	if err := Start(directory); err == nil {
		t.Fatal("Start worked twice")
	}
	if _, err := Render(Root(), "{}"); err != nil {
		t.Fatal(err)
	}
	if _, err := Dispatch(Root(), "new", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := Render(Root(), "{}"); err == nil {
		t.Fatal("Render worked after Stop")
	}
	if _, err := Command("{}"); err == nil {
		t.Fatal("Command worked after Stop")
	}
}

// A checkpointed draft is what a restart from gofastr-native dev preserves.
func TestDraftSurvivesRestart(t *testing.T) {
	defer Stop()
	call := func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		reply := wireCommand(t, command)
		if reply.Error != nil {
			t.Fatalf("%s: %+v", command.Kind, reply.Error)
		}
		return reply
	}
	hello := nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable,
	}}}
	directory := t.TempDir()
	if err := Start(directory); err != nil {
		t.Fatal(err)
	}
	connection := call(hello).Connection
	opened := call(nativeui.Command{Kind: "open", Connection: connection, Route: "/items/new"})
	draft := map[string]string{"title": "Half-typed", "body": "still editing"}
	if reply := call(nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: opened.Instance, Revision: 1, Values: draft}); !reply.Editor.DraftStored {
		t.Fatal("the checkpoint was not stored")
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if err := Start(directory); err != nil {
		t.Fatal(err)
	}
	connection = call(hello).Connection
	reopened := call(nativeui.Command{Kind: "open", Connection: connection, Route: "/items/new"})
	if !reopened.Editor.Restored || reopened.Editor.Values["title"] != "Half-typed" {
		t.Fatalf("draft not restored: %+v", reopened.Editor)
	}
}

func TestBrowserReturnsToDirtyEditor(t *testing.T) {
	for _, status := range []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectCancelled, nativeui.EffectUnsupported} {
		t.Run(string(status), func(t *testing.T) {
			if err := Start(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := Stop(); err != nil {
					t.Error(err)
				}
			})
			capabilities := map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
				nativeui.CapabilityEditor:       nativeui.SupportAvailable,
				nativeui.CapabilityDrafts:       nativeui.SupportAvailable,
				nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
				nativeui.CapabilityBrowser:      nativeui.SupportAvailable,
			}
			if status == nativeui.EffectUnsupported {
				capabilities[nativeui.CapabilityBrowser] = nativeui.SupportUnavailable
			}
			hello := wireCommand(t, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: capabilities,
			}})
			opened := wireCommand(t, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items/new"})
			command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance,
				RequestID: "docs-action", Action: "docs", Revision: 1, Values: map[string]string{"title": "Draft", "body": "Keep this text"}}
			if invoked := wireCommand(t, command); invoked.Error != nil || invoked.ServiceID != "" {
				t.Fatalf("action before admission: %+v", invoked)
			}
			command.Kind = "complete"
			admitted := wireCommand(t, command)
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.Browser == nil {
				t.Fatalf("browser admission: %+v", admitted)
			}

			command.Kind = "checkpoint"
			checkpoint := wireCommand(t, command)
			if checkpoint.Error != nil || checkpoint.Editor == nil || !checkpoint.Editor.DraftStored {
				t.Fatalf("background checkpoint: %+v", checkpoint)
			}
			command.Kind, command.RequestID, command.ServiceID = "service-result", "docs-result", admitted.ServiceID
			command.ServiceResult = &nativeui.ServiceResult{Status: status}
			if reply := wireCommand(t, command); reply.Error != nil {
				t.Fatalf("browser result: %+v", reply.Error)
			}
			command.Kind = "complete"
			returned := wireCommand(t, command)
			if returned.Error != nil || returned.Editor == nil || !returned.Editor.DraftStored ||
				returned.Editor.Values["title"] != "Draft" || returned.Editor.Values["body"] != "Keep this text" ||
				returned.Response == nil || returned.Response.Navigation != nil || returned.Response.Screen != nil || returned.Response.Announcement == "" {
				t.Fatalf("editor after browser result: %+v editor=%+v response=%+v", returned, returned.Editor, returned.Response)
			}
			command.Kind, command.RequestID = "service-result", "late-browser-result"
			if late := wireCommand(t, command); late.Error == nil || late.Error.Code != "invalid_request" {
				t.Fatalf("stale browser result: %+v", late)
			}
		})
	}
}

func wireCommand(t *testing.T, command nativeui.Command) nativeui.Reply {
	t.Helper()
	command.Version = nativeui.ProtocolVersion
	payload, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := Command(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(encoded), &reply); err != nil {
		t.Fatalf("%s: %v", command.Kind, err)
	}
	return reply
}
