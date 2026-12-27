package macos

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func writeFormControlFixtures(t *testing.T, dir string) string {
	t.Helper()
	rt := newGalleryRT(t)
	conn := helloAppKit(t, rt, []nativeui.Capability{
		nativeui.CapabilityDrafts, nativeui.CapabilityAnnouncement, nativeui.CapabilityPresentation,
		nativeui.CapabilitySheets, nativeui.CapabilityFiles, nativeui.CapabilityClipboard,
		nativeui.CapabilityOpenURL, nativeui.CapabilitySharing, nativeui.CapabilityNumberField,
		nativeui.CapabilitySecureTextField, nativeui.CapabilitySlider, nativeui.CapabilityProgress,
	}, nil)
	openRoute := func(route string) (string, nativeui.Reply) {
		wire, reply := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: route})
		if reply.Screen == nil {
			t.Fatalf("open %s returned nil screen: %s", route, wire)
		}
		return wire, reply
	}
	numberRaw, _ := openRoute("/gallery/number")
	secureRaw, _ := openRoute("/gallery/secure-text")
	sliderRaw, _ := openRoute("/gallery/slider")
	progress0Raw, progress0 := openRoute("/gallery/progress")
	advance := func(reqID string) string {
		runAppKitAction(t, rt, conn, progress0.Instance, reqID, "advance", nil)
		raw, _ := openRoute("/gallery/progress")
		return raw
	}
	_ = advance("adv-1")
	progress2Raw := advance("adv-2")
	_ = advance("adv-3")
	progress4Raw := advance("adv-4")
	path := filepath.Join(dir, "gallery-form-controls.json")
	must(t, os.WriteFile(path, mustVal(json.Marshal(map[string]string{
		"number": numberRaw, "secure": secureRaw, "slider": sliderRaw,
		"progress0": progress0Raw, "progress2": progress2Raw, "progress4": progress4Raw,
	}))(t), 0o600))
	return path
}

func TestAppKitFormControlGalleryContracts(t *testing.T) {
	var fixtures map[string]string
	must(t, json.Unmarshal(mustVal(os.ReadFile(writeFormControlFixtures(t, t.TempDir())))(t), &fixtures))
	for _, key := range []string{"number", "secure", "slider", "progress0", "progress2", "progress4"} {
		if !strings.Contains(fixtures[key], `"screen"`) {
			t.Fatalf("fixture %s missing screen payload: %s", key, fixtures[key])
		}
	}
	for k, wants := range map[string][]string{
		"number":    {`"min":-10.5`, `"max":10.5`},
		"secure":    {`"kind":"secure-text"`},
		"slider":    {`"step":3`},
		"progress2": {`"value":2`},
		"progress4": {`"value":4`},
	} {
		for _, want := range wants {
			if !strings.Contains(fixtures[k], want) {
				t.Fatalf("%s fixture missing %s: %s", k, want, fixtures[k])
			}
		}
	}
}

type galleryGridRichTextFixtures struct {
	GridInitial     string `json:"gridInitial"`
	GridChild       string `json:"gridChild"`
	GridReversed    string `json:"gridReversed"`
	RichTextInitial string `json:"richTextInitial"`
	RichTextRevised string `json:"richTextRevised"`
}

func buildGalleryGridRichTextFixtures(t *testing.T) galleryGridRichTextFixtures {
	t.Helper()
	rt := newGalleryRT(t)
	conn := helloAppKit(t, rt, []nativeui.Capability{
		nativeui.CapabilityDrafts, nativeui.CapabilityAnnouncement, nativeui.CapabilityPresentation,
		nativeui.CapabilitySheets, nativeui.CapabilityGrid, nativeui.CapabilityRichText,
	}, nil)
	gridInitial, gridOpen := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/grid"})
	runAppKitAction(t, rt, conn, gridOpen.Instance, "req-reverse", "reverse", map[string]string{"selected": "[]"})
	gridReversed, _ := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/grid"})
	gridChild, _ := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/rows/3"})
	richInitial, richOpen := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/rich-text"})
	runAppKitAction(t, rt, conn, richOpen.Instance, "req-hours", "update", map[string]string{})
	richRevised, _ := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/rich-text"})
	return galleryGridRichTextFixtures{gridInitial, gridChild, gridReversed, richInitial, richRevised}
}

func writeGalleryGridRichTextFixtures(t *testing.T, dir string) string {
	t.Helper()
	data := mustVal(json.Marshal(struct {
		galleryGridRichTextFixtures
		Collection map[string]string `json:"collection"`
	}{buildGalleryGridRichTextFixtures(t), buildGridCollectionFixtures(t)}))(t)
	path := filepath.Join(dir, "gallery_grid_richtext.json")
	must(t, os.WriteFile(path, data, 0o600))
	return path
}

func buildGridCollectionFixtures(t *testing.T) map[string]string {
	t.Helper()
	render := func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		query := strings.TrimSpace(request.Values["q"])
		if request.Values != nil {
			request.Values["q"] = query
		}
		stock := request.Values["stock"]
		if stock == "" {
			stock = "false"
		}
		list := &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 2}, SearchKey: "q", Empty: "No tiles here.",
			Filters:   []nativeui.Field{{Key: "stock", Label: "In stock", Kind: "toggle", Value: stock}},
			Selection: &nativeui.Selection{Key: "selected"},
			Paging:    &nativeui.Paging{Key: "page", Label: "Load More"},
		}
		if query != "none" {
			list.Rows = []nativeui.Row{{ID: "a", Title: "Alpha"}, {ID: "b", Title: "Beta", Destination: "/child"}}
		}
		if request.Values["page"] == "" {
			list.Paging.Next = "more"
		} else {
			list.Rows = append(list.Rows, nativeui.Row{ID: "c", Title: "Gamma"})
		}
		if request.Route == "/invalid" {
			list.Rows[1].LeadingActions = []nativeui.RowAction{{ID: "pin", Label: "Pin"}}
			list.Rows[1].TrailingActions = []nativeui.RowAction{{ID: "archive", Label: "Archive"}}
		}
		return nativeui.Screen{Route: request.Route, Title: "Tiles", List: list, Actions: []nativeui.Action{{ID: "save", Label: "Save selection", Primary: true}}}, nil
	}
	save := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	actions := map[string]nativeui.Handle{"save": save, "pin": save, "archive": save}
	ordinaryList := func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		s := nativeui.Screen{
			Title:   "Choices",
			List:    &nativeui.List{Rows: []nativeui.Row{{ID: "a", Title: "Alpha"}, {ID: "b", Title: "Beta"}}, Selection: &nativeui.Selection{Key: "selected", Selected: []string{"a", "b"}}},
			Actions: []nativeui.Action{{ID: "submit", Label: "Submit choices", Primary: true}},
		}
		if request.Route == "/deeper" {
			s.Actions = []nativeui.Action{{ID: "inspect", Label: "Inspect rows", Primary: true}, {ID: "show-sheet", Label: "Show choices sheet", Icon: "info"}}
		}
		return s, nil
	}
	app := mustVal(nativeui.New("/collection",
		nativeui.Route{Path: "/collection", Screen: render, Actions: actions},
		nativeui.Route{Path: "/invalid", Screen: render, Actions: actions},
		nativeui.Route{Path: "/child", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Child", Text: "Child", Actions: []nativeui.Action{{ID: "deeper", Label: "Open deeper", Primary: true}}}, nil
		}, Actions: map[string]nativeui.Handle{"deeper": save}},
		nativeui.Route{Path: "/deeper", Screen: ordinaryList, Actions: map[string]nativeui.Handle{"inspect": save, "show-sheet": save}},
		nativeui.Route{Path: "/sheet", Screen: ordinaryList, Actions: map[string]nativeui.Handle{"submit": save}},
	))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	conn := helloAppKit(t, rt, []nativeui.Capability{nativeui.CapabilitySheets, nativeui.CapabilityGrid}, nil)
	fixtures := make(map[string]string)
	for _, tc := range []struct {
		name, route string
		values      map[string]string
	}{
		{"initial", "/collection", nil}, {"page", "/collection", map[string]string{"page": "more"}},
		{"search", "/collection", map[string]string{"q": "  fruit  "}}, {"filter", "/collection", map[string]string{"q": "fruit", "stock": "true"}},
		{"empty", "/collection", map[string]string{"q": "none"}}, {"child", "/child", nil}, {"deeper", "/deeper", nil}, {"sheet", "/sheet", nil},
	} {
		wire, reply := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: tc.route, Values: tc.values})
		if reply.Screen == nil || reply.Instance == "" {
			t.Fatalf("open %s: %s", tc.name, wire)
		}
		fixtures[tc.name] = wire
		if (tc.name == "deeper" || tc.name == "sheet") && reply.Screen.Values["selected"] != `["a","b"]` {
			t.Fatalf("%s preselected IDs: got %q", tc.name, reply.Screen.Values["selected"])
		}
		if tc.name == "empty" {
			if !strings.Contains(wire, `"rows":[]`) {
				t.Fatalf("runtime did not normalize empty rows: %s", wire)
			}
			reply.Screen.List.Rows = nil
			raw := string(mustVal(json.Marshal(reply))(t))
			if !strings.Contains(raw, `"rows":null`) {
				t.Fatalf("marshal null rows: %s", raw)
			}
			fixtures["emptyNull"] = raw
		}
	}
	if wire, rejected := sendMacCmd(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/invalid"}); rejected.Error == nil || rejected.Instance != "" || rejected.Screen != nil {
		t.Fatalf("runtime admitted swipe actions on grid rows: %s", wire)
	}
	invalid := mustVal(render(t.Context(), nativeui.Request{Route: "/invalid"}))(t)
	fixtures["rejected"] = string(mustVal(json.Marshal(nativeui.Reply{Version: 1, Instance: "invalid", Screen: &invalid}))(t))
	return fixtures
}

func TestAppKitGridCollectionRuntime(t *testing.T) {
	buildGridCollectionFixtures(t)
}

func TestAppKitGalleryGridAndRichTextNegotiation(t *testing.T) {
	fixtures := buildGalleryGridRichTextFixtures(t)
	var gridInitial, gridReversed, richInitial, richRevised nativeui.Reply
	for _, pair := range []struct {
		raw string
		dst *nativeui.Reply
	}{{fixtures.GridInitial, &gridInitial}, {fixtures.GridReversed, &gridReversed}, {fixtures.RichTextInitial, &richInitial}, {fixtures.RichTextRevised, &richRevised}} {
		must(t, json.Unmarshal([]byte(pair.raw), pair.dst))
	}
	if gridInitial.Screen == nil || gridInitial.Screen.Title != "Fruit grid" || gridInitial.Screen.List == nil || gridInitial.Screen.List.Grid == nil ||
		gridInitial.Screen.List.Grid.Columns != 4 || len(gridInitial.Screen.List.Rows) != 6 {
		t.Fatalf("unexpected initial grid screen: %+v", gridInitial.Screen)
	}
	if gridReversed.Screen == nil || gridReversed.Screen.List == nil || gridReversed.Screen.List.Rows[0].ID != "lemons" || gridReversed.Screen.List.Rows[5].ID != "pears" {
		t.Fatalf("unexpected reversed grid screen: %+v", gridReversed.Screen)
	}
	if richInitial.Screen == nil || len(richInitial.Screen.RichText) != 2 || !richInitial.Screen.RichText[0].Bold || richInitial.Screen.RichText[0].Text != "Saturday" {
		t.Fatalf("unexpected initial rich text screen: %+v", richInitial.Screen)
	}
	if richRevised.Screen == nil || richRevised.Screen.RichText.PlainText() == richInitial.Screen.RichText.PlainText() {
		t.Fatalf("rich text did not refresh on Switch hours: %+v", richRevised.Screen)
	}
}

type emittedReorder struct {
	Action string            `json:"action"`
	Values map[string]string `json:"values"`
}

func prepareSectionedListFixtures(t *testing.T, dir string) (*nativeui.Runtime, string, string) {
	t.Helper()
	rt := newGalleryRT(t)
	conn := helloAppKit(t, rt, []nativeui.Capability{nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder}, nil)
	writeFixture := func(name, content string) { must(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)) }
	sectionsInitialJSON, sectionsInitial := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/sections"})
	writeFixture("gallery_sections_initial.json", sectionsInitialJSON)
	runAppKitAction(t, rt, conn, sectionsInitial.Instance, "req-reverse", "reverse", map[string]string{"selected": `["budget","venue"]`})
	sectionsReversedJSON, sectionsReversed := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/sections"})
	writeFixture("gallery_sections_reversed.json", sectionsReversedJSON)
	runAppKitAction(t, rt, conn, sectionsReversed.Instance, "req-done", "done", map[string]string{"row": "budget", "selected": `["budget","venue"]`})
	sectionsMovedJSON, _ := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/sections"})
	writeFixture("gallery_sections_moved.json", sectionsMovedJSON)
	reorderInitialJSON, reorderInitial := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/reorder"})
	writeFixture("gallery_reorder_initial.json", reorderInitialJSON)
	return rt, conn, reorderInitial.Instance
}

func verifyEmittedReorders(t *testing.T, dir string, rt *nativeui.Runtime, conn, instance string) {
	t.Helper()
	var emitted []emittedReorder
	must(t, json.Unmarshal(mustVal(os.ReadFile(filepath.Join(dir, "emitted_reorders.json")))(t), &emitted))
	if len(emitted) != 2 {
		t.Fatalf("emitted %d reorders, want 2: %+v", len(emitted), emitted)
	}
	reopenOrder := func() (string, []string) {
		_, reply := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/lists/reorder"})
		var ids []string
		for _, row := range reply.Screen.List.Rows {
			ids = append(ids, row.ID)
		}
		return reply.Instance, ids
	}
	for i, tc := range []struct {
		reqID string
		want  []string
	}{{"appkit-move-up", []string{"pack", "plan", "meet", "archived"}}, {"appkit-move-down", []string{"plan", "pack", "meet", "archived"}}} {
		completed := runAppKitAction(t, rt, conn, instance, tc.reqID, emitted[i].Action, emitted[i].Values)
		if completed.Response == nil || completed.Response.Announcement != "Moved Pack supplies." {
			t.Fatalf("%s announcement = %+v", tc.reqID, completed.Response)
		}
		var ids []string
		instance, ids = reopenOrder()
		if !slices.Equal(ids, tc.want) {
			t.Fatalf("%s order = %v, want %v", tc.reqID, ids, tc.want)
		}
	}
	if _, badReply := sendMacCmd(t, rt, nativeui.Command{Kind: "action", Connection: conn, Instance: instance, RequestID: "appkit-move-disabled",
		Action: "move", Values: map[string]string{"row": "meet", "moveAfter": "archived"}}); badReply.Error == nil || badReply.Error.Code != "conflict" {
		t.Fatalf("disabled-neighbor move = %+v, want conflict", badReply)
	}
}

func TestTableCapabilityAndGalleryFixture(t *testing.T) {
	_ = readMacSrc(t, "GofastrMacTable.swift")
	if !strings.Contains(readMacSrc(t, "GofastrMac.swift"), `"table/v1": "available"`) {
		t.Fatal(`GofastrMac.swift does not advertise "table/v1": "available"`)
	}
	rt := newGalleryRT(t)
	conn := helloAppKit(t, rt, []nativeui.Capability{nativeui.CapabilityTable}, nil)
	_, opened := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/table"})
	if opened.Screen == nil || opened.Screen.Table == nil || len(opened.Screen.Table.Columns) != 3 || len(opened.Screen.Table.Rows) != 3 {
		t.Fatalf("unexpected gallery table: %+v", opened)
	}
}

func writeTableFixtures(t *testing.T, dir string) {
	t.Helper()
	rt := newGalleryRT(t)
	conn := helloAppKit(t, rt, []nativeui.Capability{nativeui.CapabilityTable}, nil)
	galleryReply, _ := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/table"})
	edgeScreen := nativeui.Screen{
		Route: "/edge-table", Title: "Edge Cases", Values: map[string]string{"pick": `["r_zero"]`},
		Actions: []nativeui.Action{{ID: "apply", Label: "Apply", Primary: true}},
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{
				{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
				{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
				{ID: "unit", Label: "Unit"},
			},
			Order:     nativeui.TableOrder{Column: "count", Descending: true},
			Selection: &nativeui.Selection{Key: "pick", Selected: []string{"r_zero"}, Maximum: 1},
			Rows: []nativeui.TableRow{
				{ID: "r_max", Cells: []string{"box", "9223372036854775807", "u"}, Destination: "/item/max"},
				{ID: "r_neg10", Cells: []string{"Tape", "-10", "u"}, Destination: "/item/neg10"},
				{ID: "r_tie1", Cells: []string{"box", "02", "u"}},
				{ID: "r_min", Cells: []string{"e\u0301", "-9223372036854775808", "u"}, Destination: "/item/min"},
				{ID: "r_disabled", Cells: []string{"Beta", "10", "u"}, Destination: "/item/disabled", Disabled: true},
				{ID: "r_tie2", Cells: []string{"\u00e9", "2", "u"}, Destination: "/item/tie2"},
				{ID: "r_zero", Cells: []string{"alpha", "0", "u"}, Destination: "/item/zero"},
				{ID: "r_neg2", Cells: []string{"tape", "-2", "u"}},
			},
		},
	}
	fixtures := map[string][]byte{
		"gallery_table_reply.json": []byte(galleryReply),
		"edge_table_reply.json":    mustVal(json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Instance: "edge-1", Screen: &edgeScreen}))(t),
		"empty_default_reply.json": mustVal(json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Instance: "empty-default", Screen: &nativeui.Screen{Route: "/empty-default", Title: "Empty Default", Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}}}}}))(t),
		"empty_custom_reply.json":  mustVal(json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Instance: "empty-custom", Screen: &nativeui.Screen{Route: "/empty-custom", Title: "Empty Custom", Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "item", Label: "Item"}}, Rows: []nativeui.TableRow{}, Empty: "No stock records."}}}))(t),
	}
	for name, content := range fixtures {
		must(t, os.WriteFile(filepath.Join(dir, name), content, 0o600))
	}
}

