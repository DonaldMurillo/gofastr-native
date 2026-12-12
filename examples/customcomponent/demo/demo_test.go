package demo

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/customcomponent/chart"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Exercise the exported JSON boundary, including startup and shutdown.
func connect(t *testing.T, renderer string, support nativeui.Support) func(nativeui.Command) nativeui.Reply {
	t.Helper()
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := Stop(); err != nil {
			t.Error(err)
		}
	})
	var connection string
	send := func(c nativeui.Command) nativeui.Reply {
		t.Helper()
		c.Version = nativeui.ProtocolVersion
		c.Connection = connection
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		result, err := Command(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(result), &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	caps := map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		nativeui.CapabilityEditor:     nativeui.SupportAvailable,
		nativeui.CapabilityProgress:   nativeui.SupportAvailable,
	}
	if support != "" {
		caps[chart.Name] = support
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Renderer: renderer, Minimum: 1, Maximum: 1, Capabilities: caps}})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatal(hello.Error)
	}
	connection = hello.Connection
	return send
}

func TestMissingAdapter(t *testing.T) {
	for _, support := range []nativeui.Support{"", nativeui.SupportUnavailable, nativeui.SupportFallback} {
		t.Run("support-"+string(support), func(t *testing.T) {
			send := connect(t, "webview", support)
			r := send(nativeui.Command{Kind: "open", Route: Root()})
			if r.Error == nil || r.Error.Code != "unsupported" || r.Screen != nil {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestSelectUpdateReenter(t *testing.T) {
	for _, renderer := range []string{"uikit", "android"} {
		t.Run(renderer, func(t *testing.T) {
			send := connect(t, renderer, nativeui.SupportAvailable)
			run := func(c nativeui.Command) nativeui.Reply {
				t.Helper()
				r := send(c)
				if r.Error != nil {
					t.Fatalf("%s: %+v", c.Kind, r.Error)
				}
				return r
			}
			open := func(route string) nativeui.Reply {
				t.Helper()
				r := run(nativeui.Command{Kind: "open", Route: route})
				if r.Instance == "" || r.Screen == nil {
					t.Fatal(r)
				}
				return r
			}
			current := open(Root())
			for i := range 30 {
				total, km, count, prefix := int32(82), "18 km", 4, "/current"
				if i%2 == 1 {
					total, km, count, prefix = 38, "26 km", 3, "/previous"
				}
				screen := current.Screen
				if screen.Progress == nil || screen.Progress.Value != total || len(screen.Components) != 1 {
					t.Fatal(screen)
				}
				c := screen.Components[0]
				if c.ID != "distance" || c.Name != chart.Name || len(c.Destinations) != count || c.Destinations["canal"] != prefix+"/canal" {
					t.Fatal(c)
				}
				var s chart.Series
				if err := json.Unmarshal([]byte(c.Payload), &s); err != nil || len(s.Points) != count {
					t.Fatal(err, s)
				}
				detail := open(c.Destinations["canal"])
				if detail.Screen.Title != "Canal path" || !strings.Contains(detail.Screen.Text, km) {
					t.Fatal(detail.Screen)
				}
				run(nativeui.Command{Kind: "close", Instance: detail.Instance})
				action := nativeui.Command{Kind: "action", Instance: current.Instance, Action: "switch", RequestID: fmt.Sprintf("switch-%d", i)}
				run(action)
				action.Kind = "complete"
				run(action)
				next := open(Root())
				if next.Instance == current.Instance || len(next.Screen.Components) != 1 || next.Screen.Components[0].Payload == c.Payload {
					t.Fatal("screen did not refresh")
				}
				run(nativeui.Command{Kind: "close", Instance: current.Instance})
				action.Kind = "action"
				action.RequestID = fmt.Sprintf("late-%d", i)
				if late := send(action); late.Error == nil || late.Error.Code != "expired" {
					t.Fatalf("retired action: %+v", late)
				}
				current = next
			}
			run(nativeui.Command{Kind: "close", Instance: current.Instance})
		})
	}
	if _, err := Command("{}"); err == nil {
		t.Fatal("accepted command after stop")
	}
}
