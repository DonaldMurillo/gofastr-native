package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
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

type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) record(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
}

func (r *recorder) actions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var actions []string
	for _, call := range r.calls {
		if !strings.HasSuffix(call, " screen") {
			actions = append(actions, call)
		}
	}
	return actions
}

func everything() map[nativeui.Capability]nativeui.Support {
	capabilities := map[nativeui.Capability]nativeui.Support{}
	capabilities["gofastr.maps/v1"] = nativeui.SupportAvailable
	capabilities["gofastr.arkit/v1"] = nativeui.SupportAvailable
	capabilities[nativeui.CapabilityContacts] = nativeui.SupportAvailable
	capabilities[nativeui.CapabilityView] = nativeui.SupportAvailable
	for _, capability := range KnownCapabilities {
		capabilities[capability] = nativeui.SupportAvailable
	}
	return capabilities
}

func reachable(t *testing.T, app *nativeui.App) []string {
	t.Helper()
	seen := map[string]bool{Root: true}
	queue := []string{Root}
	for index := 0; index < len(queue); index++ {
		screen, err := app.Render(context.Background(), queue[index], nil)
		if err != nil {
			t.Fatalf("render %s: %v", queue[index], err)
		}
		var next []string
		for _, component := range screen.Components {
			for _, destination := range component.Destinations {
				next = append(next, destination)
			}
		}
		for _, tab := range screen.Tabs {
			next = append(next, tab.Route)
		}
		if screen.List != nil {
			for _, row := range screen.List.OrderedRows() {
				if row.Destination != "" && !row.Disabled {
					next = append(next, row.Destination)
				}
			}
		}
		if screen.Table != nil {
			for _, row := range screen.Table.Rows {
				if row.Destination != "" && !row.Disabled {
					next = append(next, row.Destination)
				}
			}
		}
		if screen.Protection != nil {
			next = append(next, screen.Protection.LockRoute)
		}
		for _, destination := range next {
			if !seen[destination] {
				seen[destination] = true
				queue = append(queue, destination)
			}
		}
	}
	return append(queue, "/feedback/navigation/pushed", "/feedback/sheet/open", "/lists/board/cards/t01")
}

func TestEveryRouteRendersAndIsReachable(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	patterns := map[string]bool{}
	for _, destination := range reachable(t, app) {
		if _, err := app.Render(context.Background(), destination, nil); err != nil {
			t.Fatalf("render %s: %v", destination, err)
		}
		pattern, _ := app.RoutePattern(destination)
		patterns[pattern] = true
	}
	for _, route := range app.Describe() {
		if !patterns[route.Path] {
			t.Errorf("route %s is registered but not reachable from %s", route.Path, Root)
		}
	}
	for _, missing := range []string{"/feedback/present/nope", "/feedback/effects/nope", "/lists/rows/0", "/lists/rows/61"} {
		var failure *nativeui.ActionError
		if _, err := app.Render(context.Background(), missing, nil); !errors.As(err, &failure) || failure.Code != "not_found" {
			t.Fatalf("%s: %v", missing, err)
		}
	}
}

type session struct {
	t          *testing.T
	runtime    *nativeui.Runtime
	connection string
}

func connect(t *testing.T, app *nativeui.App, renderer string, capabilities map[nativeui.Capability]nativeui.Support) *session {
	t.Helper()
	return connectOperations(t, app, renderer, capabilities, nil)
}

func connectOperations(t *testing.T, app *nativeui.App, renderer string, capabilities map[nativeui.Capability]nativeui.Support, operations map[nativeui.Capability][]string) *session {
	t.Helper()
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
	mustErr(t, err)
	s := &session{t: t, runtime: runtime}
	hello := s.send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: capabilities, Operations: operations}})
	mustErrIf(t, hello.Error != nil, "hello: %+v", hello.Error)
	s.connection = hello.Connection
	return s
}

func (s *session) send(command nativeui.Command) nativeui.Reply {
	s.t.Helper()
	command.Version = nativeui.ProtocolVersion
	if command.Kind != "hello" {
		command.Connection = s.connection
	}
	encoded, _ := json.Marshal(command)
	response, err := s.runtime.CommandJSON(context.Background(), string(encoded))
	if err != nil {
		s.t.Fatal(err)
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(response), &reply); err != nil {
		s.t.Fatal(err)
	}
	return reply
}

func TestGridDemoNegotiatesAnOrdinaryList(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	const route = "/lists/grid"
	legacy, err := app.Render(t.Context(), route, nil)
	mustErrIf(t, err != nil || legacy.List == nil || legacy.List.Grid != nil, "legacy grid demo: %+v, %v", legacy, err)
	for _, renderer := range []string{"webview", "win32"} {
		caps := everything()
		if renderer == "webview" {
			caps[nativeui.CapabilityGrid] = nativeui.SupportFallback
		}
		s := connect(t, app, renderer, caps)
		reply := s.send(nativeui.Command{Kind: "open", Route: route})
		mustErrIf(t, reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil || (reply.Screen.List.Grid != nil) != (renderer == "win32") ||
			!slices.EqualFunc(legacy.List.Rows, reply.Screen.List.Rows, func(a, b nativeui.Row) bool { return a.ID == b.ID }),
			"%s grid demo: %+v", renderer, reply)
	}
}

