package car_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/car"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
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

const (
	testSessionID = "car-0123456789abcdef0123456789abcdef"
	testEventID   = "carevt-fedcba9876543210fedcba9876543210"
)

func sampleListTemplate() *car.Template {
	return &car.Template{
		ID: "root-list", Kind: car.TemplateList, Title: "Favorites",
		Items:   []car.ListItem{{ID: "row-1", Title: "Home", Subtitle: "12 min", ActionID: "nav-home"}, {ID: "row-2", Title: "Work", ActionID: "nav-work"}},
		Actions: []car.Action{{ID: "refresh", Label: "Refresh", Primary: true}},
	}
}

func sampleGridTemplate() *car.Template {
	return &car.Template{
		ID: "quick-grid", Kind: car.TemplateGrid, Title: "Quick Actions",
		GridItems: []car.GridItem{{ID: "tile-1", Title: "Fuel", ActionID: "find-fuel"}, {ID: "tile-2", Title: "Coffee", ActionID: "find-coffee"}},
	}
}

func sampleMessageTemplate() *car.Template {
	return &car.Template{
		ID: "alert-msg", Kind: car.TemplateMessage, Title: "Charging Complete",
		Message: "Your vehicle reached 80% charge.", Actions: []car.Action{{ID: "ok", Label: "Dismiss", Primary: true}},
	}
}

func samplePaneTemplate() *car.Template {
	return &car.Template{
		ID: "trip-pane", Kind: car.TemplatePane, Title: "Trip Summary",
		PaneRows: []car.PaneRow{{ID: "eta", Title: "ETA", Subtitle: "14:20"}, {ID: "dist", Title: "Distance", Subtitle: "18 km"}},
		Actions:  []car.Action{{ID: "start", Label: "Start", Primary: true}, {ID: "cancel", Label: "Cancel"}},
	}
}