const formControlChecks = `
func loadFormFixtures(at path: String) throws -> [String: String] {
    let data = try Data(contentsOf: URL(fileURLWithPath: path))
    return try JSONDecoder().decode([String: String].self, from: data)
}
func checkGalleryDecodingAndControls(fixturesPath: String) throws {
    let fixtures = try loadFormFixtures(at: fixturesPath)
    let numberReply = try decodeReply(fixtures["number"]!)
    let numberScreen = numberReply.screen!
    expect(numberScreen.route == "/gallery/number", "gallery number route")
    let numberFields = numberScreen.form!.fields
    expect(numberFields.count == 2, "gallery number field count")
    expect(numberFields[0].key == "offset" && numberFields[0].kind == "number", "offset is number field")
    expect(numberFields[0].number == MacNumberRange(min: -10.5, max: 10.5), "offset bounds decoded")
    expect(numberFields[1].key == "reference" && numberFields[1].disabled == true && numberFields[1].value == "0", "reference number disabled")
    expect(numberFields[1].number == MacNumberRange(min: 0, max: 0), "reference zero bounds decoded")
    let secureReply = try decodeReply(fixtures["secure"]!)
    let secureScreen = secureReply.screen!
    expect(secureScreen.route == "/gallery/secure-text", "gallery secure-text route")
    let secureFields = secureScreen.form!.fields
    expect(secureFields.count == 2, "gallery secure field count")
    expect(secureFields[0].key == "sample" && secureFields[0].isSecureText && secureFields[0].required == true && secureFields[0].value == "", "sample is secure-text")
    expect(secureFields[1].key == "note" && secureFields[1].kind == "text", "note is ordinary text")
    let sliderReply = try decodeReply(fixtures["slider"]!)
    let sliderScreen = sliderReply.screen!
    expect(sliderScreen.route == "/gallery/slider", "gallery slider route")
    let sliderFields = sliderScreen.form!.fields
    expect(sliderFields.count == 2, "gallery slider field count")
    expect(sliderFields[0].key == "gain" && sliderFields[0].kind == "slider" && sliderFields[0].slider == MacSliderRange(min: -12, max: 12, step: 3), "gain slider decoded")
    expect(sliderFields[1].key == "reference" && sliderFields[1].disabled == true && sliderFields[1].value == "0", "reference slider disabled")
    let progress0Reply = try decodeReply(fixtures["progress0"]!)
    let progress2Reply = try decodeReply(fixtures["progress2"]!)
    let progress4Reply = try decodeReply(fixtures["progress4"]!)
    expect(progress0Reply.screen?.progress == MacProgress(label: "Files copied", value: 0, max: 4), "gallery progress 0/4 decoded")
    expect(progress2Reply.screen?.progress == MacProgress(label: "Files copied", value: 2, max: 4), "gallery progress 2/4 decoded")
    expect(progress4Reply.screen?.progress == MacProgress(label: "Files copied", value: 4, max: 4), "gallery progress 4/4 decoded")
    let numPane = MacPaneController(column: .detail)
    numPane.view.frame = NSRect(x: 0, y: 0, width: 520, height: 420)
    var numEdits: [(String, String)] = []
    numPane.onFieldChange = { numEdits.append(($0, $1)) }
    numPane.show(MacSession(instance: numberReply.instance!, screen: numberScreen, editor: numberReply.editor))
    let offsetField = numPane.formView?.control(for: "offset") as? MacNumberField
    let refNumberField = numPane.formView?.control(for: "reference") as? MacNumberField
    expect(offsetField != nil && refNumberField != nil, "number controls mounted")
    expect(offsetField!.isEnabled && offsetField!.isEditable && offsetField!.usesSingleLineMode, "offset is enabled single-line text field")
    expect(offsetField!.accessibilityLabel() == "Offset (mm)", "offset accessibility label")
    expect(offsetField!.accessibilityHelp() == "Number from -10.5 to 10.5.", "offset accessibility range help")
    expect(!refNumberField!.isEnabled && refNumberField!.stringValue == "0", "reference number is disabled at 0")
    offsetField!.stringValue = "-1."
    offsetField!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetField!))
    offsetField!.stringValue = "2.50"
    offsetField!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetField!))
    refNumberField!.stringValue = "9"
    refNumberField!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: refNumberField!))
    expect(numEdits.count == 2 && numEdits[0] == ("offset", "-1.") && numEdits[1] == ("offset", "2.50"), "number edits preserve raw text and ignore disabled field")
    numPane.showErrors(["offset": "Enter a number from -10.5 to 10.5."])
    expect(offsetField!.accessibilityHelp() == "Enter a number from -10.5 to 10.5.", "number validation error updates accessibility help")
    numPane.showErrors([:])
    expect(offsetField!.accessibilityHelp() == "Number from -10.5 to 10.5.", "clearing validation error restores range help")
    let gainRange = MacSliderRange(min: -12, max: 12, step: 3)
    expect(macSnapSliderValue(-12.0, range: gainRange) == -12, "snap min")
    expect(macSnapSliderValue(-999.0, range: gainRange) == -12, "clamp below min")
    expect(macSnapSliderValue(999.0, range: gainRange) == 12, "clamp above max")
    expect(macSnapSliderValue(-1.6, range: gainRange) == -3, "snap toward -3")
    expect(macSnapSliderValue(-1.4, range: gainRange) == 0, "snap toward 0")
    expect(macFormatSliderValue(macSnapSliderValue(-0.0, range: gainRange)) == "0", "canonical zero never -0")
    expect(macSnapSliderValue(4.5, range: gainRange) == 6, "snap 4.5 to 6")
    expect(macSnapSliderValue(.nan, range: gainRange) == -12, "nan falls back to min")
    let offsetRange = MacSliderRange(min: 1, max: 10, step: 3)
    expect(macSnapSliderValue(2.4, range: offsetRange) == 1 && macSnapSliderValue(2.6, range: offsetRange) == 4 && macSnapSliderValue(9.0, range: offsetRange) == 10, "non-zero min step snapping")
    expect(macIsValidSliderValue("-3", range: gainRange) && !macIsValidSliderValue("2", range: gainRange) && !macIsValidSliderValue("3.0", range: gainRange) && !macIsValidSliderValue("", range: gainRange), "slider canonical validation")
    let badSliderEditor = try JSONDecoder().decode(MacEditor.self, from: Data(#"{"baseline":{"gain":"0"},"values":{"gain":"2","reference":"3"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#.utf8))
    let sliderInitial = macInitialValues(sliderScreen.form!, editor: badSliderEditor)
    expect(sliderInitial["gain"] == "0" && sliderInitial["reference"] == "0", "invalid or disabled draft slider values fall back to defaults")
    let sliderPane = MacPaneController(column: .detail)
    sliderPane.view.frame = NSRect(x: 0, y: 0, width: 520, height: 420)
    var sliderEdits: [(String, String)] = []
    sliderPane.onFieldChange = { sliderEdits.append(($0, $1)) }
    sliderPane.show(MacSession(instance: sliderReply.instance!, screen: sliderScreen, editor: sliderReply.editor))
    let gainCtrl = sliderPane.formView?.control(for: "gain") as? MacSliderField
    let refSliderCtrl = sliderPane.formView?.control(for: "reference") as? MacSliderField
    expect(gainCtrl != nil && refSliderCtrl != nil, "slider controls mounted")
    expect(gainCtrl!.slider.minValue == -12 && gainCtrl!.slider.maxValue == 12 && gainCtrl!.currentValue == 0 && gainCtrl!.readout.stringValue == "0", "gain slider initialized")
    expect(gainCtrl!.slider.accessibilityLabel() == "Gain (dB)" && (gainCtrl!.slider.accessibilityValue() as? NSNumber) == 0, "gain slider accessibility")
    expect(!refSliderCtrl!.slider.isEnabled, "reference slider is disabled")
    refSliderCtrl!.applyUserValue(9)
    expect(refSliderCtrl!.currentValue == 0 && sliderEdits.isEmpty, "disabled slider ignores interaction")
    gainCtrl!.applyUserValue(4.2)
    expect(gainCtrl!.currentValue == 3 && gainCtrl!.readout.stringValue == "3" && (gainCtrl!.slider.accessibilityValue() as? NSNumber) == 3, "slider snaps 4.2 to 3")
    expect(sliderEdits.last?.0 == "gain" && sliderEdits.last?.1 == "3", "slider emitted 3")
    gainCtrl!.applyUserValue(-100)
    expect(gainCtrl!.currentValue == -12 && gainCtrl!.readout.stringValue == "-12" && sliderEdits.last?.1 == "-12", "slider clamps below min")
    expect(gainCtrl!.slider.accessibilityPerformIncrement(), "accessibility increment")
    expect(gainCtrl!.currentValue == -9 && sliderEdits.last?.1 == "-9", "increment steps by +3")
    expect(gainCtrl!.slider.accessibilityPerformDecrement(), "accessibility decrement")
    expect(gainCtrl!.currentValue == -12 && sliderEdits.last?.1 == "-12", "decrement steps by -3")
    expect(gainCtrl!.slider.jump(to: 12) && gainCtrl!.currentValue == 12 && sliderEdits.last?.1 == "12", "End jump reaches max")
    let editsBeforeBusy = sliderEdits.count
    sliderPane.setBusy(true)
    expect(!gainCtrl!.slider.isEnabled && !refSliderCtrl!.slider.isEnabled, "busy disables slider")
    gainCtrl!.applyUserValue(0)
    expect(!gainCtrl!.slider.accessibilityPerformDecrement(), "busy blocks accessibility step")
    expect(gainCtrl!.currentValue == 12 && sliderEdits.count == editsBeforeBusy, "busy prevents slider mutations")
    sliderPane.setBusy(false)
    expect(gainCtrl!.slider.isEnabled && !refSliderCtrl!.slider.isEnabled, "clearing busy re-enables enabled slider only")
    let progPane = MacPaneController(column: .detail)
    progPane.view.frame = NSRect(x: 0, y: 0, width: 520, height: 320)
    progPane.show(MacSession(instance: "p0", screen: progress0Reply.screen!, editor: nil))
    let progView = progPane.progressView
    expect(!progView.isHidden && !progView.indicator.isIndeterminate && !progView.isAnimating, "determinate progress visible and not animating")
    expect(progView.indicator.minValue == 0 && progView.indicator.maxValue == 4 && progView.indicator.doubleValue == 0, "0/4 range")
    expect(progView.titleLabel.stringValue == "Files copied" && progView.statusLabel.stringValue == "0 of 4 (0%)", "0% label and status")
    expect(progView.indicator.accessibilityLabel() == "Files copied" && (progView.indicator.accessibilityValue() as? NSNumber) == 0, "0% accessibility")
    progPane.show(MacSession(instance: "p2", screen: progress2Reply.screen!, editor: nil))
    expect(progPane.progressView === progView && progView.indicator.doubleValue == 2 && progView.statusLabel.stringValue == "2 of 4 (50%)", "in-place 50% update")
    progPane.show(MacSession(instance: "p4", screen: progress4Reply.screen!, editor: nil))
    expect(progPane.progressView === progView && progView.indicator.doubleValue == 4 && progView.statusLabel.stringValue == "4 of 4 (100%)", "in-place 100% update")
    progPane.updateProgress(MacProgress(label: "Clamped low", value: -5, max: 4))
    expect(progView.indicator.doubleValue == 0 && progView.statusLabel.stringValue == "0 of 4 (0%)", "negative value clamped to 0")
    progPane.updateProgress(MacProgress(label: "Clamped high", value: 12, max: 4))
    expect(progView.indicator.doubleValue == 4 && progView.statusLabel.stringValue == "4 of 4 (100%)", "overflow value clamped to max")
    progPane.updateProgress(MacProgress(label: "Connecting", value: 0, max: 0))
    expect(progView.indicator.isIndeterminate && progView.isAnimating && progView.statusLabel.stringValue == "In progress" && progView.indicator.accessibilityLabel() == "Connecting", "max <= 0 indeterminate starts animation")
    progPane.updateProgress(MacProgress(label: "Files copied", value: 1, max: 4))
    expect(!progView.indicator.isIndeterminate && !progView.isAnimating && progView.indicator.doubleValue == 1, "switching to determinate stops animation")
    progPane.updateProgress(MacProgress(label: "Syncing", value: 0, max: 10, indeterminate: true))
    expect(progView.indicator.isIndeterminate && progView.isAnimating, "explicit indeterminate starts animation")
    progPane.placeholder("Cleared")
    expect(progView.isHidden && !progView.isAnimating, "placeholder stops animation and hides progress")
    let standaloneWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 320, height: 120), styleMask: [.titled], backing: .buffered, defer: false)
    let standaloneProgress = MacProgressView()
    standaloneWindow.contentView?.addSubview(standaloneProgress)
    standaloneProgress.update(MacProgress(label: "Uploading", value: 0, max: 0))
    expect(standaloneProgress.isAnimating, "mounted indeterminate progress animates")
    standaloneProgress.removeFromSuperview()
    expect(!standaloneProgress.isAnimating, "unmounting progress stops animation cleanly")
    standaloneWindow.close()
}
func formControlViews(_ view: NSView) -> [NSView] { [view] + view.subviews.flatMap(formControlViews) }
func secureFormInput(_ form: MacFormView, key: String) -> NSSecureTextField {
    let control = form.control(for: key)!
    return formControlViews(control).compactMap { $0 as? NSSecureTextField }.first!
}
func editFormInput(_ field: NSTextField, to value: String, in window: NSWindow) {
    expect(window.makeFirstResponder(field), "focus form field for editing")
    let editor = field.currentEditor() as! NSTextView
    editor.string = value
    editor.didChangeText()
    expect(field.stringValue.utf8.elementsEqual(value.utf8), "field contains the edited UTF-8 bytes")
}
func checkSecureFieldEditor() throws {
    let app = NSApplication.shared
    let fixture = #"{"version":1,"instance":"secure","screen":{"route":"/secure","title":"Secure","form":{"fields":[{"key":"secret","label":"Passphrase","kind":"secure-text","value":""},{"key":"locked","label":"Locked","kind":"secure-text","value":"","disabled":true},{"key":"readonly","label":"Read only","kind":"secure-text","value":"","readOnly":true},{"key":"note","label":"Note","kind":"text","value":"Initial"}]}}}"#
    let screen = try decodeReply(fixture).screen!
    let session = MacSession(instance: "secure", screen: screen, editor: nil)
    let forgedEditor = try JSONDecoder().decode(MacEditor.self, from: Data(#"{"baseline":{"note":"Initial"},"values":{"secret":"leaked-draft","note":"Restored note"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#.utf8))
    let recovered = macInitialValues(screen.form!, editor: forgedEditor)
    expect(recovered["secret"] == nil && recovered["note"] == "Restored note", "only ordinary text is recovered from a draft")
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 540, height: 420), styleMask: [.titled, .closable], backing: .buffered, defer: false)
    let pane = MacPaneController(column: .detail)
    window.contentViewController = pane
    pane.onFieldChange = { session.setSecureValue($0, $1) }
    pane.show(session)
    pane.view.layoutSubtreeIfNeeded()
    let control = pane.formView!.control(for: "secret")!
    let locked = secureFormInput(pane.formView!, key: "locked")
    let readOnly = secureFormInput(pane.formView!, key: "readonly")
    expect(!locked.isEnabled && !locked.isEditable && !locked.isSelectable, "disabled secure field is non-interactive")
    expect(readOnly.isEnabled && !readOnly.isEditable && readOnly.isSelectable, "read-only secure field can take focus without editing")
    let masked = secureFormInput(pane.formView!, key: "secret")
    let secret = "sample-passphrase-99"
    masked.stringValue = secret
    expect(window.makeFirstResponder(masked), "focus the secure input")
    let maskedEditor = masked.currentEditor() as! NSTextView
    maskedEditor.selectAll(nil)
    maskedEditor.didChangeText()
    expect(session.snapshotSecureValues().first?.value == secret, "the AppKit editor forwards secure edits")
    expect(!maskedEditor.isAutomaticQuoteSubstitutionEnabled && !maskedEditor.isAutomaticDashSubstitutionEnabled &&
           !maskedEditor.isContinuousSpellCheckingEnabled, "secure editor disables smart quotes, dashes and spelling")
    let buttons = formControlViews(control).compactMap { $0 as? NSButton }.filter { !$0.isHiddenOrHasHiddenAncestor }
    for button in buttons { app.sendAction(button.action!, to: button.target, from: button) }
    let active = formControlViews(control).compactMap { $0 as? NSTextField }.first { !$0.isHiddenOrHasHiddenAncestor }!
    expect(window.makeFirstResponder(active), "focus the visible input")
    let editor = active.currentEditor() as! NSTextView
    editor.selectAll(nil)
    pane.showErrors(["secret": "Type the passphrase again."])
    expect(active.accessibilityLabel() == "Passphrase", "secure input accessibility label")
    expect(active.accessibilityHelp() == "Type the passphrase again.", "secure input accessibility validation help")
    let accessibilityText = [active.accessibilityValue(), editor.accessibilityValue(), editor.accessibilitySelectedText()]
    let leaksSecret = accessibilityText.compactMap { $0 as? String }.contains { $0.contains(secret) }
    let copy = NSMenuItem(title: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "")
    let cut = NSMenuItem(title: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "")
    let enablesCopy = editor.validateMenuItem(copy)
    let enablesCut = editor.validateMenuItem(cut)
    let pasteboard = NSPasteboard.withUniqueName()
    defer { pasteboard.releaseGlobally() }
    let exportsSelection = editor.writeSelection(to: pasteboard, types: [.string])
    let failures = [leaksSecret ? "accessibility exposes the active password" : nil, enablesCopy ? "active field editor enables Copy" : nil, enablesCut ? "active field editor enables Cut" : nil,
        exportsSelection || pasteboard.string(forType: .string) != nil ? "active field editor exports its selection" : nil, !(active is NSSecureTextField) || !buttons.isEmpty ? "form offers a plaintext input" : nil,
    ].compactMap { $0 }
    expect(failures.isEmpty, failures.joined(separator: ", "))
    let note = pane.formView!.control(for: "note") as! NSTextField
    expect(window.makeFirstResponder(note) && active.currentEditor() == nil, "focus moves to an ordinary field in the same window")
    expect(!(active.accessibilityValue() as? String ?? "").contains(secret), "secure input stays masked after blur")
    pane.placeholder("Left")
    expect(active.stringValue.isEmpty, "leaving the screen clears the secure control")
    window.orderOut(nil)
}
func checkSecureNavigation() throws {
    _ = NSApplication.shared
    let log = FileWireLog()
    let releaseAction = DispatchSemaphore(value: 0)
    let releaseDestination = DispatchSemaphore(value: 0)
    let root = #"{"version":1,"instance":"root","screen":{"route":"/","title":"Root","actions":[{"id":"open-form","label":"Open Form","primary":true}],"text":"Open the form."}}"#
    let form = #"{"version":1,"instance":"form","screen":{"route":"/form","title":"Form","actions":[{"id":"submit","label":"Submit","primary":true}],"form":{"fields":[{"key":"secret","label":"Passphrase","kind":"secure-text","value":""},{"key":"note","label":"Note","kind":"text","value":""}]}}}"#
    let destination = #"{"version":1,"instance":"next","screen":{"route":"/next","title":"Next","text":"Pushed screen."}}"#
    let renderer = GofastrMacRenderer(backend: GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch (input["kind"] as? String, input["route"] as? String, input["instance"] as? String) {
        case ("hello", _, _): return #"{"version":1,"connection":"secure-navigation"}"#
        case ("open", "/", _): return root
        case ("open", "/form", _), ("render-media", _, "form"): return form
        case ("open", "/next", _):
            if releaseDestination.wait(timeout: .now() + 5) == .timedOut { throw CocoaError(.coderReadCorrupt) }
            return destination
        case ("action", _, "form"):
            if log.matching("action").filter({ $0["instance"] as? String == "form" }).count == 1, releaseAction.wait(timeout: .now() + 5) == .timedOut { throw CocoaError(.coderReadCorrupt) }
            return #"{"version":1,"response":{"version":1}}"#
        case ("complete", _, "root"):
            return #"{"version":1,"response":{"version":1,"navigation":{"kind":"push","route":"/form"}}}"#
        case ("complete", _, "form"):
            let submissions = log.matching("action").filter { $0["instance"] as? String == "form" }
            if submissions.count == 1 { return #"{"version":1,"response":{"version":1,"navigation":{"kind":"push","route":"/next"}}}"# }
            return #"{"version":1,"response":{"version":1}}"#
        default: return #"{"version":1}"#
        }
    }))
    renderer.start(directory: FileManager.default.temporaryDirectory.path, title: "Secure Navigation")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer { window.orderOut(nil); renderer.stop() }
    let detail = Mirror(reflecting: renderer).children.first { $0.label == "detail" }!.value as! MacPaneController
    func toolbarItem(_ id: String) -> NSToolbarItem? {
        window.toolbar!.items.first { $0.itemIdentifier.rawValue == id }
    }
    func click(_ item: NSToolbarItem) { expect(NSApp.sendAction(item.action!, to: item.target, from: item), "send toolbar action") }
    awaitUI("root opened") { toolbarItem("gofastr.content.open-form") != nil }
    click(toolbarItem("gofastr.content.open-form")!)
    awaitUI("secure form opened") { toolbarItem("gofastr.detail.submit") != nil }
    let original = detail.formView!
    let secret = secureFormInput(original, key: "secret")
    editFormInput(original.control(for: "note") as! NSTextField, to: "ordinary draft", in: window)
    editFormInput(secret, to: "caf\u{e9}", in: window)
    editFormInput(secret, to: "cafe\u{301}", in: window)
    click(toolbarItem("gofastr.detail.submit")!)
    awaitUI("first secure action reached backend") { log.matching("action").count == 2 }
    editFormInput(secret, to: "newer unsent edit", in: window)
    releaseAction.signal()
    awaitUI("accepted action opened the destination") { log.matching("open").contains { $0["route"] as? String == "/next" } }
    expect(secret.stringValue == "newer unsent edit", "accepting a submission leaves the newer edit in the mounted field")
    releaseDestination.signal()
    awaitUI("the destination unmounted the form") { detail.formView == nil }
    expect(secret.stringValue.isEmpty, "removed secure control is empty")
    renderer.goBack(nil)
    awaitUI("Back remounted the original form") { detail.formView != nil && toolbarItem("gofastr.detail.submit") != nil }
    let restored = detail.formView!
    expect(restored !== original, "Back uses new form controls")
    let restoredSecret = secureFormInput(restored, key: "secret")
    expect(restoredSecret.stringValue.isEmpty, "Back shows a blank secure field")
    expect((restored.control(for: "note") as! NSTextField).stringValue == "ordinary draft", "Back restores the ordinary edit")
    click(toolbarItem("gofastr.detail.submit")!)
    awaitUI("second secure action settled") { log.matching("complete").count == 3 }
    let completions = log.matching("complete").filter { $0["instance"] as? String == "form" }
    expect(completions.allSatisfy { ($0["values"] as? [String: String])?["secret"] == nil }, "completion payloads omit secure input")
    let actions = log.matching("action").filter { $0["instance"] as? String == "form" }
    print(String(decoding: try JSONSerialization.data(withJSONObject: actions), as: UTF8.self))
}
func checkFormControlsRendererWiring(in dir: URL, fixturesPath: String) throws {
    let fixtures = try loadFormFixtures(at: fixturesPath)
    let log = FileWireLog()
    var helloCaps: [String: String] = [:]
    var currentRoute = "/gallery/secure-text"
    var progressValue = 0
    var actionCount = 0
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { currentRoute }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello":
            let hello = input["hello"] as! [String: Any]
            helloCaps = hello["capabilities"] as! [String: String]
            return try reply(["connection": "conn-fc"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/gallery/secure-text":
                return fixtures["secure"]!
            case "/gallery/number":
                return fixtures["number"]!
            case "/gallery/slider":
                return fixtures["slider"]!
            case "/gallery/progress":
                let progJSON = #"{"version":1,"instance":"prog-\#(progressValue)","screen":{"route":"/gallery/progress","title":"Progress indicator","prompt":"Advance through a simulated file copy.","progress":{"label":"Files copied","value":\#(progressValue),"max":4},"actions":[{"id":"advance","label":"Advance","primary":true}]}}"#
                return progJSON
            default:
                return try reply(["error": ["code": "not_found", "message": "unknown route"]])
            }
        case "checkpoint":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["revision": input["revision"] ?? 0, "editor": ["baseline": ["note": ""], "values": values, "dirty": true, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": true, "canLeave": false]])
        case "action":
            actionCount += 1
            let action = input["action"] as! String
            let values = input["values"] as? [String: String] ?? [:]
            if action == "submit" {
                if values["sample"] != "blue kite" { return try reply(["error": ["code": "validation", "message": "Check the sample text.", "fields": ["sample": "Type blue kite."]]]) }
                return try reply(["response": ["version": 1, "announcement": "Sample received."]])
            }
            if action == "advance" {
                progressValue += 1
                return try reply(["response": ["version": 1]])
            }
            return try reply(["response": ["version": 1, "announcement": "Saved."]])
        case "complete":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["response": ["version": 1, "announcement": "Done."], "editor": ["baseline": values, "values": values, "dirty": false, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": false, "canLeave": true]])
        case "close":
            return try reply([:])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Form Controls")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer { window.orderOut(nil); renderer.stop() }
    awaitUI("hello and secure-text open") { !log.matching("open").isEmpty && !(Mirror(reflecting: renderer).children.first { $0.label == "busy" }!.value as! Bool) }
    expect(helloCaps["number-field/v1"] == "available" && helloCaps["secure-text-field/v1"] == "available" && helloCaps["slider/v1"] == "available" && helloCaps["progress/v1"] == "available",
           "AppKit hello advertises number-field, secure-text-field, slider and progress")
    let contentPane = Mirror(reflecting: renderer).children.first { $0.label == "content" }!.value as! MacPaneController
    let sampleCtrl = secureFormInput(contentPane.formView!, key: "sample")
    let noteCtrl = contentPane.formView!.control(for: "note") as! NSTextField
    editFormInput(sampleCtrl, to: "wrong secret", in: window)
    editFormInput(noteCtrl, to: "ordinary draft", in: window)
    awaitUI("checkpoint sent for ordinary field") { !log.matching("checkpoint").isEmpty }
    let checkpoints = log.matching("checkpoint")
    for cp in checkpoints {
        let values = cp["values"] as? [String: String] ?? [:]
        expect(values["sample"] == nil, "checkpoint never carries secure-text value")
        expect(values["note"] == "ordinary draft", "checkpoint carries ordinary note value")
    }
    let submitItem = window.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.submit" }!
    _ = (submitItem.target as AnyObject).perform(submitItem.action!, with: submitItem)
    awaitUI("rejected submit completed") { actionCount == 1 && (Mirror(reflecting: renderer).children.first { $0.label == "busy" }!.value as! Bool) == false }
    expect(sampleCtrl.stringValue == "wrong secret", "validation error keeps secure input for correction")
    expect(sampleCtrl.accessibilityHelp() == "Type blue kite.", "validation error shown on secure field")
    editFormInput(sampleCtrl, to: "blue kite", in: window)
    _ = (submitItem.target as AnyObject).perform(submitItem.action!, with: submitItem)
    awaitUI("accepted submit settled") { !log.matching("complete").isEmpty && (Mirror(reflecting: renderer).children.first { $0.label == "busy" }!.value as! Bool) == false }
    let actions = log.matching("action")
    expect(actions.count == 2 && (actions[1]["values"] as? [String: String])?["sample"] == "blue kite", "accepted action received secure text")
    let completes = log.matching("complete")
    for comp in completes {
        let values = comp["values"] as? [String: String] ?? [:]
        expect(values["sample"] == nil, "complete command never carries secure text")
    }
    expect(sampleCtrl.stringValue.isEmpty, "accepted action clears the secure field")
    let numberLog = FileWireLog()
    var numberActions = 0
    let numberRenderer = GofastrMacRenderer(backend: GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/number" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        numberLog.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello": return try reply(["connection": "conn-num"])
        case "open": return fixtures["number"]!
        case "action":
            numberActions += 1
            let values = input["values"] as? [String: String] ?? [:]
            if values["offset"] == "99" { return try reply(["error": ["code": "validation", "message": "Check the form and try again.", "fields": ["offset": "Enter a number from -10.5 to 10.5."]]]) }
            return try reply(["response": ["version": 1, "announcement": "Offset saved."]])
        case "complete":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["response": ["version": 1, "announcement": "Offset saved."], "editor": ["baseline": values, "values": values, "dirty": false, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": false, "canLeave": true]])
        default: return try reply([:])
        }
    }))
    numberRenderer.start(directory: dir.path, title: "Number")
    let numberWindow = NSApp.windows.first { $0.delegate === numberRenderer }!
    defer { numberWindow.orderOut(nil); numberRenderer.stop() }
    awaitUI("number opened") { !numberLog.matching("open").isEmpty && !(Mirror(reflecting: numberRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let numberContent = Mirror(reflecting: numberRenderer).children.first { $0.label == "content" }!.value as! MacPaneController
    let offsetCtrl = numberContent.formView?.control(for: "offset") as? MacNumberField
    expect(offsetCtrl != nil, "renderer mounted gallery number form")
    offsetCtrl!.stringValue = "99"
    offsetCtrl!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetCtrl!))
    let numSaveItem = numberWindow.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.save" }!
    _ = (numSaveItem.target as AnyObject).perform(numSaveItem.action!, with: numSaveItem)
    awaitUI("invalid number rejected") { numberActions == 1 && !(Mirror(reflecting: numberRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    expect(offsetCtrl!.accessibilityHelp() == "Enter a number from -10.5 to 10.5.", "number validation error surfaced")
    offsetCtrl!.stringValue = "-3.50"
    offsetCtrl!.controlTextDidChange(Notification(name: NSControl.textDidChangeNotification, object: offsetCtrl!))
    _ = (numSaveItem.target as AnyObject).perform(numSaveItem.action!, with: numSaveItem)
    awaitUI("valid number settled") { !numberLog.matching("complete").isEmpty && !(Mirror(reflecting: numberRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let numSubmitted = numberLog.matching("action")[1]["values"] as? [String: String] ?? [:]
    expect(numSubmitted["offset"] == "-3.50" && numSubmitted["reference"] == "0", "number action submitted exact string and disabled baseline")
    currentRoute = "/gallery/slider"
    actionCount = 0
    let sliderLog = FileWireLog()
    let sliderBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/slider" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        sliderLog.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello": return try reply(["connection": "conn-sl"])
        case "open": return fixtures["slider"]!
        case "action":
            actionCount += 1
            return try reply(["response": ["version": 1, "announcement": "Gain saved."]])
        case "complete":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["response": ["version": 1, "announcement": "Gain saved."], "editor": ["baseline": values, "values": values, "dirty": false, "pending": false,
                                         "unknown": false, "restored": false, "draftStored": false, "canLeave": true]])
        default: return try reply([:])
        }
    })
    let sliderRenderer = GofastrMacRenderer(backend: sliderBackend)
    sliderRenderer.start(directory: dir.path, title: "Slider")
    let sliderWindow = NSApp.windows.first { $0.delegate === sliderRenderer }!
    defer { sliderWindow.orderOut(nil); sliderRenderer.stop() }
    awaitUI("slider opened") { !sliderLog.matching("open").isEmpty && !(Mirror(reflecting: sliderRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let sliderContent = Mirror(reflecting: sliderRenderer).children.first { $0.label == "content" }!.value as! MacPaneController
    let gainSlider = sliderContent.formView?.control(for: "gain") as? MacSliderField
    expect(gainSlider != nil, "renderer mounted gallery slider form")
    gainSlider!.applyUserValue(5.8) // snaps to 6
    let saveItem = sliderWindow.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.save" }!
    _ = (saveItem.target as AnyObject).perform(saveItem.action!, with: saveItem)
    awaitUI("slider save settled") { !sliderLog.matching("complete").isEmpty && !(Mirror(reflecting: sliderRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let sliderAction = sliderLog.matching("action").first!
    let submittedSliderValues = sliderAction["values"] as? [String: String] ?? [:]
    expect(submittedSliderValues["gain"] == "6" && submittedSliderValues["reference"] == "0", "slider action submitted snapped canonical values")
    let progressLog = FileWireLog()
    progressValue = 0
    let progressRenderer = GofastrMacRenderer(backend: GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/progress" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        progressLog.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello": return try reply(["connection": "conn-pg"])
        case "open":
            return #"{"version":1,"instance":"prog-\#(progressValue)","screen":{"route":"/gallery/progress","title":"Progress indicator","progress":{"label":"Files copied","value":\#(progressValue),"max":4},"actions":[{"id":"advance","label":"Advance","primary":true}]}}"#
        case "action":
            progressValue += 1
            return try reply(["response": ["version": 1]])
        case "complete":
            return try reply(["response": ["version": 1]])
        default: return try reply([:])
        }
    }))
    progressRenderer.start(directory: dir.path, title: "Progress")
    let progWindow = NSApp.windows.first { $0.delegate === progressRenderer }!
    defer { progWindow.orderOut(nil); progressRenderer.stop() }
    awaitUI("progress opened") { !progressLog.matching("open").isEmpty && !(Mirror(reflecting: progressRenderer).children.first { $0.label == "busy" }!.value as! Bool) }
    let progContent = Mirror(reflecting: progressRenderer).children.first { $0.label == "content" }!.value as! MacPaneController
    expect(progContent.progressView.statusLabel.stringValue == "0 of 4 (0%)", "initial progress rendered in window")
    let advItem = progWindow.toolbar!.items.first { $0.itemIdentifier.rawValue == "gofastr.content.advance" }!
    _ = (advItem.target as AnyObject).perform(advItem.action!, with: advItem)
    awaitUI("progress reloaded to 1/4") { progContent.progressView.statusLabel.stringValue == "1 of 4 (25%)" }
    expect(progContent.progressView.indicator.doubleValue == 1, "progress bar updated in place to 1/4")
}
`