func TestEveryDeclaredActionDispatchesAndCompletes(t *testing.T) {
	calls := &recorder{}
	app, err := newApp(calls.record)
	mustErr(t, err)
	android := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityClipboard:        {sharing.ClipboardRead, sharing.ClipboardWrite},
		nativeui.CapabilityFiles:            {nativeui.FileStreamOperation, nativeui.FileDocumentScanOperation},
		nativeui.CapabilityWindowBrightness: {"set", "reset"},
	})
	gpu := connectOperations(t, app, "gpu", everything(), map[nativeui.Capability][]string{nativeui.CapabilityOCR: {ocr.Recognize}})
	dispatched := map[string]bool{}
	for _, destination := range reachable(t, app) {
		s := android
		if destination == "/device/ocr" {
			s = gpu
		}
		opened := s.send(nativeui.Command{Kind: "open", Route: destination})
		mustErrIf(t, opened.Error != nil, "open %s: %+v", destination, opened.Error)
		screen := opened.Screen
		pattern, _ := app.RoutePattern(destination)
		type attempt struct {
			id   string
			row  string
			form map[string]string
		}
		var attempts []attempt
		values := map[string]string{}
		if screen.Form != nil {
			for _, field := range screen.Form.Fields {
				values[field.Key] = field.Value
			}
			if pattern == "/gallery/secure-text" {
				values["sample"] = "blue kite"
			}
			values["name"] = "Ada"
		}
		for _, action := range screen.Actions {
			if action.WindowRoute == "" {
				attempts = append(attempts, attempt{id: action.ID, form: values})
			}
		}
		if screen.List != nil {
			if screen.List.ReorderAction != "" {
				attempts = append(attempts, attempt{id: screen.List.ReorderAction, row: "pack", form: map[string]string{"moveBefore": "plan"}})
			}
			for _, row := range screen.List.OrderedRows() {
				for _, action := range append(append([]nativeui.RowAction(nil), row.LeadingActions...), row.TrailingActions...) {
					if !dispatched[pattern+" "+action.ID] {
						attempts = append(attempts, attempt{id: action.ID, row: row.ID})
						dispatched[pattern+" "+action.ID] = true
					}
				}
			}
		}
		if hook := screen.LoadEarlier; hook != nil {
			attempts = append(attempts, attempt{id: hook.Action, form: map[string]string{nativeui.LoadEarlierPageKey: hook.Page}})
		}
		if screen.Composer != nil {
			attempts = append(attempts, attempt{id: screen.Composer.Action, form: map[string]string{"body": "Hello"}})
		}
		if screen.View != nil {
			// One of each action a view node can send, with the values its renderer adds.
			tried := map[string]bool{}
			var walk func(nativeui.View)
			walk = func(node nativeui.View) {
				add := func(id string, values map[string]string) {
					if id != "" && !tried[id] {
						tried[id] = true
						attempts = append(attempts, attempt{id: id, form: values})
					}
				}
				add(node.Action, node.Values)
				if gestures := node.Gestures; gestures != nil {
					if gestures.OnTap != nil {
						add(gestures.OnTap.Action, gestures.OnTap.Values)
					}
					if gestures.DropTarget != nil {
						values := maps.Clone(gestures.DropTarget.Values)
						values["dragPayload"], values["dropTarget"], values[nativeui.DropBeforeKey], values[nativeui.DropAfterKey] = "t02", node.ID, "card-t01", ""
						// Drops run first: a demo control may refuse the move after it.
						if !tried[gestures.DropTarget.Action] {
							tried[gestures.DropTarget.Action] = true
							attempts = append([]attempt{{id: gestures.DropTarget.Action, form: values}}, attempts...)
						}
					}
				}
				for _, child := range node.Children {
					walk(child)
				}
			}
			walk(*screen.View)
		}
		for index, try := range attempts {
			fresh := s.send(nativeui.Command{Kind: "open", Route: destination})
			revision := uint64(1)
			request := strings.ReplaceAll(pattern, "/", "-") + "-" + try.id + "-" + string(rune('a'+index))
			command := nativeui.Command{Kind: "action", Instance: fresh.Instance, Revision: revision, RequestID: request, Action: try.id, Values: map[string]string{}}
			for key, value := range try.form {
				command.Values[key] = value
			}
			if try.row != "" {
				command.Values["row"] = try.row
			}
			reply := s.send(command)
			if reply.Error != nil {
				t.Fatalf("%s %s: %+v", destination, try.id, reply.Error)
			}
			dispatched[pattern+" "+try.id] = true
			command.Kind = "complete"
			if completed := s.send(command); completed.Error != nil {
				t.Fatalf("complete %s %s: %+v", destination, try.id, completed.Error)
			}
			s.send(nativeui.Command{Kind: "close", Instance: fresh.Instance})
		}
		s.send(nativeui.Command{Kind: "close", Instance: opened.Instance})
	}
	for _, route := range app.Describe() {
		for _, action := range route.Actions {
			if !dispatched[route.Path+" "+action] {
				t.Errorf("action %s on %s was never dispatched", action, route.Path)
			}
		}
	}
	if len(calls.actions()) < 20 {
		t.Fatalf("too few handler calls: %v", calls.actions())
	}
}