func TestLibraryContractAndStaticLint(t *testing.T) {
	def := car.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Static(def.Manifest, def.Assets); len(problems) != 0 {
		t.Fatalf("extensionlint.Static reported problems: %v", problems)
	}
	if def.Manifest.Name != car.Name || def.Manifest.API != extension.APIVersion || def.Manifest.Kind != extension.ServiceKind {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
}

func TestOpaqueIDValidators(t *testing.T) {
	mustErrIf(t, !car.ValidSessionID(testSessionID), "expected valid session id: %s", testSessionID)
	for _, bad := range []string{
		"", "car-", "car-0123456789abcdef0123456789abcde", "car-0123456789abcdef0123456789abcdef0",
		"car-0123456789ABCDEF0123456789ABCDEF", "car-0123456789abcdef0123456789abcdeg", "carevt-0123456789abcdef0123456789abcdef",
	} {
		mustErrLogIf(t, car.ValidSessionID(bad), "ValidSessionID accepted %q", bad)
	}
	mustErrIf(t, !car.ValidEventID(testEventID), "expected valid event id: %s", testEventID)
	for _, bad := range []string{
		"", "carevt-", "carevt-fedcba9876543210fedcba987654321", "carevt-fedcba9876543210fedcba98765432100",
		"carevt-FEDCBA9876543210FEDCBA9876543210", "carevt-fedcba9876543210fedcba987654321z", "car-fedcba9876543210fedcba9876543210",
	} {
		mustErrLogIf(t, car.ValidEventID(bad), "ValidEventID accepted %q", bad)
	}
}

func TestTemplateValidationAllKindsAndDistractionLimits(t *testing.T) {
	maxList := &car.Template{ID: "max-list", Kind: car.TemplateList, Title: strings.Repeat("a", car.MaxTitleBytes)}
	for i := range car.MaxListItems {
		maxList.Items = append(maxList.Items, car.ListItem{ID: fmt.Sprintf("item-%d", i), Title: strings.Repeat("b", car.MaxTitleBytes), Subtitle: strings.Repeat("c", car.MaxSubtitleBytes)})
	}
	maxGrid := &car.Template{ID: "max-grid", Kind: car.TemplateGrid, Title: "Grid"}
	for i := range car.MaxGridItems {
		maxGrid.GridItems = append(maxGrid.GridItems, car.GridItem{ID: fmt.Sprintf("tile-%d", i), Title: strings.Repeat("g", car.MaxGridTitleBytes), ActionID: fmt.Sprintf("act-%d", i)})
	}
	maxPane := &car.Template{ID: "max-pane", Kind: car.TemplatePane, Title: "Pane", Actions: []car.Action{{ID: "a1", Label: strings.Repeat("x", car.MaxActionLabelBytes), Primary: true}, {ID: "a2", Label: "Secondary"}}}
	for i := range car.MaxPaneRows {
		maxPane.PaneRows = append(maxPane.PaneRows, car.PaneRow{ID: fmt.Sprintf("row-%d", i), Title: "Row", Subtitle: strings.Repeat("s", car.MaxSubtitleBytes)})
	}
	for _, tmpl := range []*car.Template{
		sampleListTemplate(), {ID: "empty-list", Kind: car.TemplateList, Title: "Empty", EmptyText: "No recent destinations"},
		sampleGridTemplate(), sampleMessageTemplate(), samplePaneTemplate(), maxList, maxGrid, maxPane,
	} {
		if err := tmpl.Validate(); err != nil {
			t.Errorf("expected valid template %s (%s): %v", tmpl.ID, tmpl.Kind, err)
		}
	}
	overList := *maxList
	overList.Items = append(append([]car.ListItem(nil), maxList.Items...), car.ListItem{ID: "item-12", Title: "Too many"})
	overGrid := *maxGrid
	overGrid.GridItems = append(append([]car.GridItem(nil), maxGrid.GridItems...), car.GridItem{ID: "tile-8", Title: "Too many", ActionID: "act-8"})
	overPane := *maxPane
	overPane.PaneRows = append(append([]car.PaneRow(nil), maxPane.PaneRows...), car.PaneRow{ID: "row-4", Title: "Too many"})
	okAction := []car.Action{{ID: "ok", Label: "OK"}}
	for _, tc := range []struct {
		name string
		tmpl car.Template
	}{
		{"invalid kind", car.Template{ID: "t", Kind: "map", Title: "Map"}},
		{"bad template id", car.Template{ID: "../escape", Kind: car.TemplateList, Title: "Bad"}},
		{"blank title", car.Template{ID: "t", Kind: car.TemplateList, Title: "   "}},
		{"title too long", car.Template{ID: "t", Kind: car.TemplateList, Title: strings.Repeat("x", car.MaxTitleBytes+1)}},
		{"title control char", car.Template{ID: "t", Kind: car.TemplateList, Title: "Hi\nthere"}},
		{"title nul char", car.Template{ID: "t", Kind: car.TemplateList, Title: "Hi\x00there"}},
		{"over 12 list items", overList},
		{"list emptyText too long", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", EmptyText: strings.Repeat("e", car.MaxEmptyTextBytes+1)}},
		{"list emptyText control char", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", EmptyText: "None\rhere"}},
		{"duplicate list item id", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Items: []car.ListItem{{ID: "r1", Title: "A"}, {ID: "r1", Title: "B"}}}},
		{"list item subtitle too long", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Items: []car.ListItem{{ID: "r1", Title: "A", Subtitle: strings.Repeat("s", car.MaxSubtitleBytes+1)}}}},
		{"list item bad actionId", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Items: []car.ListItem{{ID: "r1", Title: "A", ActionID: "bad id"}}}},
		{"list forbids message", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Message: "forbidden"}},
		{"list forbids gridItems", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", GridItems: sampleGridTemplate().GridItems}},
		{"list forbids paneRows", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", PaneRows: samplePaneTemplate().PaneRows}},
		{"empty grid", car.Template{ID: "t", Kind: car.TemplateGrid, Title: "G"}},
		{"over 8 grid items", overGrid},
		{"grid missing actionId", car.Template{ID: "t", Kind: car.TemplateGrid, Title: "G", GridItems: []car.GridItem{{ID: "g1", Title: "Tile"}}}},
		{"grid title too long", car.Template{ID: "t", Kind: car.TemplateGrid, Title: "G", GridItems: []car.GridItem{{ID: "g1", Title: strings.Repeat("t", car.MaxGridTitleBytes+1), ActionID: "a1"}}}},
		{"duplicate grid item id", car.Template{ID: "t", Kind: car.TemplateGrid, Title: "G", GridItems: []car.GridItem{{ID: "g1", Title: "A", ActionID: "a1"}, {ID: "g1", Title: "B", ActionID: "a2"}}}},
		{"grid forbids items", car.Template{ID: "t", Kind: car.TemplateGrid, Title: "G", GridItems: sampleGridTemplate().GridItems, Items: sampleListTemplate().Items}},
		{"message missing text", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Actions: okAction}},
		{"message too long", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: strings.Repeat("m", car.MaxMessageBytes+1), Actions: okAction}},
		{"message control char", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: "Line1\tLine2", Actions: okAction}},
		{"message missing action", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: "Hello"}},
		{"message forbids paneRows", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: "Hello", PaneRows: samplePaneTemplate().PaneRows, Actions: okAction}},
		{"pane empty rows", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", Actions: okAction}},
		{"over 4 pane rows", overPane},
		{"pane missing action", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", PaneRows: samplePaneTemplate().PaneRows}},
		{"duplicate pane row id", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", PaneRows: []car.PaneRow{{ID: "p1", Title: "A"}, {ID: "p1", Title: "B"}}, Actions: okAction}},
		{"pane forbids message", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", PaneRows: samplePaneTemplate().PaneRows, Message: "no", Actions: okAction}},
		{"over 2 actions", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: "1"}, {ID: "a2", Label: "2"}, {ID: "a3", Label: "3"}}}},
		{"duplicate action id", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: "1"}, {ID: "a1", Label: "2"}}}},
		{"two primary actions", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: "1", Primary: true}, {ID: "a2", Label: "2", Primary: true}}}},
		{"action label too long", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: strings.Repeat("a", car.MaxActionLabelBytes+1)}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.tmpl.Validate(); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestAllOperationsRequestAndResultValidation(t *testing.T) {
	registry, err := extension.New(car.Definition())
	mustErr(t, err)
	for _, tc := range []struct {
		name string
		req  car.Request
		res  car.Result
	}{
		{"status disconnected", car.Request{Operation: car.Status}, car.Result{Available: true, State: car.SessionDisconnected, PendingEvents: 1}},
		{"status foreground", car.Request{Operation: car.Status}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 2}},
		{"set-root applied", car.Request{Operation: car.SetRoot, Template: sampleListTemplate()}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: true}},
		{"push applied", car.Request{Operation: car.Push, Template: sampleGridTemplate()}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 2, Applied: true}},
		{"pop applied", car.Request{Operation: car.Pop}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: true}},
		{"pop refused at root", car.Request{Operation: car.Pop}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1}},
		{"pop-to-root applied", car.Request{Operation: car.PopToRoot}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: true}},
		{"update applied", car.Request{Operation: car.Update, Template: samplePaneTemplate()}, car.Result{Available: true, Connected: true, State: car.SessionBackground, SessionID: testSessionID, StackDepth: 3, Applied: true}},
		{"next-event empty", car.Request{Operation: car.NextEvent}, car.Result{Available: true, Connected: true, State: car.SessionConnected, SessionID: testSessionID, StackDepth: 1}},
		{"next-event action", car.Request{Operation: car.NextEvent}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 2, PendingEvents: 1, HasEvent: true, Event: &car.Event{ID: testEventID, SessionID: testSessionID, Kind: car.EventAction, ActionID: "nav-home", TemplateID: "root-list", TimestampMillis: 1700000000000}}},
		{"next-event template-popped", car.Request{Operation: car.NextEvent}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, PendingEvents: 1, HasEvent: true, Event: &car.Event{ID: testEventID, SessionID: testSessionID, Kind: car.EventTemplatePopped, TemplateID: "quick-grid", TimestampMillis: 1700000000001}}},
		{"next-event disconnected while state disconnected", car.Request{Operation: car.NextEvent}, car.Result{Available: true, State: car.SessionDisconnected, PendingEvents: 1, HasEvent: true, Event: &car.Event{ID: testEventID, SessionID: testSessionID, Kind: car.EventDisconnected, TimestampMillis: 1700000000002}}},
		{"acknowledge", car.Request{Operation: car.Acknowledge, EventID: testEventID}, car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Acknowledged: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := car.Service(tc.req)
			if err != nil || registry.ValidateService(*op) != nil {
				t.Fatalf("Service/Validate(%s): %v", tc.name, err)
			}
			encoded, err := json.Marshal(tc.res)
			mustErr(t, err)
			if err := registry.AcceptService(*op, string(encoded)); err != nil {
				t.Fatalf("AcceptService(%s): %v", tc.name, err)
			}
			decoded, err := car.DecodeResult(string(encoded))
			if err != nil || tc.req.Accept(decoded) != nil {
				t.Fatalf("DecodeResult/Accept(%s): %v", tc.name, err)
			}
		})
	}
}

