package car_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/car"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	testSessionID = "car-0123456789abcdef0123456789abcdef"
	testEventID   = "carevt-fedcba9876543210fedcba9876543210"
)

func sampleListTemplate() *car.Template {
	return &car.Template{
		ID:    "root-list",
		Kind:  car.TemplateList,
		Title: "Favorites",
		Items: []car.ListItem{
			{ID: "row-1", Title: "Home", Subtitle: "12 min", ActionID: "nav-home"},
			{ID: "row-2", Title: "Work", ActionID: "nav-work"},
		},
		Actions: []car.Action{
			{ID: "refresh", Label: "Refresh", Primary: true},
		},
	}
}

func sampleGridTemplate() *car.Template {
	return &car.Template{
		ID:    "quick-grid",
		Kind:  car.TemplateGrid,
		Title: "Quick Actions",
		GridItems: []car.GridItem{
			{ID: "tile-1", Title: "Fuel", ActionID: "find-fuel"},
			{ID: "tile-2", Title: "Coffee", ActionID: "find-coffee"},
		},
	}
}

func sampleMessageTemplate() *car.Template {
	return &car.Template{
		ID:      "alert-msg",
		Kind:    car.TemplateMessage,
		Title:   "Charging Complete",
		Message: "Your vehicle reached 80% charge.",
		Actions: []car.Action{
			{ID: "ok", Label: "Dismiss", Primary: true},
		},
	}
}

func samplePaneTemplate() *car.Template {
	return &car.Template{
		ID:    "trip-pane",
		Kind:  car.TemplatePane,
		Title: "Trip Summary",
		PaneRows: []car.PaneRow{
			{ID: "eta", Title: "ETA", Subtitle: "14:20"},
			{ID: "dist", Title: "Distance", Subtitle: "18 km"},
		},
		Actions: []car.Action{
			{ID: "start", Label: "Start", Primary: true},
			{ID: "cancel", Label: "Cancel"},
		},
	}
}