const gridRichTextChecks = `
struct GalleryGridRichTextFixtures: Decodable {
    let gridInitial: String
    let gridReversed: String
    let gridChild: String
    let collection: [String: String]
    let richTextInitial: String
    let richTextRevised: String
}
func makeKeyEvent(_ keyCode: UInt16, characters: String = "") -> NSEvent {
    NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil, characters: characters, charactersIgnoringModifiers: characters, isARepeat: false, keyCode: keyCode
    )!
}
func makeMouseEvent(clickCount: Int) -> NSEvent {
    NSEvent.mouseEvent(with: .leftMouseDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil, eventNumber: 0, clickCount: clickCount, pressure: 1.0
    )!
}
func fontIsBold(_ font: NSFont?) -> Bool {
    guard let font else { return false }
    return NSFontManager.shared.traits(of: font).contains(.boldFontMask)
}
func checkGridAndRichText(fixturesPath: String, in dir: URL) throws {
    let raw = try Data(contentsOf: URL(fileURLWithPath: fixturesPath))
    let fixtures = try JSONDecoder().decode(GalleryGridRichTextFixtures.self, from: raw)
    let gridReply = try decodeReply(fixtures.gridInitial)
    let reversedReply = try decodeReply(fixtures.gridReversed)
    let gridScreen = gridReply.screen!
    let reversedScreen = reversedReply.screen!
    expect(gridScreen.title == "Fruit grid", "gallery grid title decoded")
    expect(gridScreen.list?.grid?.columns == 4, "gallery grid columns decoded")
    expect(gridScreen.list?.rows.count == 6, "gallery grid rows decoded")
    expect(gridScreen.list?.rows[1].id == "plums" && gridScreen.list?.rows[1].disabled == true, "plums decoded as disabled")
    expect(gridScreen.list?.selection?.key == "selected" && gridScreen.list?.selection?.maximum == 3, "gallery selection metadata")
    expect(macGridColumns(availableWidth: 1000, requestedColumns: 4) == 4, "wide pane respects requested columns")
    expect(macGridColumns(availableWidth: 1000, requestedColumns: 9) == 6, "requested columns clamp to 6")
    expect(macGridColumns(availableWidth: 900, requestedColumns: 6) == 5, "900pt clamps 6 requested columns to 5")
    expect(macGridColumns(availableWidth: 1000, requestedColumns: 0) == 1, "zero requested columns clamp to 1")
    expect(macGridColumns(availableWidth: 500, requestedColumns: 4) == 3, "medium pane clamps to 3 columns")
    expect(macGridColumns(availableWidth: 320, requestedColumns: 4) == 2, "narrow pane clamps to 2 columns")
    expect(macGridColumns(availableWidth: 160, requestedColumns: 4) == 1, "very narrow pane clamps to 1 column")
    let gridSession = MacSession(instance: gridReply.instance!, screen: gridScreen, editor: nil)
    let gridPane = MacPaneController(column: .detail)
    let gridWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 820, height: 500), styleMask: [.titled, .resizable], backing: .buffered, defer: false)
    gridWindow.contentViewController = gridPane
    gridWindow.setContentSize(NSSize(width: 820, height: 500))
    gridWindow.layoutIfNeeded()
    defer { gridWindow.orderOut(nil) }
    var openedRows: [String] = []
    gridPane.onOpen = { openedRows.append($0.id ?? "") }
    gridPane.show(gridSession)
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(!gridPane.gridView.isHidden, "gridView is shown for grid screens")
    expect(gridPane.richTextView.isHidden, "richTextView is hidden for grid screens")
    expect(gridPane.gridView.currentColumns == 4, "820pt pane lays out 4 columns")
    expect(gridPane.gridView.tiles.map(\.tileID) == ["pears", "plums", "apples", "oranges", "figs", "lemons"], "row-major tile order")
    let tiles4 = gridPane.gridView.tiles
    let w0 = tiles4[0].frame.width
    expect(w0 >= MacGridMetrics.minTileWidth, "tile width meets minimum")
    for tile in tiles4 {
        expect(tile.frame.width == w0, "all tiles share equal width")
    }
    expect(tiles4[0].frame.minY == tiles4[1].frame.minY && tiles4[1].frame.minY == tiles4[3].frame.minY, "first four tiles share row 0")
    expect(tiles4[0].frame.minX < tiles4[1].frame.minX && tiles4[1].frame.minX < tiles4[2].frame.minX && tiles4[2].frame.minX < tiles4[3].frame.minX, "row 0 increases left to right")
    expect(tiles4[4].frame.minY > tiles4[0].frame.minY && tiles4[4].frame.minY == tiles4[5].frame.minY, "tiles 4 and 5 sit on row 1")
    expect(tiles4[4].frame.minX == tiles4[0].frame.minX && tiles4[5].frame.minX == tiles4[1].frame.minX, "row 1 aligns under row 0 columns")
    gridWindow.setContentSize(NSSize(width: 520, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 3, "520pt pane reflows to 3 columns")
    expect(gridPane.gridView.tiles[3].frame.minY > gridPane.gridView.tiles[0].frame.minY, "tile 3 moves to row 1 in 3 columns")
    gridWindow.setContentSize(NSSize(width: 360, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 2, "360pt pane reflows to 2 columns")
    gridWindow.setContentSize(NSSize(width: 220, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 1, "220pt pane reflows to 1 column")
    gridWindow.setContentSize(NSSize(width: 820, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 4, "restored width reflows back to 4 columns")
    let pearsTile = gridPane.gridView.tile(id: "pears")!
    let plumsTile = gridPane.gridView.tile(id: "plums")!
    expect(pearsTile.accessibilityRole() == .checkBox, "selectable tile has checkBox role")
    expect((pearsTile.accessibilityLabel() ?? "").contains("Pears"), "tile accessibility label includes title")
    expect((pearsTile.accessibilityLabel() ?? "").contains("Four ripe"), "tile accessibility label includes subtitle")
    expect(!(pearsTile.accessibilityLabel() ?? "").contains("Selected"), "unselected tile label omits Selected")
    expect((pearsTile.accessibilityValue() as? Int) == 0, "unselected checkbox value is 0")
    expect(pearsTile.isAccessibilityEnabled(), "enabled tile is accessible")
    expect((plumsTile.accessibilityLabel() ?? "").contains("Plums") && (plumsTile.accessibilityLabel() ?? "").contains("Out of stock") && (plumsTile.accessibilityLabel() ?? "").contains("Unavailable"), "disabled tile label includes title, detail, Unavailable")
    expect(!plumsTile.isAccessibilityEnabled(), "disabled tile is marked unavailable")
    expect(plumsTile.accessibilityHelp() == "Unavailable", "disabled tile help explains unavailability")
    expect(!gridPane.gridView.toggleSelection(tileID: "plums"), "disabled tile cannot be selected")
    expect(!gridPane.gridView.activateTile(id: "plums"), "disabled tile cannot be activated")
    expect(!gridPane.gridView.focusTile(id: "plums"), "disabled tile cannot take focus")
    expect(!plumsTile.accessibilityPerformPress(), "disabled tile refuses VO press")
    expect(openedRows.isEmpty, "disabled tile never triggers onOpen")
    expect(gridPane.gridView.toggleSelection(tileID: "pears"), "select pears")
    expect((pearsTile.accessibilityLabel() ?? "").contains("Selected"), "selected tile label includes Selected")
    expect((pearsTile.accessibilityValue() as? Int) == 1, "selected checkbox value is 1")
    expect(gridPane.gridView.toggleSelection(tileID: "apples"), "select apples")
    expect(gridPane.gridView.toggleSelection(tileID: "figs"), "select figs")
    expect(!gridPane.gridView.toggleSelection(tileID: "lemons"), "4th selection refused above maximum 3")
    expect(gridPane.selectedRows.map(\.id) == ["pears", "apples", "figs"], "selectedRows stays in row order")
    expect(gridSession.values["selected"] == #"["apples","figs","pears"]"#, "session action values stay synced as sorted JSON array")
    expect(gridPane.gridView.toggleSelection(tileID: "apples"), "deselect apples")
    expect(gridSession.values["selected"] == #"["figs","pears"]"#, "deselection updates session action values")
    expect(gridPane.gridView.focusTile(id: "pears"), "focus pears")
    expect(gridWindow.firstResponder === pearsTile, "window firstResponder moves to focused tile")
    pearsTile.keyDown(with: makeKeyEvent(124)) // Right arrow skips disabled plums -> apples
    expect(gridPane.gridView.focusedTileID == "apples", "Right arrow skips disabled tile to apples")
    expect(gridWindow.firstResponder === gridPane.gridView.tile(id: "apples"), "firstResponder follows arrow navigation")
    gridPane.gridView.tile(id: "apples")!.keyDown(with: makeKeyEvent(124)) // Right -> oranges
    expect(gridPane.gridView.focusedTileID == "oranges", "Right arrow moves to oranges")
    expect(gridPane.gridView.moveFocus(.right) == nil, "Right arrow stops at row edge")
    expect(gridPane.gridView.moveFocus(.left) == "apples", "Left arrow returns to apples")
    expect(gridPane.gridView.moveFocus(.left) == "pears", "Left arrow skips disabled plums back to pears")
    expect(gridPane.gridView.moveFocus(.down) == "figs", "Down arrow moves to figs in same column")
    expect(gridPane.gridView.moveFocus(.right) == "lemons", "Right arrow moves to lemons")
    expect(gridPane.gridView.moveFocus(.up) == nil, "Up arrow refuses disabled plums directly above")
    expect(gridPane.gridView.moveFocus(.first) == "pears", "Home jumps to first enabled tile")
    expect(gridPane.gridView.moveFocus(.last) == "lemons", "End jumps to last enabled tile")
    let lemonsTile = gridPane.gridView.tile(id: "lemons")!
    lemonsTile.keyDown(with: makeKeyEvent(36, characters: "\r"))
    expect(openedRows == ["lemons"], "Return activates tile destination")
    lemonsTile.keyDown(with: makeKeyEvent(49, characters: " "))
    expect(gridPane.selectedRows.map(\.id) == ["pears", "figs", "lemons"], "Space toggles selection on selectable grid")
    lemonsTile.keyDown(with: makeKeyEvent(49, characters: " "))
    expect(gridPane.selectedRows.map(\.id) == ["pears", "figs"], "Second Space deselects tile")
    expect(gridPane.gridView.focusTile(id: "apples"), "focus apples before refresh")
    let reversedSession = MacSession(instance: reversedReply.instance!, screen: reversedScreen, editor: nil)
    reversedSession.keepGridState(from: gridSession)
    gridPane.show(reversedSession)
    gridWindow.layoutIfNeeded()
    expect(gridPane.gridView.tiles.map(\.tileID) == ["lemons", "figs", "oranges", "apples", "plums", "pears"], "reversed tiles render in row-major order")
    expect(gridPane.gridView.focusedTileID == "apples", "focus follows stable tile ID apples across reorder")
    expect(gridWindow.firstResponder === gridPane.gridView.tile(id: "apples"), "AppKit firstResponder stays on apples after reorder")
    expect(gridPane.selectedRows.map(\.id) == ["figs", "pears"], "selection follows stable IDs across reorder")
    expect(reversedSession.values["selected"] == #"["figs","pears"]"#, "reversed session syncs preserved selection")
    gridWindow.setContentSize(NSSize(width: 360, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 2 && gridPane.gridView.focusedTileID == "apples" && gridWindow.firstResponder === gridPane.gridView.tile(id: "apples"), "focus survives column reflow")
    let prunedScreen = try decodeReply(#"{"version":1,"instance":"gp1","screen":{"route":"/lists/grid","title":"Fruit grid","list":{"grid":{"columns":3},"selection":{"key":"selected","maximum":3},"rows":[{"id":"lemons","title":"Lemons","destination":"/lists/rows/6"},{"id":"figs","title":"Figs","disabled":true},{"id":"apples","title":"Apples","disabled":true}]}}}"#).screen!
    let prunedSession = MacSession(instance: "gp1", screen: prunedScreen, editor: nil)
    prunedSession.keepGridState(from: reversedSession)
    gridPane.show(prunedSession)
    expect(gridPane.selectedRows.isEmpty, "removed (pears) and newly disabled (figs) IDs are pruned from selection")
    expect(prunedSession.values["selected"] == "[]", "pruned empty selection syncs to session values")
    expect(gridPane.gridView.focusedTileID == "lemons", "focus falls back from newly disabled apples to enabled lemons")
    let singleGridScreen = try decodeReply(#"{"version":1,"instance":"ga1","screen":{"route":"/custom-grid","title":"Assets","list":{"grid":{"columns":2},"header":"Library","footer":"3 assets","selection":{"key":"pick","selected":["a"],"maximum":1},"rows":[{"id":"a","title":"Alpha","subtitle":"Vector","metadata":"SVG","destination":"/assets/a"},{"id":"b","title":"Beta","subtitle":"Raster","metadata":"PNG","destination":"/assets/b"},{"id":"c","title":"Gamma","disabled":true}]}}}"#).screen!
    let singleSession = MacSession(instance: "ga1", screen: singleGridScreen, editor: nil)
    gridPane.show(singleSession)
    expect(gridPane.selectedRows.map(\.id) == ["a"], "initial single selection from list.selection.selected")
    expect(singleSession.values["pick"] == #"["a"]"#, "initial single selection synced")
    expect(gridPane.gridView.tile(id: "a")!.badgeText == "SVG", "metadata badge displayed on tile")
    expect(gridPane.gridView.toggleSelection(tileID: "b"), "single selection switches from a to b")
    expect(gridPane.selectedRows.map(\.id) == ["b"] && singleSession.values["pick"] == #"["b"]"#, "single selection replaces previous choice")
    expect(gridPane.gridView.toggleSelection(tileID: "b"), "single selection toggles off on second press")
    expect(gridPane.selectedRows.isEmpty && singleSession.values["pick"] == "[]", "single selection clears to empty")
    expect(mediaViews(NSTextField.self, in: gridPane.view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == "Library" }, "grid header is visible")
    expect(mediaViews(NSTextField.self, in: gridPane.view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == "3 assets" }, "grid footer is visible")
    let tileA = gridPane.gridView.tile(id: "a")!
    tileA.mouseDown(with: makeMouseEvent(clickCount: 1))
    expect(gridPane.selectedRows.map(\.id) == ["a"], "single click selects selectable tile")
    let openedBeforeDouble = openedRows.count
    tileA.mouseDown(with: makeMouseEvent(clickCount: 2))
    expect(openedRows.count == openedBeforeDouble + 1 && openedRows.last == "a", "double click activates selectable tile destination")
    var allowGrid = false
    gridPane.canInteract = { allowGrid }
    expect(!gridPane.gridView.toggleSelection(tileID: "a"), "canInteract=false blocks selection")
    expect(!gridPane.gridView.activateTile(id: "a"), "canInteract=false blocks tile activation")
    expect(gridPane.gridView.moveFocus(.right) == nil, "canInteract=false blocks arrow focus movement")
    expect(!gridPane.gridView.tile(id: "a")!.accessibilityPerformPress(), "canInteract=false blocks VO press")
    let blockedMenu = gridPane.gridView.tile(id: "a")!.menu!
    gridPane.gridView.menuNeedsUpdate(blockedMenu)
    expect(blockedMenu.items.isEmpty, "canInteract=false blocks context menu population")
    allowGrid = true
    let navGridScreen = try decodeReply(#"{"version":1,"instance":"gn1","screen":{"route":"/nav-grid","title":"Destinations","list":{"grid":{"columns":2},"rows":[{"id":"d1","title":"One","destination":"/one"}]}}}"#).screen!
    gridPane.show(MacSession(instance: "gn1", screen: navGridScreen, editor: nil))
    let d1 = gridPane.gridView.tile(id: "d1")!
    expect(d1.accessibilityRole() == .button, "non-selectable tile uses button role")
    let openedBeforeNav = openedRows.count
    d1.mouseDown(with: makeMouseEvent(clickCount: 1))
    expect(openedRows.count == openedBeforeNav + 1 && openedRows.last == "d1", "single click activates non-selectable tile destination")
    expect(d1.accessibilityPerformPress(), "non-selectable tile activates destination on VO press")
    expect(openedRows.count == openedBeforeNav + 2 && openedRows.last == "d1", "VO press dispatches onOpen")
    let manyRows = (0..<140).map { #"{"id":"t\#($0)","title":"Tile \#($0)"}"# }.joined(separator: ",")
    let cappedGridScreen = try decodeReply(#"{"version":1,"instance":"gc1","screen":{"route":"/capped","title":"Many","list":{"grid":{"columns":6},"rows":["# + manyRows + "]}}}").screen!
    gridPane.show(MacSession(instance: "gc1", screen: cappedGridScreen, editor: nil))
    expect(gridPane.gridView.tiles.count == 128, "grid caps rendered tiles at 128")
    let richReply = try decodeReply(fixtures.richTextInitial)
    let richRevisedReply = try decodeReply(fixtures.richTextRevised)
    let richScreen = richReply.screen!
    let richRevisedScreen = richRevisedReply.screen!
    expect(richScreen.title == "Reading room hours", "gallery rich text title decoded")
    expect(richScreen.richText?.spans.count == 2, "gallery rich text spans decoded")
    expect(richScreen.richText?.spans[0] == MacTextSpan(text: "Saturday", bold: true), "first gallery span is bold Saturday")
    expect(richScreen.richText?.spans[1].isBold == false, "second gallery span is normal weight")
    let richPane = MacPaneController(column: .detail)
    richPane.view.frame = NSRect(x: 0, y: 0, width: 500, height: 400)
    richPane.show(MacSession(instance: richReply.instance!, screen: richScreen, editor: nil))
    let rtv = richPane.richTextView.textView
    expect(!richPane.richTextView.isHidden, "richTextView is shown for rich text screens")
    expect(richPane.gridView.isHidden, "gridView is hidden for rich text screens")
    expect(!rtv.isEditable, "rich text view is non-editable")
    expect(rtv.isSelectable, "rich text view is selectable")
    expect(!rtv.isAutomaticLinkDetectionEnabled, "automatic link detection is disabled")
    expect(!rtv.isAutomaticDataDetectionEnabled, "automatic data detection is disabled")
    expect(rtv.string.hasPrefix("Saturday\n10 a.m. to 4 p.m."), "rich text renders exact literal Gallery text")
    expect(richPane.richTextView.bindCount == 1, "initial render binds once")
    let storage = rtv.textStorage!
    var boldRange = NSRange()
    let firstFont = storage.attribute(.font, at: 0, effectiveRange: &boldRange) as? NSFont
    expect(fontIsBold(firstFont) && boldRange == NSRange(location: 0, length: 8), "Saturday is bold across exact UTF-16 range 0..<8")
    let newlineFont = storage.attribute(.font, at: 8, effectiveRange: nil) as? NSFont
    expect(!fontIsBold(newlineFont), "newline and body after Saturday are not bold")
    rtv.setSelectedRange(NSRange(location: 2, length: 6))
    richPane.show(MacSession(instance: "rt-same", screen: richScreen, editor: nil))
    expect(richPane.richTextView.bindCount == 1, "unchanged rich text skips redundant re-bind")
    expect(rtv.selectedRange() == NSRange(location: 2, length: 6), "selection survives unchanged re-bind")
    let initialUTF16Len = (rtv.string as NSString).length
    rtv.setSelectedRange(NSRange(location: initialUTF16Len - 5, length: 5))
    richPane.show(MacSession(instance: richRevisedReply.instance!, screen: richRevisedScreen, editor: nil))
    let revisedUTF16Len = (rtv.string as NSString).length
    expect(richPane.richTextView.bindCount == 2, "changed rich text re-binds once")
    expect(revisedUTF16Len < initialUTF16Len, "revised Gallery hours text is shorter to exercise clamping")
    expect(rtv.string.hasPrefix("Saturday\nNoon to 6 p.m."), "Switch hours updated literal text")
    let clamped = rtv.selectedRange()
    expect(clamped.location == initialUTF16Len - 5 && clamped.location + clamped.length == revisedUTF16Len, "selection at end is clamped cleanly to new UTF-16 length")
    rtv.setSelectedRange(NSRange(location: 1, length: 5))
    richPane.show(MacSession(instance: "rt-back", screen: richScreen, editor: nil))
    expect(rtv.selectedRange() == NSRange(location: 1, length: 5), "in-bounds selection is preserved verbatim on refresh")
    let emojiSpans = [MacTextSpan(text: "😀 ", bold: nil), MacTextSpan(text: "<b>Bold", bold: true), MacTextSpan(text: " & Café</b>", bold: true), MacTextSpan(text: " https://example.com **md**", bold: false), ]
    let boldRanges = macRichTextBoldRanges(emojiSpans)
    expect(boldRanges == [NSRange(location: 3, length: 18)], "adjacent bold runs coalesce after 2-unit UTF-16 emoji surrogate pair")
    let attr = macRichTextAttributedString(emojiSpans)
    expect(attr.string == "😀 <b>Bold & Café</b> https://example.com **md**", "HTML, Markdown, and URLs stay literal")
    var eff = NSRange()
    let emojiFont = attr.attribute(.font, at: 0, effectiveRange: &eff) as? NSFont
    expect(!fontIsBold(emojiFont) && eff == NSRange(location: 0, length: 3), "emoji + space stay normal font")
    let coalescedFont = attr.attribute(.font, at: 3, effectiveRange: &eff) as? NSFont
    expect(fontIsBold(coalescedFont) && eff == NSRange(location: 3, length: 18), "coalesced bold run spans exact UTF-16 range 3..<21")
    let trailingFont = attr.attribute(.font, at: 21, effectiveRange: &eff) as? NSFont
    expect(!fontIsBold(trailingFont) && attr.attribute(.link, at: 22, effectiveRange: nil) == nil, "URL gets no link attribute and stays normal font")
    let malformed = try decodeReply(#"{"version":1,"instance":"rm1","screen":{"route":"/rt","title":"Notice","richText":[{"text":"Keep","bold":true},{"bold":true},42,null,{"text":""},{"text":"Bad\u0000NUL"},{"text":"Bad\tTab"},{"text":"Bad\rCR"},{"text":"WrongBold","bold":"yes"},{"text":"Valid"}]}}"#).screen!
    expect(malformed.richText?.spans == [MacTextSpan(text: "Keep", bold: true), MacTextSpan(text: "Valid", bold: nil)], "malformed span entries are skipped safely")
    let log = FileWireLog()
    let detailGridJSON = fixtures.gridInitial
    let rootListJSON = #"{"version":1,"instance":"root-1","screen":{"route":"/lists","title":"Lists","list":{"rows":[{"id":"grid","title":"Grid","destination":"/lists/grid"}]}}}"#
    let rendererBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/lists" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "conn-grid"])
        case "open":
            switch input["route"] as? String {
            case "/lists/grid": return detailGridJSON
            case "/lists/rows/3": return fixtures.gridChild
            default: return rootListJSON
            }
        case "action":
            return try reply(["response": ["version": 1]])
        case "complete":
            return try reply(["response": ["version": 1, "announcement": "Order reversed."]])
        default:
            return try reply()
        }
    })
    let renderer = GofastrMacRenderer(backend: rendererBackend)
    renderer.start(directory: dir.path, title: "Grid Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    awaitUI("hello advertised grid/v1 and rich-text/v1") { !log.matching("hello").isEmpty }
    let helloCaps = ((log.matching("hello")[0]["hello"] as? [String: Any])?["capabilities"] as? [String: String]) ?? [:]
    expect(helloCaps["grid/v1"] == "available", "AppKit hello advertises grid/v1")
    expect(helloCaps["rich-text/v1"] == "available", "AppKit hello advertises rich-text/v1")
    awaitUI("root list opens") {
        !log.matching("open").isEmpty && mediaViews(MacTableView.self, in: host.contentView!).contains { $0.numberOfRows == 1 }
    }
    let rootTable = mediaViews(MacTableView.self, in: host.contentView!).first { $0.numberOfRows == 1 }!
    rootTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("detail grid mounts") {
        mediaViews(MacGridView.self, in: host.contentView!).contains { !$0.isHidden && $0.tiles.count == 6 }
    }
    let mountedGrid = mediaViews(MacGridView.self, in: host.contentView!).first { !$0.isHidden }!
    expect(mountedGrid.toggleSelection(tileID: "pears"), "select pears in mounted detail grid")
    expect(mountedGrid.toggleSelection(tileID: "figs"), "select figs in mounted detail grid")
    expect(mountedGrid.focusTile(id: "apples"), "focus apples before opening its detail")
    mountedGrid.tile(id: "apples")!.keyDown(with: makeKeyEvent(36, characters: "\r"))
    awaitUI("child replaces the detail grid") {
        mountedGrid.isHidden && host.toolbar?.items.contains { $0.label == "Back" } == true
    }
    renderer.goBack(nil)
    awaitUI("Back shows the retained detail grid") { !mountedGrid.isHidden && mountedGrid.tiles.count == 6 }
    expect(mountedGrid.selectedIDs == ["pears", "figs"], "Back restores changed selection from the retained session")
    expect(mountedGrid.focusedTileID == "apples", "Back restores the retained session's focused tile")
    expect(host.firstResponder === mountedGrid.tile(id: "apples"), "Back restores keyboard focus to the retained tile")
    awaitUI("Reverse order toolbar item appears") { host.toolbar?.items.contains { $0.label == "Reverse order" } == true }
    let reverseItem = host.toolbar!.items.first { $0.label == "Reverse order" }!
    expect(NSApp.sendAction(reverseItem.action!, to: reverseItem.target, from: reverseItem), "invoke Reverse order")
    awaitUI("action submits detail grid selection") { !log.matching("action").isEmpty }
    let submittedValues = (log.matching("action")[0]["values"] as? [String: String]) ?? [:]
    expect(submittedValues["selected"] == #"["figs","pears"]"#, "detail grid action carries selected tile IDs")
}
func checkEmptyGrid(_ fixtures: [String: String]) throws {
    for key in ["empty", "emptyNull"] {
        let reply = try decodeReply(fixtures[key]!)
        let pane = MacPaneController(column: .detail)
        let session = MacSession(instance: reply.instance!, screen: reply.screen!, editor: nil)
        pane.show(session)
        expect(!pane.gridView.isHidden && pane.gridView.tiles.isEmpty, "Go \(key) reply renders a grid with zero tiles")
        expect(mediaViews(NSTextField.self, in: pane.view).contains {
            !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == "No tiles here."
        }, "Go \(key) reply displays list.empty")
    }
}
func checkRejectedGridActions(_ fixtures: [String: String]) throws {
    let reply = try decodeReply(fixtures["rejected"]!)
    let pane = MacPaneController(column: .detail)
    let session = MacSession(instance: reply.instance!, screen: reply.screen!, editor: nil)
    pane.show(session)
    let tile = pane.gridView.tile(id: "b")!
    expect(mediaViews(NSButton.self, in: tile).isEmpty, "grid exposes no inline swipe actions")
    let menu = tile.menu!
    pane.gridView.menuNeedsUpdate(menu)
    expect(menu.items.map(\.title) == ["Open"], "grid menu offers destination activation only")
}
func collectionBackend(_ fixtures: [String: String], log: FileWireLog) -> GofastrMacBackend {
    GofastrMacBackend(start: { _ in }, stop: {}, root: { "/collection" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            return #"{"version":1,"connection":"collection"}"#
        case "open":
            switch input["route"] as? String {
            case "/child": return fixtures["child"]!
            case "/deeper": return fixtures["deeper"]!
            case "/sheet": return fixtures["sheet"]!
            default: break
            }
            let values = (input["values"] as? [String: String]) ?? [:]
            if values["stock"] == "true" { return fixtures["filter"]! }
            if values["q"] == "  fruit  " { return fixtures["search"]! }
            if values["page"] == "more" { return fixtures["page"]! }
            return fixtures["initial"]!
        case "complete":
            let requestID = input["requestId"] as? String
            let action = log.matching("action").last { $0["requestId"] as? String == requestID }
            switch action?["action"] as? String {
            case "deeper":
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"push","route":"/deeper"}}}"#
            case "show-sheet":
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}}"#
            case "submit":
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"dismiss"}}}"#
            default:
                return #"{"version":1,"response":{"version":1}}"#
            }
        case "action":
            return #"{"version":1,"response":{"version":1}}"#
        default:
            return #"{"version":1}"#
        }
    })
}
func clickCollectionToolbarAction(_ label: String, in host: NSWindow) {
    awaitUI("toolbar action " + label) { host.toolbar?.items.contains { $0.label == label } == true }
    let item = host.toolbar!.items.first { $0.label == label }!
    expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click " + label)
}
func checkGridQuery(_ fixtures: [String: String], in dir: URL) throws {
    let log = FileWireLog()
    let renderer = GofastrMacRenderer(backend: collectionBackend(fixtures, log: log))
    renderer.start(directory: dir.path, title: "Collection")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let pane = split.splitViewItems[1].viewController as! MacPaneController
    let grid = pane.gridView
    awaitUI("content grid opens") { grid.tiles.count == 2 }
    expect(grid.toggleSelection(tileID: "b"), "select a tile whose destination opens in detail")
    awaitUI("selected tile opens its detail") { log.matching("open").contains { $0["route"] as? String == "/child" } }
    let more = mediaViews(NSButton.self, in: pane.view).first { $0.title == "Load More" }!
    more.performClick(nil)
    awaitUI("next page opens") { grid.tiles.count == 3 }
    expect(grid.selectedIDs == ["b"], "paging with the same search and filter preserves selection")
    let search = host.toolbar!.items.compactMap { $0 as? NSSearchToolbarItem }.first!.searchField
    search.stringValue = " "
    expect(NSApp.sendAction(search.action!, to: search.target, from: search), "submit equivalent search")
    awaitUI("equivalent search resets the page") { grid.tiles.count == 2 }
    expect(grid.selectedIDs == ["b"], "equivalent rendered query preserves selection")
    clickCollectionToolbarAction("Open deeper", in: host)
    clickCollectionToolbarAction("Inspect rows", in: host)
    awaitUI("ordinary detail list submits action") { log.matching("action").contains { $0["action"] as? String == "inspect" } }
    let inspectValues = log.matching("action").first { $0["action"] as? String == "inspect" }?["values"] as? [String: String]
    expect(inspectValues?["selected"] == #"["a","b"]"#, "ordinary detail action retains both Go-selected rows")
    awaitUI("detail action refreshes the ordinary list") {
        log.matching("open").filter { $0["route"] as? String == "/deeper" }.count == 2
    }
    search.stringValue = "  fruit  "
    expect(NSApp.sendAction(search.action!, to: search.target, from: search), "submit changed search")
    awaitUI("changed search opens") { pane.screen?.values?["q"] == "fruit" }
    expect(grid.tile(id: "b") != nil && grid.selectedIDs.isEmpty, "changed search clears overlapping selection with detail still open")
    expect(grid.focusedTileID == "a", "changed search starts focus in the new results")
    expect(grid.toggleSelection(tileID: "b"), "select the overlapping tile in the new query")
    let filter = host.toolbar!.items.compactMap { $0 as? NSMenuToolbarItem }.first { $0.label == "Filter" }!
    let choice = filter.menu.items.first { ($0.representedObject as? [String]) == ["stock", "true"] }!
    expect(NSApp.sendAction(choice.action!, to: choice.target, from: choice), "change filter")
    awaitUI("changed filter opens") { pane.screen?.values?["stock"] == "true" }
    expect(grid.tile(id: "b") != nil && grid.selectedIDs.isEmpty, "changed filter clears overlapping selection")
    renderer.goBack(nil)
    awaitUI("Back restores the first detail") { host.toolbar?.items.contains { $0.label == "Open deeper" } == true }
    expect(grid.selectedIDs.isEmpty && grid.focusedTileID == "a", "Back leaves the new query's selection and focus intact")
    let save = host.toolbar!.items.first { $0.label == "Save selection" }!
    expect(NSApp.sendAction(save.action!, to: save.target, from: save), "submit screen action after filtering")
    awaitUI("screen action submits filtered collection") { log.matching("action").contains { $0["action"] as? String == "save" } }
    let submitted = log.matching("action").first { $0["action"] as? String == "save" }?["values"] as? [String: String]
    expect(submitted?["selected"] == "[]" && submitted?["q"] == "fruit" && submitted?["stock"] == "true", "screen action gets the new canonical query and empty selection")
}
func checkOrdinarySheetSelection(_ fixtures: [String: String], in dir: URL) {
    let log = FileWireLog()
    let renderer = GofastrMacRenderer(backend: collectionBackend(fixtures, log: log))
    renderer.start(directory: dir.path, title: "Sheet Selection")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let pane = split.splitViewItems[1].viewController as! MacPaneController
    let grid = pane.gridView
    awaitUI("collection opens before the sheet") { grid.tile(id: "b") != nil }
    expect(grid.activateTile(id: "b"), "open the tile detail")
    clickCollectionToolbarAction("Open deeper", in: host)
    clickCollectionToolbarAction("Show choices sheet", in: host)
    awaitUI("ordinary list sheet mounts") { host.attachedSheet != nil }
    let sheet = host.attachedSheet!.contentViewController as! MacSheetController
    let submit = mediaViews(NSButton.self, in: sheet.view).first { $0.title == "Submit choices" }!
    submit.performClick(nil)
    awaitUI("ordinary list sheet closes after submission") { host.attachedSheet == nil }
    let submitted = log.matching("action").first { $0["action"] as? String == "submit" }?["values"] as? [String: String]
    expect(submitted?["selected"] == #"["a","b"]"#, "ordinary sheet action retains both Go-selected rows")
}
`