func TestCrossOperationAndUnknownFieldRejections(t *testing.T) {
	registry, err := extension.New(car.Definition())
	mustErr(t, err)
	for _, payload := range []string{
		`{}`, `{"operation":"unknown"}`, `{"operation":"status","extra":true}`, `{"operation":"status"} {}`,
		`{"operation":"status","eventId":"` + testEventID + `"}`,
		`{"operation":"status","template":{"id":"r","kind":"list","title":"T"}}`,
		`{"operation":"pop","eventId":"` + testEventID + `"}`,
		`{"operation":"pop-to-root","template":{"id":"r","kind":"list","title":"T"}}`,
		`{"operation":"next-event","eventId":"` + testEventID + `"}`,
		`{"operation":"set-root"}`,
		`{"operation":"set-root","template":{"id":"r","kind":"list","title":"T"},"eventId":"` + testEventID + `"}`,
		`{"operation":"push","template":{"id":"r","kind":"list","title":"T","unknownField":1}}`,
		`{"operation":"update"}`, `{"operation":"acknowledge"}`, `{"operation":"acknowledge","eventId":"bad-id"}`,
		`{"operation":"acknowledge","eventId":"` + testEventID + `","template":{"id":"r","kind":"list","title":"T"}}`,
	} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: car.Name, Payload: payload}); err == nil {
			t.Errorf("ValidateService accepted invalid payload: %s", payload)
		}
	}
	statusOp, _ := car.Service(car.Request{Operation: car.Status})
	setRootOp, _ := car.Service(car.Request{Operation: car.SetRoot, Template: sampleListTemplate()})
	pushOp, _ := car.Service(car.Request{Operation: car.Push, Template: sampleGridTemplate()})
	popOp, _ := car.Service(car.Request{Operation: car.Pop})
	nextOp, _ := car.Service(car.Request{Operation: car.NextEvent})
	ackOp, _ := car.Service(car.Request{Operation: car.Acknowledge, EventID: testEventID})
	for _, tc := range []struct {
		name string
		op   *extension.ServiceOperation
		raw  string
	}{
		{"unknown field", statusOp, `{"available":true,"connected":false,"state":"disconnected","stackDepth":0,"pendingEvents":0,"extra":1}`},
		{"invalid state", statusOp, `{"available":true,"connected":true,"state":"driving","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":0}`},
		{"stackDepth > 5", statusOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":6,"pendingEvents":0}`},
		{"pendingEvents > 32", statusOp, `{"available":true,"connected":false,"state":"disconnected","stackDepth":0,"pendingEvents":33}`},
		{"disconnected with sessionId", statusOp, `{"available":true,"connected":false,"state":"disconnected","sessionId":"` + testSessionID + `","stackDepth":0,"pendingEvents":0}`},
		{"connected without valid sessionId", statusOp, `{"available":true,"connected":true,"state":"connected","sessionId":"car-short","stackDepth":0,"pendingEvents":0}`},
		{"unavailable but connected", statusOp, `{"available":false,"connected":true,"state":"connected","sessionId":"` + testSessionID + `","stackDepth":0,"pendingEvents":0}`},
		{"status forbids applied", statusOp, `{"available":true,"connected":false,"state":"disconnected","stackDepth":0,"pendingEvents":0,"applied":true}`},
		{"status forbids acknowledged", statusOp, `{"available":true,"connected":false,"state":"disconnected","stackDepth":0,"pendingEvents":0,"acknowledged":true}`},
		{"set-root applied with depth 2", setRootOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":2,"pendingEvents":0,"applied":true}`},
		{"push applied with depth 1", pushOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":0,"applied":true}`},
		{"pop applied with depth 5", popOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":5,"pendingEvents":0,"applied":true}`},
		{"next-event hasEvent without event", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true}`},
		{"next-event hasEvent false with pendingEvents", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":false}`},
		{"next-event bad eventId", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"bad","sessionId":"` + testSessionID + `","kind":"connected","timestampMillis":1000}}`},
		{"next-event lifecycle with actionId", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"` + testEventID + `","sessionId":"` + testSessionID + `","kind":"connected","actionId":"x","timestampMillis":1000}}`},
		{"next-event action without templateId", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"` + testEventID + `","sessionId":"` + testSessionID + `","kind":"action","actionId":"nav-home","timestampMillis":1000}}`},
		{"next-event popped with actionId", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"` + testEventID + `","sessionId":"` + testSessionID + `","kind":"template-popped","actionId":"x","templateId":"grid","timestampMillis":1000}}`},
		{"next-event zero timestamp", nextOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"` + testEventID + `","sessionId":"` + testSessionID + `","kind":"foreground","timestampMillis":0}}`},
		{"acknowledge forbids hasEvent", ackOp, `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":0,"acknowledged":true,"hasEvent":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := registry.AcceptService(*tc.op, tc.raw); err == nil {
				t.Fatalf("AcceptService accepted invalid result for %s: %s", tc.name, tc.raw)
			}
		})
	}
}