func TestValidationReturnsFieldKeys(t *testing.T) {
	app, _ := New()
	s := connect(t, app, "uikit", everything())
	opened := s.send(nativeui.Command{Kind: "open", Route: "/gallery/fields"})
	reply := s.send(nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "v", Action: "validate", Values: map[string]string{"name": " "}})
	mustErrIf(t, reply.Error == nil || reply.Error.Code != "validation" || reply.Error.Fields["name"] == "" || len(reply.Error.Fields) != 1, "validation: %+v", reply.Error)
}

func TestSimulatedUnknownSaveRequiresExplicitReset(t *testing.T) {
	calls := &recorder{}
	app, _ := newApp(calls.record)
	s := connect(t, app, "uikit", everything())
	opened := s.send(nativeui.Command{Kind: "open", Route: "/gallery/unknown"})
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "first", Action: "save", Values: map[string]string{"text": "Edited sample"}}
	if reply := s.send(command); reply.Error != nil || reply.Editor == nil || !reply.Editor.Pending {
		t.Fatalf("first save: %+v", reply)
	}
	retry := command
	retry.RequestID = "retry"
	if reply := s.send(retry); reply.Error == nil {
		t.Fatal("second save admitted before settlement")
	}
	command.Kind = "complete"
	first, second := s.send(command), s.send(command)
	mustErrIf(t, first.Error != nil || first.PresentationID == "" || first.Response == nil || first.Response.Presentation == nil ||
		first.Editor == nil || first.Editor.Unknown || first.Editor.Pending || first.Response.Saved != nil,
		"simulated loss: %+v", first)
	alert := first.Response.Presentation
	mustErrIf(t, alert.Dismissible || len(alert.Choices) != 1 || alert.Choices[0].ID != "reset" || alert.Choices[0].Label != "Reset demo",
		"expected a single reset choice: %+v", alert)
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	mustErrIf(t, string(firstJSON) != string(secondJSON), "complete is not read-only:\n%s\n%s", firstJSON, secondJSON)
	reset := nativeui.Command{Kind: "respond", Instance: opened.Instance, Revision: 1, RequestID: "reset", PresentationID: first.PresentationID}
	if reply := s.send(reset); reply.Error == nil {
		t.Fatal("dismissed the alert without resetting")
	}
	if reply := s.send(retry); reply.Error == nil || reply.Error.Code != "pending" {
		t.Fatalf("retry while awaiting reset: %+v", reply)
	}
	reset.Choice = "reset"
	if reply := s.send(reset); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	reset.Kind = "complete"
	if reply := s.send(reset); reply.Error != nil || reply.Response == nil || reply.Response.Saved != nil || reply.Response.Announcement != "Demo reset. Nothing was saved." {
		t.Fatalf("reset: %+v", reply)
	}
	if reply := s.send(command); reply.Error != nil || reply.PresentationID != "" || reply.Response == nil || reply.Response.Presentation != nil {
		t.Fatalf("replaying the original receipt restored the alert: %+v", reply)
	}
	leave := s.send(nativeui.Command{Kind: "leave", Instance: opened.Instance, Revision: 1})
	mustErrIf(t, leave.Error != nil || leave.Editor == nil || !leave.Editor.CanLeave || leave.Editor.Unknown, "cannot leave after reset: %+v", leave)
	if got := calls.actions(); !slices.Equal(got, []string{"/gallery/unknown save", "/gallery/unknown reset"}) {
		t.Fatalf("actions ran %v", got)
	}
}

