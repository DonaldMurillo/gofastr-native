package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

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
	for _, capability := range KnownCapabilities {
		capabilities[capability] = nativeui.SupportAvailable
	}
	return capabilities
}

// reachable walks rows and tabs from Root with plain Render and returns every
// concrete destination in discovery order.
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
	return append(queue, "/feedback/navigation/pushed", "/feedback/sheet/open")
}

func TestEveryRouteRendersAndIsReachable(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	s := &session{t: t, runtime: runtime}
	hello := s.send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: capabilities, Operations: operations}})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	const route = "/lists/grid"
	legacy, err := app.Render(t.Context(), route, nil)
	if err != nil || legacy.List == nil || legacy.List.Grid != nil {
		t.Fatalf("legacy grid demo: %+v, %v", legacy, err)
	}
	for _, renderer := range []string{"webview", "win32"} {
		caps := everything()
		if renderer == "webview" {
			caps[nativeui.CapabilityGrid] = nativeui.SupportFallback
		}
		s := connect(t, app, renderer, caps)
		reply := s.send(nativeui.Command{Kind: "open", Route: route})
		if reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil ||
			(reply.Screen.List.Grid != nil) != (renderer == "win32") ||
			!slices.EqualFunc(legacy.List.Rows, reply.Screen.List.Rows, func(a, b nativeui.Row) bool { return a.ID == b.ID }) {
			t.Fatalf("%s grid demo: %+v", renderer, reply)
		}
	}
}

func TestEveryDeclaredActionDispatchesAndCompletes(t *testing.T) {
	calls := &recorder{}
	app, err := newApp(calls.record)
	if err != nil {
		t.Fatal(err)
	}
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
		if opened.Error != nil {
			t.Fatalf("open %s: %+v", destination, opened.Error)
		}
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
		for index, try := range attempts {
			// A fresh instance per action, so a pending file, service or
			// presentation task from one demo cannot block the next.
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
	if reply.Error == nil || reply.Error.Code != "validation" || reply.Error.Fields["name"] == "" || len(reply.Error.Fields) != 1 {
		t.Fatalf("validation: %+v", reply.Error)
	}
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
	if first.Error != nil || first.PresentationID == "" || first.Response == nil || first.Response.Presentation == nil ||
		first.Editor == nil || first.Editor.Unknown || first.Editor.Pending || first.Response.Saved != nil {
		t.Fatalf("simulated loss: %+v", first)
	}
	alert := first.Response.Presentation
	if alert.Dismissible || len(alert.Choices) != 1 || alert.Choices[0].ID != "reset" || alert.Choices[0].Label != "Reset demo" {
		t.Fatalf("expected a single reset choice: %+v", alert)
	}
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("complete is not read-only:\n%s\n%s", firstJSON, secondJSON)
	}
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
	if reply := s.send(reset); reply.Error != nil || reply.Response == nil || reply.Response.Saved != nil ||
		reply.Response.Announcement != "Demo reset. Nothing was saved." {
		t.Fatalf("reset: %+v", reply)
	}
	if reply := s.send(command); reply.Error != nil || reply.PresentationID != "" || reply.Response == nil || reply.Response.Presentation != nil {
		t.Fatalf("replaying the original receipt restored the alert: %+v", reply)
	}
	leave := s.send(nativeui.Command{Kind: "leave", Instance: opened.Instance, Revision: 1})
	if leave.Error != nil || leave.Editor == nil || !leave.Editor.CanLeave || leave.Editor.Unknown {
		t.Fatalf("cannot leave after reset: %+v", leave)
	}
	if got := calls.actions(); !slices.Equal(got, []string{"/gallery/unknown save", "/gallery/unknown reset"}) {
		t.Fatalf("actions ran %v", got)
	}
}