func TestNativeUITestEndToEndCarAdmission(t *testing.T) {
	var lastResult car.Result
	var lastStatus nativeui.EffectStatus
	handleReq := func(req car.Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := car.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "car", Extension: op}}, nil
		}
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{car.Definition()}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Car Control", Text: "Car projection test screen", Actions: []nativeui.Action{
				{ID: "status", Label: "Status"}, {ID: "set-root", Label: "Set Root"}, {ID: "next", Label: "Next Event"}, {ID: "ack", Label: "Acknowledge"},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"status":   handleReq(car.Request{Operation: car.Status}),
			"set-root": handleReq(car.Request{Operation: car.SetRoot, Template: sampleListTemplate()}),
			"next":     handleReq(car.Request{Operation: car.NextEvent}),
			"ack":      handleReq(car.Request{Operation: car.Acknowledge, EventID: testEventID}),
		},
		Services: map[string]nativeui.ServiceRespond{"car": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
			lastStatus = res.Status
			if res.Status == nativeui.EffectCompleted {
				decoded, err := car.DecodeResult(res.Extension)
				if err != nil {
					return nativeui.Result{}, err
				}
				lastResult = decoded
				return nativeui.Result{Announcement: fmt.Sprintf("state=%s depth=%d", decoded.State, decoded.StackDepth)}, nil
			}
			return nativeui.Result{Announcement: string(res.Status)}, nil
		}},
	})
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/", "android", car.Name)
	issued := session.Action("set-root", nil)
	mustErrIf(t, issued.Error != nil || issued.Response.Service == nil || issued.Response.Service.Extension.Name != car.Name, "unexpected set-root issue: %+v", issued)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":6,"pendingEvents":0,"applied":true}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for stackDepth=6, got %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"applied":true}`}); r.Error != nil || lastStatus != nativeui.EffectCompleted || !lastResult.Applied || lastResult.StackDepth != 1 {
		t.Fatalf("unexpected set-root settlement: %+v %+v", r, lastResult)
	}
	if r := session.ServiceResult(session.Action("next", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"` + testEventID + `","sessionId":"` + testSessionID + `","kind":"action","actionId":"nav-home","templateId":"root-list","timestampMillis":1700000000100}}`}); r.Error != nil || !lastResult.HasEvent || lastResult.Event == nil || lastResult.Event.ActionID != "nav-home" {
		t.Fatalf("unexpected next-event settlement: %+v %+v", r, lastResult)
	}
	if r := session.ServiceResult(session.Action("ack", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":0,"acknowledged":true}`}); r.Error != nil || !lastResult.Acknowledged || lastResult.PendingEvents != 0 {
		t.Fatalf("unexpected acknowledge settlement: %+v %+v", r, lastResult)
	}
	if r := session.ServiceResult(session.Action("status", nil), nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Car projection host bridge is unavailable."}); r.Error != nil || lastStatus != nativeui.EffectUnsupported {
		t.Fatalf("unexpected unsupported settlement: %+v status=%s", r, lastStatus)
	}
}