func TestSimulatedUnknownSaveRepeatedResets(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	s := connect(t, app, "uikit", everything())
	// Save and Reset consume two receipts each. A single instance runs out after 32 cycles.
	// Editing the field before Save exercises dirty-draft cleanup on Reset so leaving does not prompt.
	var previous string
	for cycle := 1; cycle <= 45; cycle++ {
		opened := s.send(nativeui.Command{Kind: "open", Route: "/gallery/unknown"})
		instance := opened.Instance
		mustErrIf(t, opened.Error != nil || instance == "" || instance == previous, "cycle %d expected fresh instance: %+v", cycle, opened)
		edited := fmt.Sprintf("Edited sample %d", cycle)
		cp := s.send(nativeui.Command{Kind: "checkpoint", Instance: instance, Revision: 2, Values: map[string]string{"text": edited}})
		mustErrIf(t, cp.Error != nil || cp.Editor == nil || !cp.Editor.Dirty, "cycle %d checkpoint: %+v", cycle, cp)
		save := nativeui.Command{Kind: "action", Instance: instance, Revision: 2, RequestID: fmt.Sprintf("save-%d", cycle),
			Action: "save", Values: map[string]string{"text": edited}}
		if reply := s.send(save); reply.Error != nil {
			t.Fatalf("cycle %d save: %+v", cycle, reply.Error)
		}
		save.Kind = "complete"
		alert := s.send(save)
		mustErrIf(t, alert.Error != nil || alert.PresentationID == "" || alert.Response == nil || alert.Response.Presentation == nil ||
			alert.Editor == nil || alert.Editor.Pending || alert.Editor.Unknown,
			"cycle %d alert: %+v", cycle, alert)
		reset := nativeui.Command{Kind: "respond", Instance: instance, Revision: 2, RequestID: fmt.Sprintf("reset-%d", cycle),
			PresentationID: alert.PresentationID, Choice: "reset"}
		if reply := s.send(reset); reply.Error != nil {
			t.Fatalf("cycle %d reset: %+v", cycle, reply.Error)
		}
		reset.Kind = "complete"
		done := s.send(reset)
		mustErrIf(t, done.Error != nil || done.Response == nil || done.PresentationID != "" || done.Editor == nil ||
			done.Editor.Pending || done.Editor.Unknown || done.Editor.Dirty || !done.Editor.CanNavigate || !done.Editor.CanLeave,
			"cycle %d cannot leave cleanly: %+v", cycle, done)
		if nav := done.Response.Navigation; nav == nil || nav.Kind != "pop" || nav.Route != Root {
			t.Fatalf("cycle %d expected pop to Controls, got %+v", cycle, nav)
		}
		leave := s.send(nativeui.Command{Kind: "leave", Instance: instance, Revision: 2})
		mustErrIf(t, leave.Error != nil || leave.Editor == nil || !leave.Editor.CanLeave || leave.Editor.Dirty, "cycle %d leave after reset: %+v", cycle, leave)
		if reply := s.send(nativeui.Command{Kind: "close", Instance: instance}); reply.Error != nil {
			t.Fatalf("cycle %d close: %+v", cycle, reply.Error)
		}
		previous = instance
	}
}

func TestRequirementsAreHonest(t *testing.T) {
	app, _ := New()
	refusals := 0
	for _, destination := range reachable(t, app) {
		screen, err := app.Render(context.Background(), destination, nil)
		mustErr(t, err)
		for _, requirement := range screen.Requires {
			if requirement.Capability == nativeui.CapabilityNavigation || requirement.Capability == nativeui.CapabilityEditor {
				continue
			}
			calls := &recorder{}
			counted, _ := newApp(calls.record)
			capabilities := everything()
			capabilities[requirement.Capability] = nativeui.SupportUnavailable
			s := connect(t, counted, "android", capabilities)
			reply := s.send(nativeui.Command{Kind: "open", Route: destination})
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.Instance != "" {
				t.Fatalf("%s opened without %s: %+v", destination, requirement.Capability, reply)
			}
			if actions := calls.actions(); len(actions) != 0 {
				t.Fatalf("%s ran handlers while refused: %v", destination, actions)
			}
			refusals++
			if requirement.AllowFallback {
				capabilities[requirement.Capability] = nativeui.SupportFallback
				fallback := connect(t, counted, "android", capabilities)
				if reply := fallback.send(nativeui.Command{Kind: "open", Route: destination}); reply.Error != nil {
					t.Fatalf("%s refused a declared fallback for %s: %+v", destination, requirement.Capability, reply.Error)
				}
			}
		}
	}
	mustErrIf(t, refusals < 12, "only %d requirement checks ran", refusals)
	for destination, capability := range map[string]nativeui.Capability{"/device/files": nativeui.CapabilityFiles, "/device/clipboard": nativeui.CapabilityClipboard,
		"/device/share-text": nativeui.CapabilitySharing, "/device/protected": nativeui.CapabilityPrivacy, "/lists/live": nativeui.CapabilityLive,
		"/feedback/present/menu": nativeui.CapabilityPresentation, "/feedback/effects/haptic": nativeui.CapabilityHaptics, "/feedback/sheet": nativeui.CapabilitySheets} {
		screen, _ := app.Render(context.Background(), destination, nil)
		mustErrLogIf(t, !slices.ContainsFunc(screen.Requires, func(requirement nativeui.Requirement) bool { return requirement.Capability == capability }),
			"%s does not require %s", destination, capability)
	}
}

func TestGalleryNavigationPrompts(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	for _, path := range []string{Root, "/lists", "/feedback", "/device", "/feedback/effects", "/gallery/fields", "/gallery/document", "/gallery/unknown", "/feedback/present/alert", "/lists/live"} {
		screen, err := app.Render(t.Context(), path, nil)
		if err != nil || screen.Title == "" || screen.Prompt != "" {
			t.Errorf("%s: title %q, prompt %q, error %v", path, screen.Title, screen.Prompt, err)
		}
	}
}