func TestLibraryContractAndStaticLint(t *testing.T) {
	def := car.Definition()
	extensiontest.Check(t, def)
	problems := extensionlint.Static(def.Manifest, def.Assets)
	if len(problems) != 0 {
		t.Fatalf("extensionlint.Static reported problems: %v", problems)
	}
	if def.Manifest.Name != car.Name || def.Manifest.API != extension.APIVersion || def.Manifest.Kind != extension.ServiceKind {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
}

func TestOpaqueIDValidators(t *testing.T) {
	if !car.ValidSessionID(testSessionID) {
		t.Fatalf("expected valid session id: %s", testSessionID)
	}
	for _, bad := range []string{
		"",
		"car-",
		"car-0123456789abcdef0123456789abcde",
		"car-0123456789abcdef0123456789abcdef0",
		"car-0123456789ABCDEF0123456789ABCDEF",
		"car-0123456789abcdef0123456789abcdeg",
		"carevt-0123456789abcdef0123456789abcdef",
	} {
		if car.ValidSessionID(bad) {
			t.Errorf("ValidSessionID accepted %q", bad)
		}
	}

	if !car.ValidEventID(testEventID) {
		t.Fatalf("expected valid event id: %s", testEventID)
	}
	for _, bad := range []string{
		"",
		"carevt-",
		"carevt-fedcba9876543210fedcba987654321",
		"carevt-fedcba9876543210fedcba98765432100",
		"carevt-FEDCBA9876543210FEDCBA9876543210",
		"carevt-fedcba9876543210fedcba987654321z",
		"car-fedcba9876543210fedcba9876543210",
	} {
		if car.ValidEventID(bad) {
			t.Errorf("ValidEventID accepted %q", bad)
		}
	}
}

func TestTemplateValidationAllKindsAndDistractionLimits(t *testing.T) {
	// Valid templates for all 4 kinds, including boundary counts.
	validTemplates := []*car.Template{
		sampleListTemplate(),
		{
			ID:        "empty-list",
			Kind:      car.TemplateList,
			Title:     "Empty",
			EmptyText: "No recent destinations",
		},
		sampleGridTemplate(),
		sampleMessageTemplate(),
		samplePaneTemplate(),
	}
	// Max 12 list items.
	maxList := &car.Template{ID: "max-list", Kind: car.TemplateList, Title: strings.Repeat("a", car.MaxTitleBytes)}
	for i := range car.MaxListItems {
		maxList.Items = append(maxList.Items, car.ListItem{
			ID:       fmt.Sprintf("item-%d", i),
			Title:    strings.Repeat("b", car.MaxTitleBytes),
			Subtitle: strings.Repeat("c", car.MaxSubtitleBytes),
		})
	}
	validTemplates = append(validTemplates, maxList)
	// Max 8 grid items.
	maxGrid := &car.Template{ID: "max-grid", Kind: car.TemplateGrid, Title: "Grid"}
	for i := range car.MaxGridItems {
		maxGrid.GridItems = append(maxGrid.GridItems, car.GridItem{
			ID:       fmt.Sprintf("tile-%d", i),
			Title:    strings.Repeat("g", car.MaxGridTitleBytes),
			ActionID: fmt.Sprintf("act-%d", i),
		})
	}
	validTemplates = append(validTemplates, maxGrid)
	// Max 4 pane rows and 2 actions.
	maxPane := &car.Template{
		ID:    "max-pane",
		Kind:  car.TemplatePane,
		Title: "Pane",
		Actions: []car.Action{
			{ID: "a1", Label: strings.Repeat("x", car.MaxActionLabelBytes), Primary: true},
			{ID: "a2", Label: "Secondary"},
		},
	}
	for i := range car.MaxPaneRows {
		maxPane.PaneRows = append(maxPane.PaneRows, car.PaneRow{
			ID:       fmt.Sprintf("row-%d", i),
			Title:    "Row",
			Subtitle: strings.Repeat("s", car.MaxSubtitleBytes),
		})
	}
	validTemplates = append(validTemplates, maxPane)

	for _, tmpl := range validTemplates {
		if err := tmpl.Validate(); err != nil {
			t.Errorf("expected valid template %s (%s): %v", tmpl.ID, tmpl.Kind, err)
		}
	}

	// Build exceeding distraction limits.
	overList := *maxList
	overList.Items = append(append([]car.ListItem(nil), maxList.Items...), car.ListItem{ID: "item-12", Title: "Too many"})

	overGrid := *maxGrid
	overGrid.GridItems = append(append([]car.GridItem(nil), maxGrid.GridItems...), car.GridItem{ID: "tile-8", Title: "Too many", ActionID: "act-8"})

	overPane := *maxPane
	overPane.PaneRows = append(append([]car.PaneRow(nil), maxPane.PaneRows...), car.PaneRow{ID: "row-4", Title: "Too many"})

	invalidCases := []struct {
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
		{"message missing text", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"message too long", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: strings.Repeat("m", car.MaxMessageBytes+1), Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"message control char", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: "Line1\tLine2", Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"message missing action", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: "Hello"}},
		{"message forbids paneRows", car.Template{ID: "t", Kind: car.TemplateMessage, Title: "M", Message: "Hello", PaneRows: samplePaneTemplate().PaneRows, Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"pane empty rows", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"over 4 pane rows", overPane},
		{"pane missing action", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", PaneRows: samplePaneTemplate().PaneRows}},
		{"duplicate pane row id", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", PaneRows: []car.PaneRow{{ID: "p1", Title: "A"}, {ID: "p1", Title: "B"}}, Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"pane forbids message", car.Template{ID: "t", Kind: car.TemplatePane, Title: "P", PaneRows: samplePaneTemplate().PaneRows, Message: "no", Actions: []car.Action{{ID: "ok", Label: "OK"}}}},
		{"over 2 actions", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: "1"}, {ID: "a2", Label: "2"}, {ID: "a3", Label: "3"}}}},
		{"duplicate action id", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: "1"}, {ID: "a1", Label: "2"}}}},
		{"two primary actions", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: "1", Primary: true}, {ID: "a2", Label: "2", Primary: true}}}},
		{"action label too long", car.Template{ID: "t", Kind: car.TemplateList, Title: "L", Actions: []car.Action{{ID: "a1", Label: strings.Repeat("a", car.MaxActionLabelBytes+1)}}}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.tmpl.Validate(); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestAllOperationsRequestAndResultValidation(t *testing.T) {
	registry, err := extension.New(car.Definition())
	if err != nil {
		t.Fatal(err)
	}

	validPairs := []struct {
		name string
		req  car.Request
		res  car.Result
	}{
		{
			name: "status disconnected",
			req:  car.Request{Operation: car.Status},
			res:  car.Result{Available: true, Connected: false, State: car.SessionDisconnected, StackDepth: 0, PendingEvents: 1},
		},
		{
			name: "status foreground",
			req:  car.Request{Operation: car.Status},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 2, PendingEvents: 0},
		},
		{
			name: "set-root applied",
			req:  car.Request{Operation: car.SetRoot, Template: sampleListTemplate()},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: true},
		},
		{
			name: "push applied",
			req:  car.Request{Operation: car.Push, Template: sampleGridTemplate()},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 2, Applied: true},
		},
		{
			name: "pop applied",
			req:  car.Request{Operation: car.Pop},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: true},
		},
		{
			name: "pop refused at root",
			req:  car.Request{Operation: car.Pop},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: false},
		},
		{
			name: "pop-to-root applied",
			req:  car.Request{Operation: car.PopToRoot},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, Applied: true},
		},
		{
			name: "update applied",
			req:  car.Request{Operation: car.Update, Template: samplePaneTemplate()},
			res:  car.Result{Available: true, Connected: true, State: car.SessionBackground, SessionID: testSessionID, StackDepth: 3, Applied: true},
		},
		{
			name: "next-event empty",
			req:  car.Request{Operation: car.NextEvent},
			res:  car.Result{Available: true, Connected: true, State: car.SessionConnected, SessionID: testSessionID, StackDepth: 1, PendingEvents: 0, HasEvent: false},
		},
		{
			name: "next-event action",
			req:  car.Request{Operation: car.NextEvent},
			res: car.Result{
				Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 2, PendingEvents: 1, HasEvent: true,
				Event: &car.Event{ID: testEventID, SessionID: testSessionID, Kind: car.EventAction, ActionID: "nav-home", TemplateID: "root-list", TimestampMillis: 1700000000000},
			},
		},
		{
			name: "next-event template-popped",
			req:  car.Request{Operation: car.NextEvent},
			res: car.Result{
				Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, PendingEvents: 1, HasEvent: true,
				Event: &car.Event{ID: testEventID, SessionID: testSessionID, Kind: car.EventTemplatePopped, TemplateID: "quick-grid", TimestampMillis: 1700000000001},
			},
		},
		{
			name: "next-event disconnected while state disconnected",
			req:  car.Request{Operation: car.NextEvent},
			res: car.Result{
				Available: true, Connected: false, State: car.SessionDisconnected, StackDepth: 0, PendingEvents: 1, HasEvent: true,
				Event: &car.Event{ID: testEventID, SessionID: testSessionID, Kind: car.EventDisconnected, TimestampMillis: 1700000000002},
			},
		},
		{
			name: "acknowledge",
			req:  car.Request{Operation: car.Acknowledge, EventID: testEventID},
			res:  car.Result{Available: true, Connected: true, State: car.SessionForeground, SessionID: testSessionID, StackDepth: 1, PendingEvents: 0, Acknowledged: true},
		},
	}

	for _, tc := range validPairs {
		t.Run(tc.name, func(t *testing.T) {
			op, err := car.Service(tc.req)
			if err != nil {
				t.Fatalf("Service(%s): %v", tc.name, err)
			}
			if err := registry.ValidateService(*op); err != nil {
				t.Fatalf("ValidateService(%s): %v", tc.name, err)
			}
			encoded, err := json.Marshal(tc.res)
			if err != nil {
				t.Fatal(err)
			}
			if err := registry.AcceptService(*op, string(encoded)); err != nil {
				t.Fatalf("AcceptService(%s): %v", tc.name, err)
			}
			decoded, err := car.DecodeResult(string(encoded))
			if err != nil {
				t.Fatalf("DecodeResult(%s): %v", tc.name, err)
			}
			if err := tc.req.Accept(decoded); err != nil {
				t.Fatalf("Request.Accept(%s): %v", tc.name, err)
			}
		})
	}
}