func TestAndroidCarTemplatePolicy(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"CarTemplatePolicy.java", filepath.Join("testdata", "CarTemplatePolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile CarTemplatePolicy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.CarTemplatePolicyTest").CombinedOutput()
	mustErrIf(t, err != nil, "run CarTemplatePolicyTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidCarAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}
	tmp := t.TempDir()
	rendererDir := filepath.Join(tmp, "renderer")
	mustErr(t, os.MkdirAll(rendererDir, 0o755))
	// Compile against only the public adapter API 2 surface (ExtensionHost and
	// Extensions) plus android.jar to prove GofastrCar uses no renderer internals.
	var sources []string
	for _, name := range []string{"ExtensionHost.java", "Extensions.java"} {
		content, err := renderandroid.Sources.ReadFile(name)
		mustErr(t, err)
		target := filepath.Join(rendererDir, name)
		mustErr(t, os.WriteFile(target, content, 0o600))
		sources = append(sources, target)
	}
	sources = append(sources, "CarTemplatePolicy.java", "GofastrCar.java")
	classes := filepath.Join(tmp, "classes")
	mustErr(t, os.MkdirAll(classes, 0o755))
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrCar against Android SDK (%s): %v\n%s", androidJar, err, output)
	}
	for _, className := range []string{"CarTemplatePolicy.class", "GofastrCar.class", "GofastrCar$CarHostBridge.class"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", className)
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("missing compiled class %s: %v", className, err)
		}
	}
}