func TestFileImportReportsOnlyTypeAndSize(t *testing.T) {
	app, _ := New()
	s := connect(t, app, "uikit", everything())
	opened := s.send(nativeui.Command{Kind: "open", Route: "/device/files"})
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "import", Action: "import"}
	s.send(command)
	command.Kind = "complete"
	task := s.send(command)
	mustErrIf(t, task.FileID == "", "file task: %+v", task)
	result := s.send(nativeui.Command{Kind: "file-result", Instance: opened.Instance, Revision: 1, RequestID: "picked", FileID: task.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: fileDocument("secret-name.txt", "text/plain", "private body")}})
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	encoded, _ := json.Marshal(result)
	mustErrIf(t, strings.Contains(string(encoded), "secret-name") || strings.Contains(string(encoded), "private body") || strings.Contains(string(encoded), "<script>") ||
		!strings.Contains(string(encoded), "12 bytes of text/plain"),
		"import reply: %s", encoded)
}

func TestClipboardReadActionFollowsNegotiatedSupport(t *testing.T) {
	const path = "/device/clipboard"
	app, _ := New()
	writeOnly := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{nativeui.CapabilityClipboard: {sharing.ClipboardWrite}})
	if opened := writeOnly.send(nativeui.Command{Kind: "open", Route: path}); opened.Error != nil || len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "copy" {
		t.Fatal("a write-only renderer must expose only Copy text")
	}
	reader := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{nativeui.CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite}})
	opened := reader.send(nativeui.Command{Kind: "open", Route: path})
	mustErrIf(t, opened.Error != nil || !slices.ContainsFunc(opened.Screen.Actions, func(action nativeui.Action) bool { return action.ID == "read" }), "Read clipboard is missing")
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "read", Action: "read"}
	if reply := reader.send(command); reply.Error != nil || reply.ServiceID != "" {
		t.Fatal("read action failed or bypassed admission")
	}
	command.Kind = "complete"
	task := reader.send(command)
	mustErrIf(t, task.Error != nil || task.ServiceID == "" || task.Response.Service.Clipboard.Operation != sharing.ClipboardRead, "expected an admitted clipboard read")
	result := reader.send(nativeui.Command{Kind: "service-result", Instance: opened.Instance, Revision: 1, RequestID: "observed", ServiceID: task.ServiceID,
		ServiceResult: &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "café"}}})
	mustErrIf(t, result.Error != nil || result.Response.Announcement != "Read 5 bytes of clipboard text." || result.Response.Saved != nil,
		"gallery must report only the byte count and leave storage alone")
}

func TestPresentationResultAnnouncesChoice(t *testing.T) {
	app, _ := New()
	s := connect(t, app, "uikit", everything())
	opened := s.send(nativeui.Command{Kind: "open", Route: "/feedback/present/multiple"})
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "show", Action: "show"}
	s.send(command)
	command.Kind = "complete"
	shown := s.send(command)
	mustErrIf(t, shown.PresentationID == "" || shown.Response == nil || shown.Response.Presentation == nil || shown.Response.Presentation.Selection == nil, "presentation: %+v", shown)
	reply := s.send(nativeui.Command{Kind: "respond", Instance: opened.Instance, Revision: 1, RequestID: "chose", PresentationID: shown.PresentationID,
		Choice: "choose", Selected: []string{"red", "green"}})
	mustErrIf(t, reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "You chose choose. Selected: green, red.",
		"respond: %+v %+v", reply.Error, reply.Response)
	tooMany := s.send(nativeui.Command{Kind: "open", Route: "/feedback/present/multiple"})
	command = nativeui.Command{Kind: "action", Instance: tooMany.Instance, Revision: 1, RequestID: "show2", Action: "show"}
	s.send(command)
	command.Kind = "complete"
	shown = s.send(command)
	if reply := s.send(nativeui.Command{Kind: "respond", Instance: tooMany.Instance, Revision: 1, RequestID: "three", PresentationID: shown.PresentationID,
		Choice: "choose", Selected: []string{"red", "green", "blue"}}); reply.Error == nil {
		t.Fatalf("three of two accepted: %+v", reply)
	}
}

func TestOCRActionFollowsNegotiatedSupport(t *testing.T) {
	const path = "/device/ocr"
	app, err := New()
	mustErr(t, err)
	for _, tc := range []struct {
		name, renderer string
		operations     map[nativeui.Capability][]string
		wantAction     bool
	}{
		{"gpu available", "gpu", map[nativeui.Capability][]string{nativeui.CapabilityOCR: {ocr.Recognize}}, true},
		{"win32 available", "win32", map[nativeui.Capability][]string{nativeui.CapabilityOCR: {ocr.Recognize}}, true},
		{"win32 unavailable", "win32", nil, false},
		{"appkit ignored", "appkit", map[nativeui.Capability][]string{nativeui.CapabilityOCR: {ocr.Recognize}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := connectOperations(t, app, tc.renderer, everything(), tc.operations)
			opened := s.send(nativeui.Command{Kind: "open", Route: path})
			mustErrIf(t, opened.Error != nil, "open %s: %+v", path, opened.Error)
			hasAction := slices.ContainsFunc(opened.Screen.Actions, func(a nativeui.Action) bool { return a.ID == ocr.Recognize })
			if hasAction != tc.wantAction {
				t.Fatalf("hasAction = %t, want %t (actions %+v)", hasAction, tc.wantAction, opened.Screen.Actions)
			}
		})
	}
}

func fileDocument(name, mediaType, body string) *files.Document {
	return &files.Document{Name: name, MediaType: mediaType, Data: []byte(body)}
}