const sectionedListChecks = `
func loadFixtureReply(_ name: String, in dir: URL) throws -> MacReply {
    let data = try Data(contentsOf: dir.appendingPathComponent(name))
    return try decodeReply(String(decoding: data, as: UTF8.self))
}
func paneTable(_ pane: MacPaneController) -> MacTableView { mediaViews(MacTableView.self, in: pane.view).first! }
func paneEmptyMessage(_ pane: MacPaneController) -> NSTextField {
    pane.view.subviews.compactMap { $0 as? NSTextField }.first!
}
func makeOptionArrowEvent(keyCode: UInt16, window: NSWindow) -> NSEvent {
    let flags: NSEvent.ModifierFlags = [.option, .numericPad, .function]
    let chars = keyCode == 126 ? String(UnicodeScalar(NSUpArrowFunctionKey)!) : String(UnicodeScalar(NSDownArrowFunctionKey)!)
    return NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags, timestamp: 0, windowNumber: window.windowNumber, context: nil, characters: chars,
                            charactersIgnoringModifiers: chars, isARepeat: false, keyCode: keyCode)!
}
func checkSectionedLists(in dir: URL) throws {
    let initial = try loadFixtureReply("gallery_sections_initial.json", in: dir)
    let reversed = try loadFixtureReply("gallery_sections_reversed.json", in: dir)
    let moved = try loadFixtureReply("gallery_sections_moved.json", in: dir)
    let initialList = initial.screen!.list!
    expect(initialList.rows.isEmpty, "Go-marshaled sectioned list with null rows decodes rows as empty")
    expect(initialList.sections?.map(\.id) == ["todo", "done"], "sections decode in declared order")
    expect(initialList.sections?.map(\.header) == ["To do", "Done"], "section headers decode")
    let pane = MacPaneController(column: .detail)
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 420), styleMask: [.titled, .closable], backing: .buffered, defer: false)
    window.contentView = pane.view
    pane.view.frame = window.contentLayoutRect
    defer { window.orderOut(nil) }
    pane.show(MacSession(instance: initial.instance!, screen: initial.screen!, editor: nil))
    let table = paneTable(pane)
    expect(pane.numberOfRows(in: table) == 5, "two section headers plus three rows")
    expect(pane.tableView(table, isGroupRow: 0) && pane.tableView(table, isGroupRow: 3), "section headers are group rows")
    expect(!pane.tableView(table, isGroupRow: 1) && !pane.tableView(table, isGroupRow: 2) && !pane.tableView(table, isGroupRow: 4), "data rows are not group rows")
    let firstHeader = pane.tableView(table, viewFor: nil, row: 0) as? MacSectionHeaderView
    expect(firstHeader != nil, "group row uses MacSectionHeaderView even when tableColumn is nil")
    expect(firstHeader?.textField?.stringValue == "To do" && firstHeader?.accessibilityLabel() == "To do" &&
        firstHeader?.accessibilityRoleDescription() == "section heading" && firstHeader?.accessibilityPerformPress() == false, "section header exposes accessible heading metadata and refuses press")
    expect(!pane.tableView(table, shouldSelectRow: 0) && !pane.tableView(table, shouldSelectRow: 3), "headers are non-selectable")
    expect(pane.tableView(table, shouldSelectRow: 1), "enabled row is selectable")
    expect(pane.tableView(table, selectionIndexesForProposedSelection: IndexSet([0, 1, 3])) == IndexSet([1]), "proposed selection strips section headers")
    let headerMenu = NSMenu()
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    pane.menuNeedsUpdate(headerMenu)
    expect(headerMenu.items.isEmpty, "headers expose no row context menu")
    expect(table.allowsMultipleSelection, "sectioned list with selection allows multiple selection")
    table.selectRowIndexes(IndexSet([1, 4]), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    expect(pane.selectedRows.map(\.id) == ["budget", "venue"], "selected budget and venue")
    expect(pane.tableView(table, selectionIndexesForProposedSelection: IndexSet([1, 2, 4])) == IndexSet([1, 4]), "selection maximum caps at two tasks")
    expect(window.makeFirstResponder(table), "table accepts keyboard focus")
    pane.show(MacSession(instance: reversed.instance!, screen: reversed.screen!, editor: nil))
    expect(pane.entries.map { $0.headerTitle ?? ($0.row?.id ?? "") } == ["Done", "venue", "To do", "budget", "agenda"], "reversed section order matches declared sections")
    expect(table.selectedRowIndexes == IndexSet([1, 3]), "selection indexes follow stable IDs across section reorder")
    expect(pane.selectedRows.map(\.id) == ["venue", "budget"], "selected IDs stay venue and budget")
    expect(pane.focusedRowID == "budget" || pane.focusedRowID == "venue", "focused row ID survives section reorder")
    expect(window.firstResponder === table, "keyboard focus stays on table after section reorder")
    table.selectRowIndexes(IndexSet(integer: 3), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    expect(pane.focusedRowID == "budget", "budget is focused before cross-section move")
    var actionFired: [String] = []
    pane.onRowAction = { row, action in actionFired.append((row.id ?? "") + ":" + action.id) }
    let budgetMenu = NSMenu()
    pane.menuNeedsUpdate(budgetMenu)
    let markDoneIndex = budgetMenu.items.firstIndex { $0.title == "Mark done" }!
    budgetMenu.performActionForItem(at: markDoneIndex)
    expect(actionFired == ["budget:done"], "Mark done row action fires for budget")
    pane.show(MacSession(instance: moved.instance!, screen: moved.screen!, editor: nil))
    expect(pane.entries.map { $0.headerTitle ?? ($0.row?.id ?? "") } == ["Done", "venue", "budget", "To do", "agenda"], "budget moved from To do into Done")
    expect(table.selectedRowIndexes == IndexSet([2]), "selection index follows budget across sections")
    expect(pane.selectedRows.map(\.id) == ["budget"], "budget stays selected after cross-section move")
    expect(pane.focusedRowID == "budget" && window.firstResponder === table, "focus follows budget across sections")
    let sparse = try decodeReply(#"{"version":1,"instance":"sp1","screen":{"route":"/sparse","title":"Sparse","list":{"empty":"No items in any section.","selection":{"key":"sel","selected":["x","y"],"maximum":3},"sections":[{"id":"empty-top","header":"Empty Top","rows":[]},{"id":"active","header":"Active","rows":[{"id":"x","title":"X"},{"id":"y","title":"Y"}]},{"id":"empty-mid","header":"Empty Mid","rows":null},{"id":"off","header":"Disabled Group","rows":[{"id":"z","title":"Z","disabled":true}]}]}}}"#)
    pane.show(MacSession(instance: "sp1", screen: sparse.screen!, editor: nil))
    expect(pane.entries.map { $0.headerTitle ?? ($0.row?.id ?? "") } == ["Active", "x", "y", "Disabled Group", "z"], "empty sections omit their headers")
    expect(!pane.tableView(table, shouldSelectRow: 4), "disabled row in section is non-selectable")
    expect(pane.selectedRows.map(\.id) == ["x", "y"], "initial enabled selections applied")
    expect(paneEmptyMessage(pane).isHidden, "empty message hidden when at least one section has rows")
    let pruned = try decodeReply(#"{"version":1,"instance":"sp2","screen":{"route":"/sparse","title":"Sparse","list":{"empty":"No items in any section.","selection":{"key":"sel","maximum":3},"sections":[{"id":"active","header":"Active","rows":[{"id":"y","title":"Y","disabled":true},{"id":"w","title":"W"}]}]}}}"#)
    pane.show(MacSession(instance: "sp2", screen: pruned.screen!, editor: nil))
    expect(pane.selectedRows.isEmpty && table.selectedRowIndexes.isEmpty, "removed and disabled IDs are pruned from selection")
    expect(pane.focusedRowID == nil, "disabled focused ID is pruned cleanly")
    let allEmpty = try decodeReply(#"{"version":1,"instance":"sp3","screen":{"route":"/sparse","title":"Sparse","list":{"empty":"No items in any section.","sections":[{"id":"a","header":"First","rows":[]},{"id":"b","header":"Second","rows":null}]}}}"#)
    pane.show(MacSession(instance: "sp3", screen: allEmpty.screen!, editor: nil))
    expect(pane.numberOfRows(in: table) == 0 && pane.entries.isEmpty, "all-empty sectioned list renders no headers")
    expect(!paneEmptyMessage(pane).isHidden && paneEmptyMessage(pane).stringValue == "No items in any section.", "all-empty sectioned list displays list.empty")
}
func checkSectionedRefreshSelection() throws {
    let log = FileWireLog()
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            return #"{"version":1,"connection":"sectioned-refresh"}"#
        case "open":
            if input["route"] as? String == "/detail" { return #"{"version":1,"instance":"detail","screen":{"route":"/detail","title":"Detail","text":"Open detail"}}"# }
            let detail = #"{"id":"detail","title":"Detail","destination":"/detail"}"#
            let local = #"{"id":"local","title":"Local","trailingActions":[{"id":"refresh","label":"Refresh"}]}"#
            let refreshCount = log.matching("action").count
            let rows = refreshCount == 0 ? [detail, local] : [local, detail]
            return #"{"version":1,"instance":"list-\#(refreshCount)","screen":{"route":"/","title":"Sectioned","actions":[{"id":"refresh","label":"Refresh","icon":"refresh"}],"list":{"sections":[{"id":"one","header":"One","rows":[\#(rows.joined(separator: ","))]}]}}}"#
        case "action", "complete":
            return #"{"version":1,"response":{"version":1}}"#
        default:
            return #"{"version":1}"#
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: NSTemporaryDirectory(), title: "Sectioned Refresh")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let content = split.splitViewItems[1].viewController as! MacPaneController
    let detail = split.splitViewItems[2].viewController as! MacPaneController
    let table = paneTable(content)
    awaitUI("sectioned content list mounted") { content.entries.count == 3 }
    table.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("detail opened from the first row") { detail.screen?.route == "/detail" }
    table.selectRowIndexes(IndexSet(integer: 2), byExtendingSelection: false)
    expect(host.makeFirstResponder(table), "content table accepts keyboard focus")
    expect(content.selectedRows.map(\.id) == ["local"] && content.focusedRowID == "local", "local row owns selection and focus while another row's detail is open")
    let refresh = host.toolbar!.items.first { $0.label == "Refresh" }!
    expect(NSApp.sendAction(refresh.action!, to: refresh.target, from: refresh), "refresh sectioned list")
    awaitUI("sectioned list reopened with swapped rows") { content.entries[1].row?.id == "local" }
    expect(table.selectedRow == 1 && content.selectedRows.map(\.id) == ["local"] && content.focusedRowID == "local" && host.firstResponder === table,
        "same-list refresh preserves the selected and focused row with another detail open")
    expect(detail.screen?.route == "/detail", "refresh preserves the open detail")
}
func checkStaleMoveMenu() throws {
    func session(_ instance: String, _ rowIDs: [String]) throws -> MacSession {
        let reply = try decodeReply(#"{"version":1,"screen":{"route":"/reorder","title":"Reorder","list":{"reorderAction":"move","rows":[\#(rowIDs.map { #"{"id":"\#($0)","title":"\#($0)"}"# }.joined(separator: ","))]}}}"#)
        return MacSession(instance: instance, screen: reply.screen!, editor: nil)
    }
    let pane = MacPaneController(column: .detail)
    var emitted: [MacReorderPayload] = []
    pane.onReorder = { emitted.append($0) }
    pane.show(try session("original", ["a", "b", "c", "d", "e"]))
    paneTable(pane).selectRowIndexes(IndexSet(integer: 2), byExtendingSelection: false)
    func moveItems() -> [NSMenuItem] {
        let menu = NSMenu()
        pane.menuNeedsUpdate(menu)
        let items = menu.items.filter { $0.title == "Move Up" || $0.title == "Move Down" }
        expect(items.count == 2 && items.allSatisfy(\.isEnabled), "both directions are enabled in the move menu")
        return items
    }
    func click(_ items: [NSMenuItem]) {
        for item in items {
            expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + item.title)
        }
    }
    let oldItems = moveItems()
    let refreshedOrder = ["b", "a", "c", "e", "d"]
    pane.show(try session("original", refreshedOrder))
    click(oldItems)
    expect(emitted.isEmpty, "stale move items cannot cross different neighbors")
    let previousInstanceItems = moveItems()
    pane.show(try session("renewed", refreshedOrder))
    click(previousInstanceItems)
    expect(emitted.isEmpty, "move items from an old instance cannot submit an identical move")
    click(moveItems())
    expect(emitted == [MacReorderPayload(action: "move", rowID: "c", direction: .up, neighborID: "a"),
        MacReorderPayload(action: "move", rowID: "c", direction: .down, neighborID: "e"), ], "fresh move items emit both displayed neighbor IDs")
}
func checkListReordering(in dir: URL) throws {
    let initial = try loadFixtureReply("gallery_reorder_initial.json", in: dir)
    let list = initial.screen!.list!
    expect(list.reorderAction == "move", "reorderAction decoded from Go Gallery reply")
    expect(list.rows.map(\.id) == ["plan", "pack", "meet", "archived"], "Gallery reorder rows decoded")
    expect(list.rows[3].disabled == true, "archived row is disabled")
    let sectionedForGuard = try decodeReply(#"{"version":1,"instance":"sg","screen":{"route":"/sg","title":"Guard","list":{"reorderAction":"move","sections":[{"id":"s1","header":"One","rows":[{"id":"r1","title":"R1"},{"id":"r2","title":"R2"}]},{"id":"s2","header":"Two","rows":[{"id":"r3","title":"R3"}]}]}}}"#).screen!.list!
    let guardEntries = macListEntries(sectionedForGuard)
    expect(macMoveNeighbor(in: guardEntries, list: sectionedForGuard, rowID: "r2", direction: .down) == nil, "cannot reorder past section bottom boundary")
    expect(macMoveNeighbor(in: guardEntries, list: sectionedForGuard, rowID: "r3", direction: .up) == nil, "cannot reorder past section top boundary")
    expect(macMoveNeighbor(in: guardEntries, list: sectionedForGuard, rowID: "r2", direction: .up) == "r1", "can reorder within section")
    let pane = MacPaneController(column: .detail)
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 480, height: 420), styleMask: [.titled, .closable], backing: .buffered, defer: false)
    window.contentView = pane.view
    pane.view.frame = window.contentLayoutRect
    defer { window.orderOut(nil) }
    var interactive = true
    pane.canInteract = { interactive }
    var emitted: [MacReorderPayload] = []
    pane.onReorder = { emitted.append($0) }
    pane.show(MacSession(instance: initial.instance!, screen: initial.screen!, editor: nil))
    let table = paneTable(pane)
    let row0 = pane.tableView(table, viewFor: table.tableColumns.first, row: 0) as! MacRowView
    let row1 = pane.tableView(table, viewFor: table.tableColumns.first, row: 1) as! MacRowView
    let row2 = pane.tableView(table, viewFor: table.tableColumns.first, row: 2) as! MacRowView
    let row3 = pane.tableView(table, viewFor: table.tableColumns.first, row: 3) as! MacRowView
    expect(!row0.reorderControls.isHidden, "reorderable rows show reorder buttons")
    expect(!row0.reorderControls.moveUpButton.isEnabled && row0.reorderControls.moveDownButton.isEnabled, "top boundary disables Move Up and enables Move Down")
    expect(row0.reorderControls.moveUpButton.accessibilityLabel() == "Move Plan the route up" && row0.reorderControls.moveDownButton.accessibilityLabel() == "Move Plan the route down",
        "Move Up/Down VoiceOver labels name the row and direction")
    expect(row1.reorderControls.moveUpButton.isEnabled && row1.reorderControls.moveDownButton.isEnabled, "interior enabled row enables both Move Up and Move Down")
    expect(row2.reorderControls.moveUpButton.isEnabled && !row2.reorderControls.moveDownButton.isEnabled, "row above disabled neighbor disables Move Down")
    expect(!row3.reorderControls.moveUpButton.isEnabled && !row3.reorderControls.moveDownButton.isEnabled, "disabled row disables both Move Up and Move Down")
    interactive = false
    row1.reorderControls.moveUpButton.performClick(nil)
    table.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    table.keyDown(with: makeOptionArrowEvent(keyCode: 126, window: window))
    let blockedMenu = NSMenu()
    pane.menuNeedsUpdate(blockedMenu)
    let blockedUp = blockedMenu.items.first { $0.title == "Move Up" }
    let blockedDown = blockedMenu.items.first { $0.title == "Move Down" }
    expect(blockedUp?.isEnabled == false && blockedDown?.isEnabled == false, "context menu disables Move Up/Down when not interactive")
    expect(emitted.isEmpty, "non-interactive state blocks all reorder submissions")
    interactive = true
    row1.reorderControls.moveUpButton.performClick(nil)
    expect(emitted.count == 1 && emitted[0] == MacReorderPayload(action: "move", rowID: "pack", direction: .up, neighborID: "plan") && emitted[0].extraValues == ["row": "pack", "moveBefore": "plan"],
        "Move Up emits exact row + moveBefore payload")
    let afterUp = try decodeReply(#"{"version":1,"instance":"r2","screen":{"route":"/lists/reorder","title":"Reorder a list","list":{"reorderAction":"move","rows":[{"id":"pack","title":"Pack supplies","destination":"/lists/reorder/pack"},{"id":"plan","title":"Plan the route","destination":"/lists/reorder/plan"},{"id":"meet","title":"Arrange a meeting place","destination":"/lists/reorder/meet"},{"id":"archived","title":"Archived step","disabled":true}]}}}"#)
    pane.show(MacSession(instance: "r2", screen: afterUp.screen!, editor: nil))
    expect(table.selectedRow == 0 && pane.selectedRows.map(\.id) == ["pack"], "selection follows moved row to index 0")
    expect(pane.focusedRowID == "pack" && window.firstResponder === table, "keyboard focus returns to moved row after refresh")
    let movedRow0 = pane.tableView(table, viewFor: table.tableColumns.first, row: 0) as! MacRowView
    expect(!movedRow0.reorderControls.moveUpButton.isEnabled && movedRow0.reorderControls.moveDownButton.isEnabled, "after reaching top, Move Up disables and Move Down stays enabled")
    table.keyDown(with: makeOptionArrowEvent(keyCode: 126, window: window))
    expect(emitted.count == 1, "Option+Up at top boundary emits nothing")
    table.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: window))
    expect(emitted.count == 2 && emitted[1] == MacReorderPayload(action: "move", rowID: "pack", direction: .down, neighborID: "plan") && emitted[1].extraValues == ["row": "pack", "moveAfter": "plan"],
        "Option+Down emits exact row + moveAfter payload")
    table.selectRowIndexes(IndexSet(integer: 2), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    table.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: window))
    expect(emitted.count == 2, "Option+Down into disabled neighbor emits nothing")
    let encoded = try JSONSerialization.data(withJSONObject: emitted.map { ["action": $0.action, "values": $0.extraValues] })
    try encoded.write(to: dir.appendingPathComponent("emitted_reorders.json"))
}
func checkSectionedAndReorderRendererWiring(in dir: URL) throws {
    let log = FileWireLog()
    let releaseMove = DispatchSemaphore(value: 0)
    let stateLock = NSLock()
    var order = ["plan", "pack", "meet", "archived"]
    var holdFirstMove = true
    var moveActionsSeen = 0
    func rowJSON(_ id: String) -> [String: Any] {
        switch id {
        case "plan": return ["id": "plan", "title": "Plan the route", "destination": "/step/plan"]
        case "pack": return ["id": "pack", "title": "Pack supplies", "destination": "/step/pack"]
        case "meet": return ["id": "meet", "title": "Arrange a meeting place", "destination": "/step/meet"]
        default: return ["id": "archived", "title": "Archived step", "disabled": true]
        }
    }
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any]) throws -> String {
            try json(fields.merging(["version": 1]) { current, _ in current })
        }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as! [String: Any]
            let caps = hello["capabilities"] as! [String: String]
            expect(caps["sectioned-list/v1"] == "available" && caps["list-reorder/v1"] == "available", "GofastrMacRenderer hello advertises sectioned-list/v1 and list-reorder/v1")
            return try reply(["connection": "reorder-conn"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/":
                stateLock.lock()
                let rows = order.map(rowJSON)
                stateLock.unlock()
                return try reply(["instance": "list-\(log.matching("open").count)", "screen": ["route": "/",
                        "title": "Reorder", "actions": [["id": "open-sheet", "label": "Sheet", "icon": "info"]], "list": ["reorderAction": "move", "rows": rows], ], ])
            case "/step/plan":
                return try reply(["instance": "detail-plan", "screen": ["route": "/step/plan",
                        "title": "Plan the route", "form": ["fields": [["key": "note", "label": "Note", "kind": "multiline", "value": ""]], "draft": ["key": "plan-draft", "changed": "Draft saved"], ], ], ])
            case "/modal":
                return try reply(["instance": "sheet-modal", "screen": ["route": "/modal", "title": "Modal", "text": "Blocking sheet."], ])
            default:
                expect(false, "unexpected route " + route)
                return try reply([:])
            }
        case "action":
            let action = input["action"] as? String ?? ""
            if action == "move" {
                let values = input["values"] as? [String: String] ?? [:]
                stateLock.lock()
                moveActionsSeen += 1
                let shouldHold = holdFirstMove
                holdFirstMove = false
                stateLock.unlock()
                if shouldHold { expect(releaseMove.wait(timeout: .now() + 10) == .success, "release blocked reorder action") }
                stateLock.lock()
                if let id = values["row"], let idx = order.firstIndex(of: id) {
                    if let before = values["moveBefore"], idx > 0, order[idx - 1] == before {
                        order.swapAt(idx, idx - 1)
                    } else if let after = values["moveAfter"], idx + 1 < order.count, order[idx + 1] == after { order.swapAt(idx, idx + 1) }
                }
                stateLock.unlock()
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            let reqID = input["requestId"] as? String
            let act = log.matching("action").first { $0["requestId"] as? String == reqID }
            if act?["action"] as? String == "open-sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/modal"]]]) }
            return try reply(["response": ["version": 1, "announcement": "Moved."]])
        case "checkpoint":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["revision": input["revision"]!, "editor": ["baseline": ["note": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false, ]])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Reorder Wiring")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        releaseMove.signal()
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let content = split.splitViewItems[1].viewController as! MacPaneController
    let detail = split.splitViewItems[2].viewController as! MacPaneController
    let contentTable = paneTable(content)
    awaitUI("reorder list loaded") { content.entries.count == 4 }
    contentTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    content.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: contentTable))
    awaitUI("plan detail form opened") { detail.screen?.route == "/step/plan" }
    detail.onFieldChange?("note", "Keep this unsaved draft")
    let packCell = content.tableView(contentTable, viewFor: contentTable.tableColumns.first, row: 1) as! MacRowView
    packCell.reorderControls.moveUpButton.performClick(nil)
    awaitUI("first reorder action reached backend") { log.matching("action").count == 1 }
    let firstAction = log.matching("action")[0]
    expect(firstAction["action"] as? String == "move" && (firstAction["values"] as? [String: String]) == ["row": "pack", "moveBefore": "plan"], "renderer submits exact reorder action and values")
    packCell.reorderControls.moveDownButton.performClick(nil)
    contentTable.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: host))
    expect(log.matching("action").count == 1, "busy state blocks concurrent reorder submissions")
    releaseMove.signal()
    awaitUI("reordered list refreshed") { content.entries.first?.row?.id == "pack" }
    expect(content.selectedRows.map(\.id) == ["pack"] && content.focusedRowID == "pack" && host.firstResponder === contentTable, "after reload, selection and keyboard focus stay on moved row pack")
    expect(detail.screen?.route == "/step/plan", "open detail editor stays mounted across content reorder")
    let sheetButton = host.toolbar!.items.first { $0.label == "Sheet" }!
    expect(NSApp.sendAction(sheetButton.action!, to: sheetButton.target, from: sheetButton), "open modal sheet")
    awaitUI("modal sheet attached") { host.attachedSheet?.title == "Modal" }
    let coveredPack = content.tableView(contentTable, viewFor: contentTable.tableColumns.first, row: 0) as! MacRowView
    coveredPack.reorderControls.moveDownButton.performClick(nil)
    contentTable.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: host))
    expect(moveActionsSeen == 1, "active modal sheet blocks reorder on covered list")
    let sheetController = host.attachedSheet!.contentViewController as! MacSheetController
    sheetController.onCancel?()
    awaitUI("modal sheet dismissed") { host.attachedSheet == nil }
    let packAtTop = content.tableView(contentTable, viewFor: contentTable.tableColumns.first, row: 0) as! MacRowView
    packAtTop.reorderControls.moveDownButton.performClick(nil)
    awaitUI("pack moved back down") { content.entries.map { $0.row?.id ?? "" } == ["plan", "pack", "meet", "archived"] }
    expect(content.selectedRows.map(\.id) == ["pack"] && content.focusedRowID == "pack" && host.firstResponder === contentTable, "focus returns to moved row pack at index 1 after sheet dismissal")
}
`