func findAndroidJar() string {
	var roots []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(key); value != "" {
			roots = append(roots, value)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		var apis []int
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err == nil && api >= 24 {
				apis = append(apis, api)
			}
		}
		sort.Sort(sort.Reverse(sort.IntSlice(apis)))
		for _, api := range apis {
			jar := filepath.Join(platformsDir, "android-"+strconv.Itoa(api), "android.jar")
			if info, err := os.Stat(jar); err == nil && info.Mode().IsRegular() {
				return jar
			}
		}
	}
	return ""
}

const sentinelAckEventID = "carevt-00000000000000000000000000000000"

func TestIOSCarManifestAndAssets(t *testing.T) {
	t.Parallel()
	def := car.Definition()
	ios := def.Manifest.IOS
	wantSources := []string{"GofastrCar.swift", "CarTemplatePolicy.swift"}
	mustErrIf(t, ios.Factory != "GofastrCar" || !slices.Equal(ios.Sources, wantSources), "unexpected iOS car manifest: %+v", ios)
	for _, name := range wantSources {
		embedded, err := def.Assets.ReadFile(name)
		mustErrf(t, err, "read embedded %s", name)
		disk, err := os.ReadFile(name)
		mustErrIf(t, err != nil || !bytes.Equal(embedded, disk), "embedded %s differs from disk: %v", name, err)
	}
}