func TestContactsDemo(t *testing.T) {
	demo := &state{saved: map[string]string{}}
	route := contactsRoute(demo)
	ctx := context.Background()
	request := nativeui.Request{}
	screen, err := route.Screen(ctx, request)
	mustErrIf(t, err != nil || screen.Actions[0].Label != "Choose contact" || screen.Requires[0].Capability != nativeui.CapabilityContacts, "screen: %+v %v", screen, err)
	result, err := route.Actions["choose"](ctx, request)
	mustErrIf(t, err != nil || result.Service == nil || result.Service.ID != "contact" || result.Service.Contacts == nil, "action: %+v %v", result, err)
	mustErr(t, result.Service.Validate())
	if got := result.Service.Contacts; got.Multiple || len(got.Fields) != 1 || got.Fields[0] != contacts.Phone {
		t.Fatalf("request: %+v", got)
	}
	respond := route.Services["contact"]
	if _, err := respond(ctx, request, nativeui.ServiceResult{Status: nativeui.EffectCancelled}); err != nil || demo.saved["contact"] != "" {
		t.Fatal("cancelled outcome changed selection")
	}
	selection := &contacts.Selection{Contacts: []contacts.Contact{{ID: "lookup", GivenName: "Ada", Phones: []contacts.Labeled{{Label: "Mobile", Value: "123"}}}}}
	if _, err := respond(ctx, request, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Contacts: selection}); err != nil {
		t.Fatal(err)
	}
	screen, err = route.Screen(ctx, request)
	mustErrIf(t, err != nil || !strings.Contains(screen.Text, "Ada\n123"), "selection not displayed: %+v %v", screen, err)
	if _, err := respond(ctx, request, nativeui.ServiceResult{Status: nativeui.EffectCancelled}); err != nil || !strings.Contains(demo.saved["contact"], "Ada") {
		t.Fatal("cancellation dropped the previous selection")
	}
}

func TestDocumentScanDemoFollowsNegotiatedSupport(t *testing.T) {
	const path = "/device/document-scan"
	app, err := New()
	mustErr(t, err)
	legacy, err := app.Render(t.Context(), path, nil)
	mustErr(t, err)
	mustErrIf(t, len(legacy.Actions) != 0 || !strings.Contains(legacy.Text, "native Android"), "legacy render unexpectedly exposed scan action: %+v", legacy)
	streamOnly := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation}})
	opened := streamOnly.send(nativeui.Command{Kind: "open", Route: path})
	mustErrIf(t, opened.Error != nil || len(opened.Screen.Actions) != 0, "stream-only renderer exposed scan action: %+v", opened)
	calls := &recorder{}
	counted, err := newApp(calls.record)
	mustErr(t, err)
	scanner := connectOperations(t, counted, "android", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDocumentScanOperation},
	})
	opened = scanner.send(nativeui.Command{Kind: "open", Route: path})
	mustErrIf(t, opened.Error != nil || len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "scan", "scanner renderer did not expose scan action: %+v", opened)
	const multiPagePDF = "%PDF-1.4\n% page 1\n% page 2\n%%EOF\n"
	dir := t.TempDir()
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "scan-1", Action: "scan"}
	if reply := scanner.send(command); reply.Error != nil || reply.FileID != "" {
		t.Fatalf("scan action failed or bypassed admission: %+v", reply)
	}
	command.Kind = "complete"
	task := scanner.send(command)
	mustErrIf(t, task.Error != nil || task.FileID == "" || task.Response == nil || task.Response.Files == nil || task.Response.Files.DocumentScan == nil,
		"expected admitted document scan: %+v", task)
	if got := task.Response.Files.DocumentScan; got.MaxPages != 4 || got.MaxBytes != files.MaxScanBytes {
		t.Fatalf("unexpected scan limits: %+v", got)
	}
	mustErr(t, filebridge.BeginImport(task.FileID, dir, "scan.pdf", "application/pdf"))
	mustErr(t, filebridge.WriteImport(task.FileID, []byte(multiPagePDF)))
	mustErr(t, filebridge.FinishImport(task.FileID))
	settled := scanner.send(nativeui.Command{
		Kind: "file-result", Instance: opened.Instance, Revision: 1, RequestID: "scan-done", FileID: task.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
	})
	want := fmt.Sprintf("Scanned PDF received, %d bytes.", len(multiPagePDF))
	mustErrIf(t, settled.Error != nil || settled.Response == nil || settled.Response.Announcement != want || settled.Response.Saved != nil,
		"scan completion = %+v, want %q", settled, want)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || !errors.Is(filebridge.Check(task.FileID), filebridge.ErrUnavailable) {
		t.Fatalf("scanned transfer survived completion: %v, %v", entries, err)
	}
	if !slices.Contains(calls.actions(), path+" scan-result") {
		t.Fatalf("scan continuation not recorded: %v", calls.actions())
	}
	for _, tc := range []struct {
		name         string
		status       nativeui.EffectStatus
		announcement string
	}{
		{"cancelled", nativeui.EffectCancelled, "Scan cancelled"},
		{"unsupported", nativeui.EffectUnsupported, "No camera app is available for scanning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			localCalls := &recorder{}
			localApp, _ := newApp(localCalls.record)
			s := connectOperations(t, localApp, "android", everything(), map[nativeui.Capability][]string{
				nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDocumentScanOperation},
			})
			screen := s.send(nativeui.Command{Kind: "open", Route: path})
			cmd := nativeui.Command{Kind: "action", Instance: screen.Instance, Revision: 1, RequestID: "req", Action: "scan"}
			s.send(cmd)
			cmd.Kind = "complete"
			issued := s.send(cmd)
			reply := s.send(nativeui.Command{
				Kind: "file-result", Instance: screen.Instance, Revision: 1, RequestID: "res", FileID: issued.FileID,
				FileResult: &nativeui.FileResult{Status: tc.status},
			})
			if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != tc.announcement {
				t.Fatalf("%s reply = %+v, want %q", tc.name, reply, tc.announcement)
			}
			if slices.Contains(localCalls.actions(), path+" scan-result") {
				t.Fatalf("continuation ran for %s", tc.name)
			}
		})
	}
}