const tableChecks = `
func loadTableFixture(_ name: String, in dir: URL) throws -> String { try String(contentsOf: dir.appendingPathComponent(name), encoding: .utf8) }
func makeKeyEvent(keyCode: UInt16, characters: String = "") -> NSEvent {
    NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil, characters: characters, charactersIgnoringModifiers: characters, isARepeat: false, keyCode: keyCode
    )!
}
func checkTableDecodingAndSorting(in dir: URL) throws {
    let galleryReply = try decodeReply(loadTableFixture("gallery_table_reply.json", in: dir))
    let galleryScreen = galleryReply.screen!
    let galleryTable = galleryScreen.table!
    expect(galleryScreen.route == "/gallery/table" && galleryScreen.title == "Stock counts", "decoded gallery table screen")
    expect(galleryTable.columns.map(\.id) == ["item", "count", "unit"], "gallery table column IDs")
    expect(galleryTable.columns.map(\.sort) == ["text", "integer", nil], "gallery table column sort kinds")
    expect(galleryTable.rows.map(\.id) == ["boxes", "labels", "tape"], "gallery table row IDs")
    expect(galleryTable.selection?.key == "item", "gallery table selection key")
    expect(galleryTable.effectiveOrder == .none, "gallery table starts in source order")
    expect(galleryTable.orderedRows(for: MacTableOrder(column: "count", descending: false)).map(\.id) == ["labels", "tape", "boxes"], "gallery count sorts numerically (2 < 4 < 10), not lexicographically")
    expect(galleryTable.orderedRows(for: MacTableOrder(column: "count", descending: true)).map(\.id) == ["boxes", "tape", "labels"], "gallery count sorts descending numerically")
    let edgeReply = try decodeReply(loadTableFixture("edge_table_reply.json", in: dir))
    let edgeTable = edgeReply.screen!.table!
    expect(edgeTable.effectiveOrder == MacTableOrder(column: "count", descending: true), "initial descending order decoded")
    expect(edgeTable.initialSelectedID() == "r_zero", "initial enabled selection decoded")
    let intAsc = edgeTable.orderedRows(for: MacTableOrder(column: "count", descending: false)).map(\.id)
    expect(intAsc == ["r_min", "r_neg10", "r_neg2", "r_zero", "r_tie1", "r_tie2", "r_disabled", "r_max"], "Int64 ascending preserves Int64.min/max, signed negatives, and source-order tie (r_tie1 before r_tie2)")
    let intDesc = edgeTable.orderedRows(for: MacTableOrder(column: "count", descending: true)).map(\.id)
    expect(intDesc == ["r_max", "r_disabled", "r_tie1", "r_tie2", "r_zero", "r_neg2", "r_neg10", "r_min"], "Int64 descending preserves source-order tie (r_tie1 before r_tie2)")
    let textAsc = edgeTable.orderedRows(for: MacTableOrder(column: "name", descending: false)).map(\.id)
    expect(textAsc == ["r_disabled", "r_neg10", "r_zero", "r_max", "r_tie1", "r_min", "r_neg2", "r_tie2"],
           "case-sensitive UTF-8 ascending orders ASCII uppercase before lowercase, decomposed e+combining before composed e-acute, and preserves ties (r_max before r_tie1)")
    let textDesc = edgeTable.orderedRows(for: MacTableOrder(column: "name", descending: true)).map(\.id)
    expect(textDesc == ["r_tie2", "r_neg2", "r_min", "r_max", "r_tie1", "r_zero", "r_neg10", "r_disabled"], "case-sensitive UTF-8 descending preserves source-order tie (r_max before r_tie1)")
    expect(edgeTable.nextOrder(clicking: "unit", current: .none) == nil, "non-sortable column refuses sort")
    let firstClick = edgeTable.nextOrder(clicking: "name", current: .none)!
    expect(firstClick == MacTableOrder(column: "name", descending: false), "first click sorts ascending")
    let secondClick = edgeTable.nextOrder(clicking: "name", current: firstClick)!
    expect(secondClick == MacTableOrder(column: "name", descending: true), "second click flips descending")
    let thirdClick = edgeTable.nextOrder(clicking: "name", current: secondClick)!
    expect(thirdClick == MacTableOrder(column: "name", descending: false), "third click cycles back to ascending")
    let switchCol = edgeTable.nextOrder(clicking: "count", current: secondClick)!
    expect(switchCol == MacTableOrder(column: "count", descending: false), "switching to another column starts ascending")
    let fallbackTable = MacTable(columns: [MacTableColumn(id: "n", label: "N", sort: "integer")], rows: [MacTableRow(id: "a", cells: ["beta"]),
            MacTableRow(id: "b", cells: ["Alpha"]), MacTableRow(id: "c", cells: ["Alpha"]), ])
    expect(fallbackTable.orderedRows(for: MacTableOrder(column: "n", descending: false)).map(\.id) == ["b", "c", "a"], "integer column falls back to case-sensitive UTF-8 with stable ties")
    expect(fallbackTable.orderedRows(for: MacTableOrder(column: "n", descending: true)).map(\.id) == ["a", "b", "c"], "integer column fallback descending keeps source tie order")
    let emptyDefault = try decodeReply(loadTableFixture("empty_default_reply.json", in: dir)).screen!.table!
    expect(emptyDefault.rows.isEmpty && emptyDefault.emptyMessage == "No rows.", "nil Go slice decodes as empty table with default message")
    let emptyCustom = try decodeReply(loadTableFixture("empty_custom_reply.json", in: dir)).screen!.table!
    expect(emptyCustom.rows.isEmpty && emptyCustom.emptyMessage == "No stock records.", "custom empty message preserved")
}
func checkTableViewBehavior(in dir: URL) throws {
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 320), styleMask: [.titled, .resizable], backing: .buffered, defer: false)
    let pane = MacPaneController(column: .detail)
    window.contentViewController = pane
    window.orderFront(nil)
    defer { window.orderOut(nil) }
    var openedDestinations: [String] = []
    var selectionEvents: [[String]] = []
    var interactive = true
    pane.canInteractTable = { interactive }
    pane.onOpenTableRow = { openedDestinations.append($0) }
    pane.onTableSelectionChange = { selectionEvents.append($0) }
    let edgeReply = try decodeReply(loadTableFixture("edge_table_reply.json", in: dir))
    let edgeSession = MacSession(instance: "e1", screen: edgeReply.screen!, editor: nil)
    pane.show(edgeSession)
    pane.view.layoutSubtreeIfNeeded()
    let ctrl = pane.dataTable
    let tv = ctrl.tableView
    expect(tv.headerView != nil, "table uses native NSTableHeaderView")
    expect(ctrl.scrollView.hasVerticalScroller && ctrl.scrollView.hasHorizontalScroller, "table scroll view supports vertical and horizontal scrolling")
    expect(ctrl.emptyLabel.isHidden, "non-empty table hides empty label")
    expect(ctrl.selectedRowID == "r_zero" && pane.selectedTableRowIDs == ["r_zero"], "initial selection applied")
    expect(edgeSession.values["pick"] == #"["r_zero"]"#, "initial selection synced to session values")
    let nameCol = tv.tableColumns[0]
    let countCol = tv.tableColumns[1]
    let unitCol = tv.tableColumns[2]
    expect(nameCol.title == "Name" && nameCol.headerCell.accessibilityLabel() == "Name" && nameCol.headerCell.accessibilityHelp() == "Click to sort ascending", "unsorted sortable header metadata")
    expect(countCol.title == "↓ Count" && countCol.headerCell.accessibilityLabel() == "Count, sorted descending" &&
           countCol.headerCell.accessibilityHelp() == "Click to sort ascending", "descending sorted header metadata")
    expect(unitCol.title == "Unit" && unitCol.headerCell.accessibilityLabel() == "Unit" && unitCol.headerCell.accessibilityHelp() == nil, "non-sortable header metadata")
    ctrl.tableView(tv, didClick: countCol)
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "clicking active header toggles ascending")
    expect(countCol.title == "↑ Count" && countCol.headerCell.accessibilityLabel() == "Count, sorted ascending" &&
           countCol.headerCell.accessibilityHelp() == "Click to sort descending", "ascending sorted header metadata")
    expect(ctrl.selectedRowID == "r_zero", "sorting keeps selected row ID")
    expect(tv.selectedRow == ctrl.displayedRows.firstIndex(where: { $0.id == "r_zero" }), "NSTableView selection follows row ID after sort")
    ctrl.tableView(tv, didClick: unitCol)
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "non-sortable column click ignored")
    expect(unitCol.title == "Unit", "non-sortable column gets no sort arrow")
    let disabledIdx = ctrl.displayedRows.firstIndex(where: { $0.id == "r_disabled" })!
    expect(!ctrl.tableView(tv, shouldSelectRow: disabledIdx), "shouldSelectRow refuses disabled row")
    let proposedDisabled = ctrl.tableView(tv, selectionIndexesForProposedSelection: IndexSet(integer: disabledIdx))
    expect(proposedDisabled == tv.selectedRowIndexes, "proposing disabled row keeps current valid selection")
    expect(!ctrl.selectRow(at: disabledIdx, userInitiated: true), "selectRow refuses disabled row")
    expect(!ctrl.activateRow(at: disabledIdx), "activateRow refuses disabled row even with destination")
    expect(openedDestinations.isEmpty, "disabled row never navigates")
    expect(ctrl.selectRow(id: "r_tie2", userInitiated: true), "select row before disabled row")
    tv.keyDown(with: makeKeyEvent(keyCode: 125))
    expect(ctrl.selectedRowID == "r_max", "Down arrow skips disabled row r_disabled to r_max")
    tv.keyDown(with: makeKeyEvent(keyCode: 126))
    expect(ctrl.selectedRowID == "r_tie2", "Up arrow skips disabled row r_disabled back to r_tie2")
    tv.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    tv.keyDown(with: makeKeyEvent(keyCode: 76, characters: "\r"))
    expect(openedDestinations == ["/item/tie2", "/item/tie2"], "Return and keypad Enter navigate to selected row destination")
    expect(ctrl.selectRow(id: "r_tie1", userInitiated: true), "select enabled row without destination")
    tv.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(openedDestinations.count == 2, "row without destination does not navigate")
    let maxIdx = ctrl.displayedRows.firstIndex(where: { $0.id == "r_max" })!
    let maxCell = ctrl.tableView(tv, viewFor: nameCol, row: maxIdx) as! MacDataTableCellView
    expect(maxCell.accessibilityPerformPress(), "VO press activates enabled row with destination")
    expect(openedDestinations.last == "/item/max", "VO press navigates to row destination")
    let disabledCell = ctrl.tableView(tv, viewFor: nameCol, row: disabledIdx) as! MacDataTableCellView
    expect(!disabledCell.accessibilityPerformPress(), "VO press refuses disabled row")
    interactive = false
    let orderBeforeBlock = ctrl.order
    let selectedBeforeBlock = ctrl.selectedRowID
    let openedBeforeBlock = openedDestinations.count
    ctrl.tableView(tv, didClick: nameCol)
    expect(ctrl.order == orderBeforeBlock, "canInteract=false blocks sorting")
    expect(!ctrl.tableView(tv, shouldSelectRow: 0), "canInteract=false blocks shouldSelectRow")
    expect(ctrl.tableView(tv, selectionIndexesForProposedSelection: IndexSet(integer: 0)) == tv.selectedRowIndexes, "canInteract=false blocks selection change")
    tv.keyDown(with: makeKeyEvent(keyCode: 125))
    tv.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(ctrl.selectedRowID == selectedBeforeBlock, "canInteract=false blocks keyboard selection")
    expect(openedDestinations.count == openedBeforeBlock, "canInteract=false blocks row activation")
    expect(!ctrl.activateRow(at: maxIdx), "canInteract=false blocks double-click / programmatic activation")
    interactive = true
    func makeTallTable(route: String, countSortable: Bool = true, disableID: String? = nil, omitID: String? = nil) -> MacScreen {
        var rows: [MacTableRow] = []
        for i in 1...40 {
            let id = "r\(i)"
            if id == omitID { continue }
            rows.append(MacTableRow(id: id, cells: ["Item \(i)", "\(i * 3)", "pcs"], destination: "/tall/\(id)", disabled: id == disableID))
        }
        let table = MacTable(columns: [MacTableColumn(id: "name", label: "Name", sort: "text"), MacTableColumn(id: "count", label: "Count", sort: countSortable ? "integer" : nil),
                MacTableColumn(id: "unit", label: "Unit", sort: nil), ], rows: rows, selection: MacListSelection(key: "picked", selected: ["r5"], maximum: 1))
        return MacScreen(route: route, title: "Tall", prompt: nil, text: nil, richText: nil, actions: nil, appMenu: nil, list: nil, table: table,
                         form: nil, tabs: nil, activeTab: nil, values: nil, notificationAreaMenu: nil, fileDropAction: nil, filePreview: nil, images: nil, attachments: nil, components: nil)
    }
    let tall1 = MacSession(instance: "tall-1", screen: makeTallTable(route: "/tall"), editor: nil)
    pane.show(tall1)
    pane.view.layoutSubtreeIfNeeded()
    expect(ctrl.order == .none && ctrl.selectedRowID == "r5", "navigating to new route resets order and adopts initial selection")
    expect(ctrl.scrollView.contentView.bounds.origin == .zero, "navigating to new route resets scroll to origin")
    ctrl.sortByColumn(id: "count")
    ctrl.sortByColumn(id: "count") // descending
    expect(ctrl.selectRow(id: "r20", userInitiated: true), "select r20")
    expect(window.makeFirstResponder(tv), "focus table view")
    ctrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 180))
    ctrl.scrollView.reflectScrolledClipView(ctrl.scrollView.contentView)
    let scrolledY = ctrl.scrollView.contentView.bounds.origin.y
    expect(scrolledY >= 150, "scrolled down before refresh")
    let tall2 = MacSession(instance: "tall-2", screen: makeTallTable(route: "/tall"), editor: nil)
    pane.show(tall2)
    expect(ctrl.order == MacTableOrder(column: "count", descending: true), "same-route refresh preserves sort order")
    expect(ctrl.selectedRowID == "r20" && tall2.values["picked"] == #"["r20"]"#, "same-route refresh preserves selected ID")
    expect(abs(ctrl.scrollView.contentView.bounds.origin.y - scrolledY) < 1.0, "same-route refresh preserves scroll position")
    expect(window.firstResponder === tv, "same-route refresh preserves keyboard focus")
    let tallDisabled = MacSession(instance: "tall-3", screen: makeTallTable(route: "/tall", disableID: "r20"), editor: nil)
    pane.show(tallDisabled)
    expect(ctrl.selectedRowID == nil && tv.selectedRow == -1 && tallDisabled.values["picked"] == "[]", "same-route refresh prunes newly disabled row")
    expect(ctrl.selectRow(id: "r21", userInitiated: true), "select r21")
    let tallRemoved = MacSession(instance: "tall-4", screen: makeTallTable(route: "/tall", omitID: "r21"), editor: nil)
    pane.show(tallRemoved)
    expect(ctrl.selectedRowID == nil && tv.selectedRow == -1 && tallRemoved.values["picked"] == "[]", "same-route refresh prunes removed row")
    let tallUnsortable = MacSession(instance: "tall-5", screen: makeTallTable(route: "/tall", countSortable: false), editor: nil)
    pane.show(tallUnsortable)
    expect(ctrl.order == .none, "losing sortability on active column falls back cleanly")
    ctrl.sortByColumn(id: "name")
    expect(ctrl.selectRow(id: "r1", userInitiated: true), "select r1 before route change")
    ctrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 120))
    ctrl.scrollView.reflectScrolledClipView(ctrl.scrollView.contentView)
    let otherRoute = MacSession(instance: "tall-6", screen: makeTallTable(route: "/other-tall"), editor: nil)
    pane.show(otherRoute)
    expect(ctrl.order == .none && ctrl.selectedRowID == "r5" && ctrl.scrollView.contentView.bounds.origin == .zero, "different route resets order, selection, and scroll")
    let emptyDefScreen = try decodeReply(loadTableFixture("empty_default_reply.json", in: dir)).screen!
    pane.show(MacSession(instance: "ed", screen: emptyDefScreen, editor: nil))
    expect(!ctrl.emptyLabel.isHidden && ctrl.emptyLabel.stringValue == "No rows.", "empty table shows default message")
    let emptyCustScreen = try decodeReply(loadTableFixture("empty_custom_reply.json", in: dir)).screen!
    pane.show(MacSession(instance: "ec", screen: emptyCustScreen, editor: nil))
    expect(!ctrl.emptyLabel.isHidden && ctrl.emptyLabel.stringValue == "No stock records.", "empty table shows custom message")
    let wideCols = (1...8).map { MacTableColumn(id: "c\($0)", label: "Column Header \($0)", sort: "text") }
    let wideRow = MacTableRow(id: "w1", cells: (1...8).map { "Wide cell value number \($0)" })
    let wideScreen = MacScreen(route: "/wide", title: "Wide", prompt: nil, text: nil, richText: nil, actions: nil, appMenu: nil, list: nil, table: MacTable(columns: wideCols, rows: [wideRow]), form: nil, tabs: nil,
                               activeTab: nil, values: nil, notificationAreaMenu: nil, fileDropAction: nil, filePreview: nil, images: nil, attachments: nil, components: nil)
    pane.show(MacSession(instance: "w1", screen: wideScreen, editor: nil))
    pane.view.layoutSubtreeIfNeeded()
    expect(tv.frame.width > ctrl.scrollView.contentView.bounds.width, "wide multi-column table overflows clip view width so horizontal scrolling activates")
}
func checkTableRendererWiring(in dir: URL) throws {
    let log = FileWireLog()
    let galleryJSON = try loadTableFixture("gallery_table_reply.json", in: dir)
    let galleryBase = (try JSONSerialization.jsonObject(with: Data(galleryJSON.utf8)) as! [String: Any])["screen"] as! [String: Any]
    let holdRefresh = DispatchSemaphore(value: 0)
    var refreshCount = 0
    var actionKinds: [String: String] = [:]
    func galleryTableScreen(tapeCount: Int) -> [String: Any] {
        var screen = galleryBase
        var table = screen["table"] as! [String: Any]
        var rows = table["rows"] as! [[String: Any]]
        rows[2]["cells"] = ["Tape", "\(tapeCount)", "rolls"]
        table["rows"] = rows
        screen["table"] = table
        return screen
    }
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as! String {
        case "hello":
            let caps = (input["hello"] as? [String: Any])?["capabilities"] as? [String: String]
            expect(caps?["table/v1"] == "available", "AppKit hello advertises table/v1 as available")
            return try reply(["connection": "tbl-conn"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/":
                let root: [String: Any] = ["route": "/", "title": "Gallery",
                    "actions": [["id": "sheet", "label": "Open Sheet", "icon": "info"]], "list": ["rows": [["id": "tbl", "title": "Sortable table", "destination": "/gallery/table"]]], ]
                return try reply(["instance": "root-1", "screen": root])
            case "/gallery/table":
                return try reply(["instance": "tbl-\(refreshCount)", "screen": galleryTableScreen(tapeCount: 4 + refreshCount)])
            case "/gallery/table/boxes":
                let form: [String: Any] = ["route": "/gallery/table/boxes", "title": "Boxes", "form": ["fields": [["key": "note", "label": "Stock note", "kind": "multiline", "value": ""]]], ]
                return try reply(["instance": "boxes-1", "screen": form])
            case "/sheet":
                return try reply(["instance": "sheet-1", "screen": ["route": "/sheet", "title": "Modal Sheet", "text": "Busy sheet"]])
            default:
                expect(false, "unexpected table route \(route)")
                return try reply()
            }
        case "action":
            let req = input["requestId"] as! String
            let action = input["action"] as! String
            actionKinds[req] = action
            if action == "refresh" {
                expect((input["values"] as? [String: String])?["item"] == #"["boxes"]"#, "screen action receives table selection under selection.key")
                expect(holdRefresh.wait(timeout: .now() + 5) == .success, "release refresh action")
                refreshCount += 1
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            let req = input["requestId"] as! String
            if actionKinds[req] == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Table Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        holdRefresh.signal()
        host.orderOut(nil)
        renderer.stop()
    }
    func toolbarItem(_ label: String) -> NSToolbarItem? {
        host.toolbar?.items.first { $0.label == label }
    }
    func clickToolbar(_ label: String) {
        let item = toolbarItem(label)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click toolbar \(label)")
    }
    func galleryList() -> MacTableView? {
        mediaViews(MacTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor && $0.numberOfRows == 1 }
    }
    awaitUI("root gallery list opens") { log.matching("open").count == 1 && !renderer.isBusy && galleryList() != nil }
    let listView = galleryList()!
    listView.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("gallery table opens in detail") { toolbarItem("Refresh counts") != nil }
    let dataTableView = mediaViews(MacDataTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let ctrl = dataTableView.delegate as! MacTableController
    expect(ctrl.displayedRows.map(\.id) == ["boxes", "labels", "tape"], "initial table order mounted")
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[1])
    expect(ctrl.displayedRows.map(\.id) == ["labels", "tape", "boxes"], "sorted count ascending")
    expect(ctrl.selectRow(id: "boxes", userInitiated: true), "select boxes row")
    expect(host.makeFirstResponder(dataTableView), "focus data table")
    clickToolbar("Refresh counts")
    awaitUI("refresh action reached backend") { log.matching("action").count == 1 }
    expect(dataTableView.canInteract?() == false, "busy action gates table interactions")
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[0])
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "busy state blocks sorting")
    expect(!ctrl.selectRow(id: "labels", userInitiated: true), "busy state blocks selection")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(log.matching("open").count == 2, "busy state blocks Return activation")
    holdRefresh.signal()
    awaitUI("refresh reloads table screen") {
        log.matching("open").filter { $0["route"] as? String == "/gallery/table" }.count == 2 && ctrl.table?.row(id: "tape")?.cells[1] == "5"
    }
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "refresh preserves local sort order")
    expect(ctrl.selectedRowID == "boxes", "refresh preserves selected row ID")
    expect(host.firstResponder === dataTableView, "refresh preserves keyboard focus on table")
    clickToolbar("Open Sheet")
    awaitUI("modal sheet attaches") { host.attachedSheet != nil }
    expect(dataTableView.canInteract?() == false, "modal sheet gates underlying table interactions")
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[0])
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "modal sheet blocks sorting")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(log.matching("open").filter { $0["route"] as? String == "/gallery/table/boxes" }.isEmpty, "modal sheet blocks row activation")
    host.endSheet(host.attachedSheet!)
    awaitUI("modal sheet dismissed") { host.attachedSheet == nil }
    expect(dataTableView.canInteract?() == true, "interaction resumes after sheet dismissal")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("Return opens row detail route") {
        log.matching("open").contains { $0["route"] as? String == "/gallery/table/boxes" }
    }
}
func checkRootTableKeepsDetailDraft(in dir: URL) throws {
    let log = FileWireLog()
    let galleryJSON = try loadTableFixture("gallery_table_reply.json", in: dir)
    let galleryBase = (try JSONSerialization.jsonObject(with: Data(galleryJSON.utf8)) as! [String: Any])["screen"] as! [String: Any]
    var refreshCount = 0
    func rootTableScreen() -> [String: Any] {
        var screen = galleryBase
        screen["route"] = "/gallery/table"
        var table = screen["table"] as! [String: Any]
        var rows = table["rows"] as! [[String: Any]]
        rows[2]["cells"] = ["Tape", "\(4 + refreshCount)", "rolls"]
        table["rows"] = rows
        screen["table"] = table
        return screen
    }
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/table" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "root-tbl"])
        case "open":
            let route = input["route"] as! String
            if route == "/gallery/table" { return try reply(["instance": "rt-\(refreshCount)", "screen": rootTableScreen()]) }
            let form: [String: Any] = ["route": route, "title": "Boxes", "form": ["fields": [["key": "note", "label": "Stock note", "kind": "multiline", "value": ""]],
                    "draft": ["key": "stock-note-boxes", "changed": "Draft kept"], ], ]
            return try reply(["instance": "detail-boxes", "screen": form])
        case "checkpoint":
            let values = input["values"] as! [String: String]
            return try reply(["revision": input["revision"]!, "editor": ["baseline": ["note": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false, ]])
        case "action":
            if input["action"] as? String == "refresh" {
                expect((input["values"] as? [String: String])?["item"] == #"["boxes"]"#, "content-column table action sends selected row ID")
                refreshCount += 1
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Root Table Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    awaitUI("root table mounts in content column") {
        mediaViews(MacDataTableView.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let dataTableView = mediaViews(MacDataTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let ctrl = dataTableView.delegate as! MacTableController
    expect(ctrl.selectRow(id: "boxes", userInitiated: true), "select boxes in root table")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("detail editor opens beside root table") {
        mediaViews(MacTextView.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let noteEditor = mediaViews(MacTextView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    noteEditor.string = "Keep this unsaved stock note"
    noteEditor.didChangeText()
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[1])
    expect(ctrl.displayedRows.map(\.id) == ["labels", "tape", "boxes"], "root table sorted while detail open")
    let refreshItem = host.toolbar!.items.first { $0.label == "Refresh counts" }!
    expect(NSApp.sendAction(refreshItem.action!, to: refreshItem.target, from: refreshItem), "click root refresh")
    awaitUI("root table refreshes") {
        log.matching("open").filter { $0["route"] as? String == "/gallery/table" }.count == 2 && ctrl.table?.row(id: "tape")?.cells[1] == "5"
    }
    expect(ctrl.order == MacTableOrder(column: "count", descending: false) && ctrl.selectedRowID == "boxes", "root table keeps sort and selection across refresh")
    expect(noteEditor.string == "Keep this unsaved stock note" && !noteEditor.isHiddenOrHasHiddenAncestor, "sorting and refreshing the table keeps the open detail editor and draft intact")
}
func checkTableDetailAndSheetBackPreservation(in dir: URL) throws {
    let log = FileWireLog()
    var actionKinds: [String: String] = [:]
    var actionValues: [String: [String: String]] = [:]
    func makeTallTableScreen(route: String, title: String, prefix: String, actionID: String, actionLabel: String, actionIcon: String?, primary: Bool) -> [String: Any] {
        var rows: [[String: Any]] = []
        for i in 1...40 {
            let id = "\(prefix)\(i)"
            rows.append(["id": id, "cells": ["Item \(i)", "\(i * 3)", "pcs"], "destination": "\(route)/item/\(id)", ])
        }
        var action: [String: Any] = ["id": actionID, "label": actionLabel]
        if let actionIcon { action["icon"] = actionIcon }
        if primary { action["primary"] = true }
        return ["route": route, "title": title, "actions": [action], "values": ["item": #"["\#(prefix)5"]"#], "table": ["columns": [["id": "name", "label": "Name", "sort": "text"],
                    ["id": "count", "label": "Count", "sort": "integer"], ["id": "unit", "label": "Unit"], ], "order": ["column": "name", "descending": false],
                "selection": ["key": "item", "selected": ["\(prefix)5"], "maximum": 1], "rows": rows, ], ]
    }
    var openSeq = 0
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "back-tbl"])
        case "open":
            openSeq += 1
            let route = input["route"] as! String
            switch route {
            case "/":
                let root: [String: Any] = ["route": "/", "title": "Gallery", "actions": [["id": "open-sheet", "label": "Open Table Sheet", "icon": "compose"]], "list": ["rows": [
                        ["id": "tall", "title": "Tall table", "destination": "/tall-table"], ["id": "other", "title": "Other screen", "destination": "/other"], ]], ]
                return try reply(["instance": "root-\(openSeq)", "screen": root])
            case "/tall-table":
                return try reply(["instance": "tall-\(openSeq)", "screen": makeTallTableScreen(route: "/tall-table", title: "Tall Table", prefix: "r", actionID: "check-detail", actionLabel: "Check Detail",
                                                  actionIcon: "info", primary: false), ])
            case "/tall-table/item/r20":
                let form: [String: Any] = ["route": route, "title": "Item r20", "form": ["fields": [["key": "note", "label": "Stock note", "kind": "multiline", "value": ""]]], ]
                return try reply(["instance": "detail-form-\(openSeq)", "screen": form])
            case "/other":
                return try reply(["instance": "other-\(openSeq)", "screen": ["route": "/other", "title": "Other", "text": "Plain text"]])
            case "/sheet/table":
                return try reply(["instance": "sheet-tbl-\(openSeq)", "screen": makeTallTableScreen(route: "/sheet/table", title: "Sheet Table", prefix: "s", actionID: "check-sheet", actionLabel: "Check Sheet",
                                                  actionIcon: nil, primary: true), ])
            case "/sheet/table/item/s20":
                let form: [String: Any] = ["route": route, "title": "Sheet Item s20", "form": ["fields": [["key": "note", "label": "Sheet note", "kind": "multiline", "value": ""]]], ]
                return try reply(["instance": "sheet-form-\(openSeq)", "screen": form])
            default:
                expect(false, "unexpected back-preservation route \(route)")
                return try reply()
            }
        case "action":
            let req = input["requestId"] as! String
            let action = input["action"] as! String
            actionKinds[req] = action
            if let values = input["values"] as? [String: String] { actionValues[action] = values }
            return try reply(["response": ["version": 1]])
        case "complete":
            let req = input["requestId"] as! String
            if actionKinds[req] == "open-sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet/table"]]]) }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Table Back Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    func toolbarItem(_ label: String) -> NSToolbarItem? {
        host.toolbar?.items.first { $0.label == label }
    }
    func clickToolbar(_ label: String) {
        let item = toolbarItem(label)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click toolbar \(label)")
    }
    func button(titled title: String, in view: NSView) -> NSButton? {
        mediaViews(NSButton.self, in: view).first { $0.title == title && !$0.isHiddenOrHasHiddenAncestor }
    }
    awaitUI("root list opens for back test") { log.matching("open").count == 1 && renderer.shouldTerminate() == .terminateNow }
    let listView = mediaViews(MacTableView.self, in: host.contentView!).first!
    listView.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("tall table opens in detail column") { toolbarItem("Check Detail") != nil && renderer.shouldTerminate() == .terminateNow }
    let detailTableView = mediaViews(MacDataTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let detailCtrl = detailTableView.delegate as! MacTableController
    expect(detailCtrl.order == MacTableOrder(column: "name", descending: false), "detail table initial sort order")
    expect(detailCtrl.selectedRowID == "r5", "detail table initial selection")
    detailCtrl.tableView(detailTableView, didClick: detailTableView.tableColumns[1])
    detailCtrl.tableView(detailTableView, didClick: detailTableView.tableColumns[1])
    expect(detailCtrl.order == MacTableOrder(column: "count", descending: true), "detail table sorted count descending")
    expect(detailCtrl.displayedRows.first?.id == "r40" && detailCtrl.displayedRows.last?.id == "r1", "detail table rows ordered count descending")
    expect(detailCtrl.selectRow(id: "r20", userInitiated: true), "select r20 in detail table")
    detailCtrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 180))
    detailCtrl.scrollView.reflectScrolledClipView(detailCtrl.scrollView.contentView)
    let detailScrolledY = detailCtrl.scrollView.contentView.bounds.origin.y
    expect(detailScrolledY >= 150, "detail table scrolled down before pushing row detail")
    detailTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("detail row form mounts over table") {
        detailTableView.isHiddenOrHasHiddenAncestor && mediaViews(MacTextView.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    expect(toolbarItem("Back") != nil, "detail toolbar shows Back on pushed form")
    renderer.goBack(nil)
    awaitUI("detail table reappears on Back") { !detailTableView.isHiddenOrHasHiddenAncestor && toolbarItem("Check Detail") != nil }
    expect(detailCtrl.order == MacTableOrder(column: "count", descending: true), "detail Back restores sort order")
    expect(detailCtrl.displayedRows.first?.id == "r40" && detailCtrl.displayedRows.last?.id == "r1", "detail Back restores sorted row order")
    expect(detailTableView.tableColumns[1].title == "↓ Count", "detail Back restores column sort indicator")
    expect(detailCtrl.selectedRowID == "r20", "detail Back restores selected row ID")
    expect(detailTableView.selectedRow == detailCtrl.displayedRows.firstIndex(where: { $0.id == "r20" }), "detail Back restores NSTableView selected row index")
    expect(abs(detailCtrl.scrollView.contentView.bounds.origin.y - detailScrolledY) < 1.0, "detail Back restores scroll position")
    clickToolbar("Check Detail")
    awaitUI("detail action after Back reaches backend and settles") {
        actionValues["check-detail"] != nil && log.matching("open").filter { $0["route"] as? String == "/tall-table" }.count == 2 && detailTableView.canInteract?() == true && renderer.shouldTerminate() == .terminateNow
    }
    expect(actionValues["check-detail"]?["item"] == #"["r20"]"#, "detail Back preserves values[selectionKey] for screen actions")
    listView.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("navigated away to /other") {
        log.matching("open").contains { $0["route"] as? String == "/other" } && detailTableView.isHiddenOrHasHiddenAncestor && renderer.shouldTerminate() == .terminateNow
    }
    listView.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("reopened fresh /tall-table") {
        log.matching("open").filter { $0["route"] as? String == "/tall-table" }.count == 3 && !detailTableView.isHiddenOrHasHiddenAncestor &&
            detailTableView.canInteract?() == true && renderer.shouldTerminate() == .terminateNow
    }
    expect(detailCtrl.order == MacTableOrder(column: "name", descending: false), "fresh detail table open resets sort order")
    expect(detailCtrl.selectedRowID == "r5", "fresh detail table open resets selection")
    expect(detailCtrl.scrollView.contentView.bounds.origin == .zero, "fresh detail table open resets scroll position")
    clickToolbar("Open Table Sheet")
    awaitUI("table sheet opens") {
        guard let sheetWin = host.attachedSheet, let content = sheetWin.contentView else { return false }
        return mediaViews(MacDataTableView.self, in: content).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let sheetWin = host.attachedSheet!
    let sheetContent = sheetWin.contentView!
    let sheetTableView = mediaViews(MacDataTableView.self, in: sheetContent).first { !$0.isHiddenOrHasHiddenAncestor }!
    let sheetCtrl = sheetTableView.delegate as! MacTableController
    expect(sheetCtrl.order == MacTableOrder(column: "name", descending: false), "sheet table initial sort order")
    expect(sheetCtrl.selectedRowID == "s5", "sheet table initial selection")
    sheetCtrl.tableView(sheetTableView, didClick: sheetTableView.tableColumns[1])
    sheetCtrl.tableView(sheetTableView, didClick: sheetTableView.tableColumns[1])
    expect(sheetCtrl.order == MacTableOrder(column: "count", descending: true), "sheet table sorted count descending")
    expect(sheetCtrl.selectRow(id: "s20", userInitiated: true), "select s20 in sheet table")
    sheetCtrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 180))
    sheetCtrl.scrollView.reflectScrolledClipView(sheetCtrl.scrollView.contentView)
    let sheetScrolledY = sheetCtrl.scrollView.contentView.bounds.origin.y
    expect(sheetScrolledY >= 150, "sheet table scrolled down before pushing row detail")
    sheetTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("sheet row form mounts over sheet table") {
        sheetTableView.isHiddenOrHasHiddenAncestor && mediaViews(MacTextView.self, in: sheetContent).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    expect(button(titled: "Back", in: sheetContent) != nil, "sheet shows Back button on pushed form")
    renderer.goBack(nil)
    awaitUI("sheet table reappears on Back") { !sheetTableView.isHiddenOrHasHiddenAncestor && button(titled: "Check Sheet", in: sheetContent) != nil }
    expect(sheetCtrl.order == MacTableOrder(column: "count", descending: true), "sheet Back restores sort order")
    expect(sheetCtrl.displayedRows.first?.id == "s40" && sheetCtrl.displayedRows.last?.id == "s1", "sheet Back restores sorted row order")
    expect(sheetTableView.tableColumns[1].title == "↓ Count", "sheet Back restores column sort indicator")
    expect(sheetCtrl.selectedRowID == "s20", "sheet Back restores selected row ID")
    expect(sheetTableView.selectedRow == sheetCtrl.displayedRows.firstIndex(where: { $0.id == "s20" }), "sheet Back restores NSTableView selected row index")
    expect(abs(sheetCtrl.scrollView.contentView.bounds.origin.y - sheetScrolledY) < 1.0, "sheet Back restores scroll position")
    let checkSheetBtn = button(titled: "Check Sheet", in: sheetContent)!
    checkSheetBtn.performClick(nil)
    awaitUI("sheet action after Back reaches backend and settles") {
        actionValues["check-sheet"] != nil && log.matching("open").filter { $0["route"] as? String == "/sheet/table" }.count == 2 && sheetTableView.canInteract?() == true && renderer.shouldTerminate() == .terminateNow
    }
    expect(actionValues["check-sheet"]?["item"] == #"["s20"]"#, "sheet Back preserves values[selectionKey] for screen actions")
    host.endSheet(sheetWin)
    awaitUI("sheet dismissed") { host.attachedSheet == nil }
    clickToolbar("Open Table Sheet")
    awaitUI("fresh table sheet reopens") {
        guard let nextSheet = host.attachedSheet, let nextContent = nextSheet.contentView else { return false }
        return mediaViews(MacDataTableView.self, in: nextContent).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let freshSheetTable = mediaViews(MacDataTableView.self, in: host.attachedSheet!.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let freshSheetCtrl = freshSheetTable.delegate as! MacTableController
    expect(freshSheetCtrl.order == MacTableOrder(column: "name", descending: false), "fresh sheet table open resets sort order")
    expect(freshSheetCtrl.selectedRowID == "s5", "fresh sheet table open resets selection")
    expect(freshSheetCtrl.scrollView.contentView.bounds.origin == .zero, "fresh sheet table open resets scroll position")
    host.endSheet(host.attachedSheet!)
    awaitUI("fresh sheet dismissed") { host.attachedSheet == nil }
}
func checkTables(in dir: URL) throws {
    try checkTableDecodingAndSorting(in: dir)
    try checkTableViewBehavior(in: dir)
    try checkTableRendererWiring(in: dir)
    try checkRootTableKeepsDetailDraft(in: dir)
    try checkTableDetailAndSheetBackPreservation(in: dir)
}
`