func TestIOSCarPolicyAndWireContract(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "car-policy")
	compile := exec.Command(swiftc, "CarTemplatePolicy.swift", filepath.Join("testdata", "main.swift"), "-o", binary)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile Swift car policy: %v\n%s", err, output)
	}
	listWithSlashes := &car.Template{
		ID:      "root-list",
		Kind:    car.TemplateList,
		Title:   "Home / Office",
		Items:   []car.ListItem{{ID: "row-1", Title: "Home / Garage", Subtitle: "12 min / 8 km", ActionID: "nav-home"}, {ID: "row-2", Title: "Work", ActionID: "nav-work"}},
		Actions: []car.Action{{ID: "refresh", Label: "Refresh", Primary: true}},
	}
	requests := []car.Request{
		{Operation: car.Status},
		{Operation: car.Status},
		{Operation: car.SetRoot, Template: listWithSlashes},
		{Operation: car.Push, Template: sampleGridTemplate()},
		{Operation: car.Push, Template: samplePaneTemplate()},
		{Operation: car.Update, Template: sampleMessageTemplate()},
		{Operation: car.Pop},
		{Operation: car.PopToRoot},
		{Operation: car.Pop},
		{Operation: car.NextEvent},
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},
		{Operation: car.NextEvent},
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},
		{Operation: car.NextEvent},
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},
		{Operation: car.NextEvent},
		{Operation: car.Status},
		{Operation: car.NextEvent},
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},
	}
	var cmdArgs []string
	for _, req := range requests {
		op, err := car.Service(req)
		mustErrf(t, err, "car.Service(%+v)", req)
		cmdArgs = append(cmdArgs, op.Payload)
	}
	output, err := exec.Command(binary, cmdArgs...).CombinedOutput()
	mustErrIf(t, err != nil, "run Swift car policy: %v\n%s", err, output)
	var replies []string
	if err := json.Unmarshal(bytes.TrimSpace(output), &replies); err != nil {
		t.Fatalf("decode Swift replies: %v\n%s", err, output)
	}
	mustErrIf(t, len(replies) != len(requests), "got %d Swift replies, want %d", len(replies), len(requests))
	def := car.Definition()
	var connectedSessionID string
	for i, req := range requests {
		if strings.Contains(replies[i], `\/`) {
			t.Fatalf("case %d (%s): reply escaped forward slashes: %s", i, req.Operation, replies[i])
		}
		op, err := car.Service(req)
		mustErr(t, err)
		if err := def.AcceptService(*op, replies[i]); err != nil {
			t.Fatalf("case %d (%s): AcceptService rejected Swift reply %s: %v", i, req.Operation, replies[i], err)
		}
		res, err := car.DecodeResult(replies[i])
		if err != nil {
			t.Fatalf("case %d (%s): DecodeResult(%s): %v", i, req.Operation, replies[i], err)
		}
		if err := req.Accept(res); err != nil {
			t.Fatalf("case %d (%s): Request.Accept: %v", i, req.Operation, err)
		}
		switch i {
		case 0:
			if res.Available || res.Connected || res.State != car.SessionDisconnected || res.StackDepth != 0 || res.PendingEvents != 0 {
				t.Fatalf("case 0 unexpected status: %+v", res)
			}
		case 1:
			if !res.Available || !res.Connected || res.State != car.SessionForeground || !car.ValidSessionID(res.SessionID) || res.PendingEvents != 2 {
				t.Fatalf("case 1 unexpected status: %+v", res)
			}
			connectedSessionID = res.SessionID
		case 2:
			if !res.Applied || res.StackDepth != 1 {
				t.Fatalf("case 2 unexpected set-root: %+v", res)
			}
		case 3:
			if !res.Applied || res.StackDepth != 2 {
				t.Fatalf("case 3 unexpected push grid: %+v", res)
			}
		case 4:
			if !res.Applied || res.StackDepth != 3 {
				t.Fatalf("case 4 unexpected push pane: %+v", res)
			}
		case 5:
			if !res.Applied || res.StackDepth != 3 {
				t.Fatalf("case 5 unexpected update message: %+v", res)
			}
		case 6:
			if !res.Applied || res.StackDepth != 2 || res.PendingEvents != 3 {
				t.Fatalf("case 6 unexpected pop: %+v", res)
			}
		case 7:
			if !res.Applied || res.StackDepth != 1 {
				t.Fatalf("case 7 unexpected pop-to-root: %+v", res)
			}
		case 8:
			if res.Applied || res.StackDepth != 1 {
				t.Fatalf("case 8 unexpected pop at root: %+v", res)
			}
		case 9:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventConnected || res.Event.SessionID != connectedSessionID {
				t.Fatalf("case 9 unexpected connected event: %+v", res)
			}
		case 10:
			if !res.Acknowledged || res.PendingEvents != 2 {
				t.Fatalf("case 10 unexpected ack: %+v", res)
			}
		case 11:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventForeground {
				t.Fatalf("case 11 unexpected foreground event: %+v", res)
			}
		case 12:
			if !res.Acknowledged || res.PendingEvents != 1 {
				t.Fatalf("case 12 unexpected ack: %+v", res)
			}
		case 13:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventAction || res.Event.ActionID != "ok" || res.Event.TemplateID != "alert-msg" {
				t.Fatalf("case 13 unexpected action event: %+v", res)
			}
		case 14:
			if !res.Acknowledged || res.PendingEvents != 0 {
				t.Fatalf("case 14 unexpected ack: %+v", res)
			}
		case 15:
			if res.HasEvent || res.Event != nil || res.PendingEvents != 0 || strings.Contains(replies[i], `"event"`) {
				t.Fatalf("case 15 unexpected empty next-event: %s", replies[i])
			}
		case 16:
			if res.Available || res.Connected || res.State != car.SessionDisconnected || res.SessionID != "" || res.StackDepth != 0 || res.PendingEvents != 1 {
				t.Fatalf("case 16 unexpected disconnected status: %+v", res)
			}
		case 17:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventDisconnected || res.Event.SessionID != connectedSessionID {
				t.Fatalf("case 17 unexpected disconnected event: %+v", res)
			}
		case 18:
			if !res.Acknowledged || res.PendingEvents != 0 {
				t.Fatalf("case 18 unexpected final ack: %+v", res)
			}
		}
	}
}

func TestIOSCarCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	def := car.Definition()
	catalog := filepath.Join(dir, "CarCatalog.swift")
	mustErr(t, os.WriteFile(catalog, []byte("import CarPlay\n"+
		"import UIKit\n\n"+
		"@MainActor\n"+
		"func installCar(controller: CPInterfaceController) {\n"+
		"    MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self])\n"+
		"    let delegate = GofastrCarPlaySceneDelegate()\n"+
		"    _ = delegate\n"+
		"    GofastrCar.installGridImageProvider { _, _ in nil }\n"+
		"    GofastrCar.didConnect(interfaceController: controller)\n"+
		"    GofastrCar.sceneWillEnterForeground()\n"+
		"    GofastrCar.sceneDidEnterBackground()\n"+
		"    GofastrCar.didDisconnect(interfaceController: controller)\n"+
		"    GofastrCar.teardown()\n"+
		"}\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile CarPlay adapter with UIKit host")
	extras := append([]string{catalog}, def.Manifest.IOS.Sources...)
	_, output, err := pre.CompileExtrasOutput(t.Context(), dir, true, nil, extras...)
	mustErrf(t, err, "compile CarPlay adapter with UIKit host")
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, src := range def.Manifest.IOS.Sources {
			mustErrIf(t, strings.Contains(line, src+":"), "unexpected compiler warning in %s:\n%s", src, line)
		}
	}
}