func matrixList(t *testing.T, s *session, route string) *nativeui.List {
	t.Helper()
	reply := s.send(nativeui.Command{Kind: "open", Route: route})
	mustErrIf(t, reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil || reply.Screen.Text != "" ||
		reply.Screen.List.Footer != MatrixFooter || reply.Screen.List.SearchKey != "q",
		"open %s: %+v, screen %+v", route, reply.Error, reply.Screen)
	return reply.Screen.List
}

func TestMatrixNegotiatedSupport(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	caps := map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
		nativeui.CapabilitySectionedList: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable,
		nativeui.CapabilityCamera: nativeui.SupportUnavailable, nativeui.CapabilitySheets: nativeui.SupportFallback,
	}
	s := connectOperations(t, app, "uikit", caps, map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation}})
	list := matrixList(t, s, matrixPath)
	var headers []string
	for _, section := range list.Sections {
		headers = append(headers, section.Header)
	}
	mustErrIf(t, !slices.Equal(headers, []string{"Renderer & Protocol", "Status Summary", "UI & Controls", "Files & Media", "Device Services"}), "sections: %v", headers)
	renderer := list.Sections[0].Rows[0]
	mustErrIf(t, renderer.Title != "uikit" || renderer.Subtitle != "Protocol 1 · Negotiated", "renderer: %+v", renderer)
	builtins := nativeui.BuiltinCapabilities()
	summary := list.Sections[1].Rows
	wantCounts := []string{"4 available", "1 fallback", "1 unavailable", fmt.Sprintf("%d not advertised", len(builtins)-len(caps))}
	mustErrIf(t, !slices.EqualFunc(summary, wantCounts, func(row nativeui.Row, want string) bool { return row.Title == want }), "counts: %+v", summary)
	available := matrixList(t, s, summary[0].Destination).OrderedRows()
	mustErrIf(t, len(available) != 4 || slices.ContainsFunc(available, func(row nativeui.Row) bool { return row.Subtitle != "Available" }), "available filter: %+v", available)
	var ids []nativeui.Capability
	for _, section := range list.Sections[2:] {
		for _, row := range section.Rows {
			detail := s.send(nativeui.Command{Kind: "open", Route: row.Destination})
			if detail.Error != nil || detail.Screen == nil || detail.Screen.Title != row.Title || detail.Screen.List == nil || len(detail.Screen.List.Rows) != 1 || detail.Screen.List.Rows[0].Subtitle != row.Subtitle {
				t.Fatalf("detail for %s: %+v, %+v", row.Title, detail.Error, detail.Screen)
			}
			id := detail.Screen.List.Rows[0].Title
			ids = append(ids, nativeui.Capability(id))
			if id == string(nativeui.CapabilityFiles) && (row.Icon != nativeui.IconFile || section.ID != "media" || !strings.Contains(detail.Screen.List.Footer, nativeui.FileStreamOperation)) {
				t.Fatalf("files: %+v, %+v", row, detail.Screen)
			}
		}
	}
	slices.Sort(ids)
	mustErrIf(t, !slices.Equal(ids, builtins), "expected every built-in capability once, got %v", ids)
	for query, want := range map[string]string{"sheets/v1": "Fallback", "Camera": "Unavailable", " PRIVACY ": "Not advertised"} {
		reply := s.send(nativeui.Command{Kind: "open-collection", Route: matrixPath, Values: map[string]string{"q": query}})
		mustErrIf(t, reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil, "query %q: %+v", query, reply.Error)
		if rows := reply.Screen.List.OrderedRows(); len(rows) != 1 || rows[0].Subtitle != want {
			t.Errorf("query %q: %+v", query, rows)
		}
	}
	empty := matrixList(t, s, matrixPath+"?q=no-such-feature")
	mustErrIf(t, len(empty.OrderedRows()) != 0 || empty.Empty == "", "empty state: %+v", empty)
}