func TestCrossOperationAndUnknownFieldRejections(t *testing.T) {
	registry, err := extension.New(car.Definition())
	if err != nil {
		t.Fatal(err)
	}

	// Invalid request payloads (unknown fields, trailing JSON, cross-operation forbidden fields).
	badPayloads := []string{
		`{}`,
		`{"operation":"unknown"}`,
		`{"operation":"status","extra":true}`,
		`{"operation":"status"} {}`,
		`{"operation":"status","eventId":"` + testEventID + `"}`,
		`{"operation":"status","template":{"id":"r","kind":"list","title":"T"}}`,
		`{"operation":"pop","eventId":"` + testEventID + `"}`,
		`{"operation":"pop-to-root","template":{"id":"r","kind":"list","title":"T"}}`,
		`{"operation":"next-event","eventId":"` + testEventID + `"}`,
		`{"operation":"set-root"}`,
		`{"operation":"set-root","template":{"id":"r","kind":"list","title":"T"},"eventId":"` + testEventID + `"}`,
		`{"operation":"push","template":{"id":"r","kind":"list","title":"T","unknownField":1}}`,
		`{"operation":"update"}`,
		`{"operation":"acknowledge"}`,
		`{"operation":"acknowledge","eventId":"bad-id"}`,
		`{"operation":"acknowledge","eventId":"` + testEventID + `","template":{"id":"r","kind":"list","title":"T"}}`,
	}
	for _, payload := range badPayloads {
		if err := registry.ValidateService(extension.ServiceOperation{Name: car.Name, Payload: payload}); err == nil {
			t.Errorf("ValidateService accepted invalid payload: %s", payload)
		}
	}

	// Invalid results against valid operations.
	statusOp, _ := car.Service(car.Request{Operation: car.Status})
	setRootOp, _ := car.Service(car.Request{Operation: car.SetRoot, Template: sampleListTemplate()})
	pushOp, _ := car.Service(car.Request{Operation: car.Push, Template: sampleGridTemplate()})
	popOp, _ := car.Service(car.Request{Operation: car.Pop})
	nextOp, _ := car.Service(car.Request{Operation: car.NextEvent})
	ackOp, _ := car.Service(car.Request{Operation: car.Acknowledge, EventID: testEventID})

	badResults := []struct {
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
	}

	for _, tc := range badResults {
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

	app, err := nativeui.NewWithExtensions("/", []extension.Definition{car.Definition()}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Car Control",
				Text:  "Car projection test screen",
				Actions: []nativeui.Action{
					{ID: "status", Label: "Status"},
					{ID: "set-root", Label: "Set Root"},
					{ID: "next", Label: "Next Event"},
					{ID: "ack", Label: "Acknowledge"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"status": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := car.Service(car.Request{Operation: car.Status})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "car", Extension: op}}, nil
			},
			"set-root": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := car.Service(car.Request{Operation: car.SetRoot, Template: sampleListTemplate()})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "car", Extension: op}}, nil
			},
			"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := car.Service(car.Request{Operation: car.NextEvent})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "car", Extension: op}}, nil
			},
			"ack": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := car.Service(car.Request{Operation: car.Acknowledge, EventID: testEventID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "car", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"car": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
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
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	session := nativeuitest.Open(t, app, "/", "android", car.Name)

	// 1. Set root: invalid result (stackDepth=6) rejected by Go policy; valid result accepted.
	issued := session.Action("set-root", nil)
	if issued.Error != nil || issued.Response.Service == nil || issued.Response.Service.Extension.Name != car.Name {
		t.Fatalf("unexpected set-root issue: %+v", issued)
	}
	rejected := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":6,"pendingEvents":0,"applied":true}`,
	})
	if rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("expected validation error for stackDepth=6, got %+v", rejected)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"applied":true}`,
	})
	if done.Error != nil || lastStatus != nativeui.EffectCompleted || !lastResult.Applied || lastResult.StackDepth != 1 {
		t.Fatalf("unexpected set-root settlement: %+v %+v", done, lastResult)
	}

	// 2. NextEvent delivers validated allowlisted action event.
	nextIssued := session.Action("next", nil)
	if nextIssued.Error != nil {
		t.Fatalf("next action error: %+v", nextIssued.Error)
	}
	nextDone := session.ServiceResult(nextIssued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":1,"hasEvent":true,"event":{"id":"` + testEventID + `","sessionId":"` + testSessionID + `","kind":"action","actionId":"nav-home","templateId":"root-list","timestampMillis":1700000000100}}`,
	})
	if nextDone.Error != nil || !lastResult.HasEvent || lastResult.Event == nil || lastResult.Event.ActionID != "nav-home" {
		t.Fatalf("unexpected next-event settlement: %+v %+v", nextDone, lastResult)
	}

	// 3. Acknowledge settles cleanly.
	ackIssued := session.Action("ack", nil)
	ackDone := session.ServiceResult(ackIssued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"available":true,"connected":true,"state":"foreground","sessionId":"` + testSessionID + `","stackDepth":1,"pendingEvents":0,"acknowledged":true}`,
	})
	if ackDone.Error != nil || !lastResult.Acknowledged || lastResult.PendingEvents != 0 {
		t.Fatalf("unexpected acknowledge settlement: %+v %+v", ackDone, lastResult)
	}

	// 4. Unsupported settlement passes cleanly without calling AcceptService.
	statusIssued := session.Action("status", nil)
	unsupported := session.ServiceResult(statusIssued, nativeui.ServiceResult{
		Status:  nativeui.EffectUnsupported,
		Message: "Car projection host bridge is unavailable.",
	})
	if unsupported.Error != nil || lastStatus != nativeui.EffectUnsupported {
		t.Fatalf("unexpected unsupported settlement: %+v status=%s", unsupported, lastStatus)
	}
}