func TestSimulatedUnknownSaveRepeatedResets(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	s := connect(t, app, "uikit", everything())
	// Save and Reset consume two receipts each. A single instance runs out after 32 cycles.
	// Editing the field before Save exercises dirty-draft cleanup on Reset so leaving does not prompt.
	var previous string
	for cycle := 1; cycle <= 45; cycle++ {
		opened := s.send(nativeui.Command{Kind: "open", Route: "/gallery/unknown"})
		instance := opened.Instance
		if opened.Error != nil || instance == "" || instance == previous {
			t.Fatalf("cycle %d expected fresh instance: %+v", cycle, opened)
		}
		edited := fmt.Sprintf("Edited sample %d", cycle)
		cp := s.send(nativeui.Command{Kind: "checkpoint", Instance: instance, Revision: 2, Values: map[string]string{"text": edited}})
		if cp.Error != nil || cp.Editor == nil || !cp.Editor.Dirty {
			t.Fatalf("cycle %d checkpoint: %+v", cycle, cp)
		}
		save := nativeui.Command{Kind: "action", Instance: instance, Revision: 2, RequestID: fmt.Sprintf("save-%d", cycle),
			Action: "save", Values: map[string]string{"text": edited}}
		if reply := s.send(save); reply.Error != nil {
			t.Fatalf("cycle %d save: %+v", cycle, reply.Error)
		}
		save.Kind = "complete"
		alert := s.send(save)
		if alert.Error != nil || alert.PresentationID == "" || alert.Response == nil || alert.Response.Presentation == nil ||
			alert.Editor == nil || alert.Editor.Pending || alert.Editor.Unknown {
			t.Fatalf("cycle %d alert: %+v", cycle, alert)
		}
		reset := nativeui.Command{Kind: "respond", Instance: instance, Revision: 2, RequestID: fmt.Sprintf("reset-%d", cycle),
			PresentationID: alert.PresentationID, Choice: "reset"}
		if reply := s.send(reset); reply.Error != nil {
			t.Fatalf("cycle %d reset: %+v", cycle, reply.Error)
		}
		reset.Kind = "complete"
		done := s.send(reset)
		if done.Error != nil || done.Response == nil || done.PresentationID != "" || done.Editor == nil ||
			done.Editor.Pending || done.Editor.Unknown || done.Editor.Dirty || !done.Editor.CanNavigate || !done.Editor.CanLeave {
			t.Fatalf("cycle %d cannot leave cleanly: %+v", cycle, done)
		}
		if nav := done.Response.Navigation; nav == nil || nav.Kind != "pop" || nav.Route != Root {
			t.Fatalf("cycle %d expected pop to Controls, got %+v", cycle, nav)
		}
		leave := s.send(nativeui.Command{Kind: "leave", Instance: instance, Revision: 2})
		if leave.Error != nil || leave.Editor == nil || !leave.Editor.CanLeave || leave.Editor.Dirty {
			t.Fatalf("cycle %d leave after reset: %+v", cycle, leave)
		}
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
		if err != nil {
			t.Fatal(err)
		}
		for _, requirement := range screen.Requires {
			if requirement.Capability == nativeui.CapabilityNavigation || requirement.Capability == nativeui.CapabilityEditor {
				// hello refuses a renderer without these, so no connection lacks them.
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
	if refusals < 12 {
		t.Fatalf("only %d requirement checks ran", refusals)
	}
	// Screens with real device effects must declare what they need.
	for destination, capability := range map[string]nativeui.Capability{"/device/files": nativeui.CapabilityFiles, "/device/clipboard": nativeui.CapabilityClipboard,
		"/device/share-text": nativeui.CapabilitySharing, "/device/protected": nativeui.CapabilityPrivacy, "/lists/live": nativeui.CapabilityLive,
		"/feedback/present/menu": nativeui.CapabilityPresentation, "/feedback/effects/haptic": nativeui.CapabilityHaptics, "/feedback/sheet": nativeui.CapabilitySheets} {
		screen, _ := app.Render(context.Background(), destination, nil)
		if !slices.ContainsFunc(screen.Requires, func(requirement nativeui.Requirement) bool { return requirement.Capability == capability }) {
			t.Errorf("%s does not require %s", destination, capability)
		}
	}
}

func TestGalleryNavigationPrompts(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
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
	if task.FileID == "" {
		t.Fatalf("file task: %+v", task)
	}
	result := s.send(nativeui.Command{Kind: "file-result", Instance: opened.Instance, Revision: 1, RequestID: "picked", FileID: task.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: fileDocument("secret-name.txt", "text/plain", "private body")}})
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "secret-name") || strings.Contains(string(encoded), "private body") || strings.Contains(string(encoded), "<script>") ||
		!strings.Contains(string(encoded), "12 bytes of text/plain") {
		t.Fatalf("import reply: %s", encoded)
	}
}

func TestClipboardReadActionFollowsNegotiatedSupport(t *testing.T) {
	const path = "/device/clipboard"
	app, _ := New()
	writeOnly := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityClipboard: {sharing.ClipboardWrite},
	})
	if opened := writeOnly.send(nativeui.Command{Kind: "open", Route: path}); opened.Error != nil ||
		len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "copy" {
		t.Fatal("a write-only renderer must expose only Copy text")
	}
	reader := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite},
	})
	opened := reader.send(nativeui.Command{Kind: "open", Route: path})
	if opened.Error != nil || !slices.ContainsFunc(opened.Screen.Actions, func(action nativeui.Action) bool { return action.ID == "read" }) {
		t.Fatal("Read clipboard is missing")
	}
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "read", Action: "read"}
	if reply := reader.send(command); reply.Error != nil || reply.ServiceID != "" {
		t.Fatal("read action failed or bypassed admission")
	}
	command.Kind = "complete"
	task := reader.send(command)
	if task.Error != nil || task.ServiceID == "" || task.Response.Service.Clipboard.Operation != sharing.ClipboardRead {
		t.Fatal("expected an admitted clipboard read")
	}
	result := reader.send(nativeui.Command{Kind: "service-result", Instance: opened.Instance, Revision: 1, RequestID: "observed", ServiceID: task.ServiceID,
		ServiceResult: &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "café"}}})
	if result.Error != nil || result.Response.Announcement != "Read 5 bytes of clipboard text." || result.Response.Saved != nil {
		t.Fatal("gallery must report only the byte count and leave storage alone")
	}
}

func TestPresentationResultAnnouncesChoice(t *testing.T) {
	app, _ := New()
	s := connect(t, app, "uikit", everything())
	opened := s.send(nativeui.Command{Kind: "open", Route: "/feedback/present/multiple"})
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "show", Action: "show"}
	s.send(command)
	command.Kind = "complete"
	shown := s.send(command)
	if shown.PresentationID == "" || shown.Response == nil || shown.Response.Presentation == nil || shown.Response.Presentation.Selection == nil {
		t.Fatalf("presentation: %+v", shown)
	}
	reply := s.send(nativeui.Command{Kind: "respond", Instance: opened.Instance, Revision: 1, RequestID: "chose", PresentationID: shown.PresentationID,
		Choice: "choose", Selected: []string{"red", "green"}})
	if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "You chose choose. Selected: green, red." {
		t.Fatalf("respond: %+v %+v", reply.Error, reply.Response)
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
			if opened.Error != nil {
				t.Fatalf("open %s: %+v", path, opened.Error)
			}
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