func TestMatrixWithoutSectionSupport(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	for _, renderer := range []string{"uikit", "appkit", "android", "win32", "gpu", "gtk", "webview", "tui"} {
		t.Run(renderer, func(t *testing.T) {
			caps := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable}
			for _, support := range []nativeui.Support{"", nativeui.SupportFallback, nativeui.SupportUnavailable} {
				if support != "" {
					caps[nativeui.CapabilitySectionedList] = support
				}
				list := matrixList(t, connect(t, app, renderer, caps), matrixPath)
				mustErrIf(t, len(list.Sections) != 0 || len(list.Rows) < len(nativeui.BuiltinCapabilities()) || list.Rows[0].Title != renderer, "support %q: %+v", support, list)
			}
		})
	}
}

func TestLegacyMatrixAndTextReport(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	screen, err := app.Render(t.Context(), matrixPath, nil)
	mustErrIf(t, err != nil || screen.List == nil || screen.List.Footer != MatrixFooter || screen.Text != "" || len(screen.Requires) != 0, "legacy screen: %+v, %v", screen, err)
	rows := screen.List.OrderedRows()
	mustErrIf(t, len(rows) != len(nativeui.BuiltinCapabilities())+2 || rows[0].Subtitle != LegacyRenderPath || rows[1].Title != fmt.Sprintf("%d unknown", len(rows)-2),
		"legacy summary: %+v", rows)
	for _, row := range rows[2:] {
		mustErrIf(t, row.Subtitle != "Unknown", "legacy render guessed support: %+v", row)
	}
	legacy := Matrix(t.Context())
	mustErrIf(t, !strings.HasPrefix(legacy, "Renderer: "+LegacyRenderPath+"\n\n") || !strings.Contains(legacy, "privacy/v1: "+LegacyRenderPath) || !strings.HasSuffix(legacy, MatrixFooter),
		"legacy report: %s", legacy)
	report, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Report", Text: Matrix(ctx)}, nil
	}})
	mustErr(t, err)
	s := connect(t, report, "webview", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
		nativeui.CapabilitySheets: nativeui.SupportFallback, nativeui.CapabilityCamera: nativeui.SupportUnavailable,
	})
	opened := s.send(nativeui.Command{Kind: "open", Route: "/"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	for _, want := range []string{"Renderer: webview, protocol 1", "sheets/v1: fallback", "camera/v1: unavailable", "editor/v1: available", "privacy/v1: not advertised", MatrixFooter} {
		if !strings.Contains(opened.Screen.Text, want) {
			t.Fatalf("report lacks %q:\n%s", want, opened.Screen.Text)
		}
	}
}

func TestUIKitBrightnessRouteCopyAndDispatch(t *testing.T) {
	app, err := New()
	mustErr(t, err)
	uikit := connectOperations(t, app, "uikit", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityWindowBrightness: {"set", "reset"},
	})
	opened := uikit.send(nativeui.Command{Kind: "open", Route: "/device/brightness"})
	mustErrIf(t, opened.Error != nil || opened.Screen == nil, "open uikit brightness: %+v", opened)
	if !strings.Contains(opened.Screen.Text, "entire display") {
		t.Fatalf("expected UIKit brightness screen to state display-wide scope, got %q", opened.Screen.Text)
	}
	for _, step := range []struct {
		action, reqID, resID, op string
		percent                  int
		msg, wantAnnounce        string
	}{
		{"set-brightness", "uikit-brightness-set", "uikit-brightness-set-res", "set", 40, "Display brightness set to 40% while this screen stays active.", "Display brightness set to 40%"},
		{"reset-brightness", "uikit-brightness-reset", "uikit-brightness-reset-res", "reset", -1, "Display brightness restored.", "Display brightness restored."},
	} {
		cmd := nativeui.Command{Kind: "action", Instance: opened.Instance, RequestID: step.reqID, Action: step.action}
		res := uikit.send(cmd)
		if res.Error == nil && res.ServiceID == "" {
			cmd.Kind = "complete"
			res = uikit.send(cmd)
		}
		mustErrIf(t, res.Error != nil || res.ServiceID == "" || res.Response == nil || res.Response.Service == nil || res.Response.Service.Brightness == nil, "%s: %+v", step.action, res)
		b := res.Response.Service.Brightness
		if string(b.Operation) != step.op || (step.percent >= 0 && (b.Percent == nil || *b.Percent != step.percent)) || (step.percent < 0 && b.Percent != nil) {
			t.Fatalf("%s unexpected brightness request: %+v", step.action, b)
		}
		settleCmd := nativeui.Command{
			Kind:          "service-result",
			Instance:      opened.Instance,
			RequestID:     step.resID,
			ServiceID:     res.ServiceID,
			ServiceResult: &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: step.msg},
		}
		settled := uikit.send(settleCmd)
		mustErrIf(t, settled.Error != nil || settled.Response == nil || !strings.Contains(settled.Response.Announcement, step.wantAnnounce), "%s settle: %+v", step.action, settled)
		settleCmd.Kind = "complete"
		if done := uikit.send(settleCmd); done.Error != nil {
			t.Fatalf("%s complete: %+v", step.action, done)
		}
	}
}
