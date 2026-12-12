package webview_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

func newCollectionsFixture(t *testing.T, platform mobileui.Platform) *fixture {
	t.Helper()
	f := &fixture{}
	record := func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		f.last, f.calls = req, f.calls+1
		return nativeui.Result{Announcement: "Updated"}, nil
	}
	app, err := nativeui.New("/table",
		nativeui.Route{Path: "/table", Actions: map[string]nativeui.Handle{"save": record}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Stock <script>alert(1)</script>",
				Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true}},
				Table: &nativeui.Table{
					Columns: []nativeui.TableColumn{
						{ID: "name", Label: "Item <b>", Sort: nativeui.TableSortText},
						{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
						{ID: "unit", Label: "Unit <i>"},
					},
					Order: nativeui.TableOrder{Column: "count", Descending: true},
					Rows: []nativeui.TableRow{
						{ID: "boxes", Cells: []string{"Boxes <script>", "10", "packs"}, Destination: "/detail/boxes"},
						{ID: "tape", Cells: []string{"Tape", "2", "rolls"}, Destination: "/detail/tape"},
						{ID: "locked", Cells: []string{"Locked", "5", "units"}, Destination: "/detail/locked", Disabled: true},
					},
					Selection: &nativeui.Selection{Key: "stock", Selected: []string{"tape"}},
				},
			}, nil
		}},
		nativeui.Route{Path: "/table-empty", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Empty stock",
				Table: &nativeui.Table{
					Columns: []nativeui.TableColumn{{ID: "name", Label: "Item", Sort: nativeui.TableSortText}},
					Empty:   "Nothing in <stock>",
				},
			}, nil
		}},
		nativeui.Route{Path: "/grid", Actions: map[string]nativeui.Handle{"pick": record}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Tiles",
				Actions: []nativeui.Action{{ID: "pick", Label: "Apply", Commit: true}},
				List: &nativeui.List{
					Header:    "Media <grid>",
					Grid:      &nativeui.GridLayout{Columns: 4},
					Selection: &nativeui.Selection{Key: "tiles", Maximum: 2, Selected: []string{"first"}},
					Rows: []nativeui.Row{
						{ID: "first", Title: "Alpha <img src=x>", Subtitle: "Sub <b>1</b>", Metadata: "Badge <1>", Icon: nativeui.IconPhoto, Destination: "/detail/first"},
						{ID: "second", Title: "Beta", Subtitle: "Sub 2", Destination: "/detail/second"},
						{ID: "locked", Title: "Locked tile", Subtitle: "Disabled", Destination: "/detail/locked", Disabled: true},
					},
				},
			}, nil
		}},
		nativeui.Route{Path: "/sections", Actions: map[string]nativeui.Handle{"bulk": record, "done": record}, Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Tasks",
				Values:  req.Values,
				Actions: []nativeui.Action{{ID: "bulk", Label: "Archive", Commit: true}},
				List: &nativeui.List{
					Header:    "Board",
					SearchKey: "q",
					Paging:    &nativeui.Paging{Key: "page", Next: "2", Label: "Load more tasks"},
					Selection: &nativeui.Selection{Key: "selected", Maximum: 2, Selected: []string{"b"}},
					Sections: []nativeui.ListSection{
						{ID: "primary", Header: "To do <urgent>", Rows: []nativeui.Row{
							{ID: "a", Title: "Task <script>a</script>", Destination: "/detail/a", TrailingActions: []nativeui.RowAction{{ID: "done", Label: "Mark done"}}},
						}},
						{ID: "empty", Header: "Should not render"},
						{ID: "secondary", Header: "Done", Rows: []nativeui.Row{
							{ID: "b", Title: "Task b", Destination: "/detail/b"},
							{ID: "c", Title: "Task c", Destination: "/detail/c", Disabled: true},
						}},
					},
				},
			}, nil
		}},
		nativeui.Route{Path: "/sections-empty", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Empty sections",
				List: &nativeui.List{
					Empty:    "All sections empty <ok>",
					Sections: []nativeui.ListSection{{ID: "one", Header: "First"}, {ID: "two", Header: "Second"}},
				},
			}, nil
		}},
		nativeui.Route{Path: "/reorder", Actions: map[string]nativeui.Handle{"move": record}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:    "Steps",
				Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}},
				List: &nativeui.List{
					ReorderAction: "move",
					Rows: []nativeui.Row{
						{ID: "plan", Title: "Plan <1>", Destination: "/detail/plan"},
						{ID: "pack", Title: "Pack", Destination: "/detail/pack"},
						{ID: "meet", Title: "Meet", Destination: "/detail/meet"},
						{ID: "archived", Title: "Archived", Disabled: true},
					},
				},
			}, nil
		}},
		nativeui.Route{Path: "/detail/{id}", Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail " + req.Params["id"], Text: "Item detail"}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.renderer, err = webview.New(app, platform)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, f.renderer.Actions())
	f.renderer.UIHost().Mount(routes)
	f.server = httptest.NewServer(routes)
	t.Cleanup(f.server.Close)
	return f
}

func TestWebViewTableMarkupEscapingAndSelectionBoundary(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.IOS)
	status, _, body := f.request(t, "GET", "/table", "", "partial", "")
	if status != http.StatusOK {
		t.Fatalf("GET /table: %d %s", status, body)
	}
	for _, want := range []string{
		`<table`, `<thead>`, `<tbody>`, `<th`, `scope="col"`,
		`data-gfw-table-col="name"`, `aria-sort="none"`, `data-gfw-table-sort="name"`,
		`data-gfw-table-col="count"`, `aria-sort="descending"`, `data-gfw-table-sort="count"`,
		`data-gfw-table-col="unit"`, `Unit &lt;i&gt;`,
		`Item &lt;b&gt;`, `Boxes &lt;script&gt;`,
		`data-gfw-table-row="boxes"`, `data-gfw-table-open="boxes"`, `href="/detail/boxes"`,
		`data-gfw-table-row="tape"`, `aria-selected="true"`, `data-gfw-table-select="tape"`,
		`data-gfw-table-row="locked"`, `aria-disabled="true"`, `data-gfw-disabled="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("table markup missing %q", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)") || strings.Contains(body, "Boxes <script>") || strings.Contains(body, `data-gfw-table-sort="unit"`) || strings.Contains(body, `href="/detail/locked"`) {
		t.Fatalf("table markup leaked unescaped text, made non-sortable column sortable, or linked disabled row")
	}
	if strings.Index(body, `data-gfw-table-row="boxes"`) > strings.Index(body, `data-gfw-table-row="locked"`) ||
		strings.Index(body, `data-gfw-table-row="locked"`) > strings.Index(body, `data-gfw-table-row="tape"`) {
		t.Fatalf("table rows did not follow initial descending count order (boxes=10, locked=5, tape=2)")
	}
	// Empty table renders escaped empty message alongside headers.
	status, _, emptyBody := f.request(t, "GET", "/table-empty", "", "partial", "")
	if status != http.StatusOK || !strings.Contains(emptyBody, `data-gfw-table-empty`) || !strings.Contains(emptyBody, `Nothing in &lt;stock&gt;`) || strings.Contains(emptyBody, "Nothing in <stock>") {
		t.Fatalf("GET /table-empty: %d %s", status, emptyBody)
	}
	// Form-urlencoded single-row selection submission.
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/table"}, "action": {"save"}}.Encode()
	status, _, resp := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", url.Values{"_gfw_selection": {"boxes"}}.Encode())
	if status != http.StatusOK || f.calls != 1 || f.last.Values["stock"] != `["boxes"]` {
		t.Fatalf("table form selection: %d %s %+v", status, resp, f.last)
	}
	// Disabled row selection rejected.
	status, _, resp = f.request(t, "POST", webview.ActionPath, "application/json", "application/json",
		`{"route":"/table","action":"save","values":{"stock":"[\"locked\"]"}}`)
	if status != http.StatusUnprocessableEntity || f.calls != 1 {
		t.Fatalf("disabled table row admitted: %d %s", status, resp)
	}
}

func TestWebViewGridMarkupEscapingAndSelection(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.Android)
	status, _, body := f.request(t, "GET", "/grid", "", "partial", "")
	if status != http.StatusOK {
		t.Fatalf("GET /grid: %d %s", status, body)
	}
	for _, want := range []string{
		`role="grid"`, `data-gfw-grid`, `data-gfw-grid-columns="4"`, `--gfw-grid-columns: 4`,
		`role="row"`, `role="gridcell"`, `data-gfw-grid-tile="first"`, `aria-selected="true"`,
		`data-gfw-grid-tile="second"`, `aria-selected="false"`,
		`data-gfw-grid-tile="locked"`, `aria-disabled="true"`, `data-gfw-disabled="true"`,
		`Media &lt;grid&gt;`, `Alpha &lt;img src=x&gt;`, `Sub &lt;b&gt;1&lt;/b&gt;`, `Badge &lt;1&gt;`,
		`data-gfw-file-icon="photo"`, `href="/detail/first"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("grid markup missing %q", want)
		}
	}
	if strings.Contains(body, "<img src=x>") || strings.Contains(body, "<b>1</b>") || strings.Contains(body, `href="/detail/locked"`) {
		t.Fatalf("grid markup leaked unescaped HTML or linked disabled tile")
	}
	// Selection cap (maximum 2) enforced on submit.
	status, _, resp := f.request(t, "POST", webview.ActionPath, "application/json", "application/json",
		`{"route":"/grid","action":"pick","values":{"tiles":"[\"first\",\"second\"]"}}`)
	if status != http.StatusOK || f.calls != 1 || f.last.Values["tiles"] != `["first","second"]` {
		t.Fatalf("valid grid selection: %d %s", status, resp)
	}
	status, _, resp = f.request(t, "POST", webview.ActionPath, "application/json", "application/json",
		`{"route":"/grid","action":"pick","values":{"tiles":"[\"locked\"]"}}`)
	if status != http.StatusUnprocessableEntity || f.calls != 1 {
		t.Fatalf("disabled grid tile admitted: %d %s", status, resp)
	}
}

func TestWebViewSectionedListOmitsEmptySectionsAndEscapes(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.IOS)
	status, _, body := f.request(t, "GET", "/sections?q=task&page=1", "", "partial", "")
	if status != http.StatusOK {
		t.Fatalf("GET /sections: %d %s", status, body)
	}
	for _, want := range []string{
		`data-gfw-section="primary"`, `role="heading"`, `aria-level="3"`, `To do &lt;urgent&gt;`,
		`Task &lt;script&gt;a&lt;/script&gt;`, `data-gfw-row-action="done"`,
		`data-gfw-section="secondary"`, `>Done</h3>`,
		`data-gfw-select="b"`, `data-gfw-row="c"`, `data-gfw-disabled="true"`,
		`data-gfw-search`, `data-gfw-load-more`, `page=2`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("sectioned list missing %q", want)
		}
	}
	_, content, hasContent := strings.Cut(body, `data-gfw-collection-content=""`)
	if !hasContent {
		t.Fatalf("sectioned list missing collection content container")
	}
	if strings.Contains(body, `data-gfw-section="empty"`) || strings.Contains(content, "Should not render") || strings.Contains(body, "<script>a</script>") {
		t.Fatalf("sectioned list rendered empty section or unescaped HTML")
	}
	if strings.Index(body, `data-gfw-section="primary"`) > strings.Index(body, `data-gfw-section="secondary"`) {
		t.Fatalf("sections did not stay in declared order")
	}
	// All-empty sections renders empty message.
	status, _, emptyBody := f.request(t, "GET", "/sections-empty", "", "partial", "")
	if status != http.StatusOK || !strings.Contains(emptyBody, `All sections empty &lt;ok&gt;`) || strings.Contains(emptyBody, `data-gfw-section=`) {
		t.Fatalf("GET /sections-empty: %d %s", status, emptyBody)
	}
}

func TestWebViewListReorderControlsBoundariesAndPayloads(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.IOS)
	status, _, body := f.request(t, "GET", "/reorder", "", "partial", "")
	if status != http.StatusOK {
		t.Fatalf("GET /reorder: %d %s", status, body)
	}
	for _, want := range []string{
		`Reorder Plan &lt;1&gt;`,
		`data-gfw-reorder="up"`, `data-gfw-reorder="down"`,
		`data-gfw-move-after="pack"`, `data-gfw-move-before="plan"`,
		`data-gfw-move-after="meet"`, `data-gfw-move-before="pack"`,
		`Move up`, `Move down`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("reorder list missing %q", want)
		}
	}
	// Disabled row "archived" has no reorder controls, and "meet" has Move down disabled (no moveAfter=archived).
	if strings.Contains(body, `data-gfw-row-id="archived"`) || strings.Contains(body, `moveAfter=archived`) || strings.Contains(body, `data-gfw-move-after="archived"`) {
		t.Fatalf("reorder list exposed moves for or across disabled row")
	}
	// Form-urlencoded Move up submits exact row + moveBefore.
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/reorder"}, "action": {"move"}, "row": {"pack"}, "moveBefore": {"plan"}}.Encode()
	status, _, resp := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", "")
	if status != http.StatusOK || f.calls != 1 || f.last.Values["row"] != "pack" || f.last.Values["moveBefore"] != "plan" || f.last.Values["moveAfter"] != "" {
		t.Fatalf("form move up: %d %s %+v", status, resp, f.last)
	}
	// Form-urlencoded Move down submits exact row + moveAfter.
	endpoint = webview.ActionPath + "?" + url.Values{"route": {"/reorder"}, "action": {"move"}, "row": {"pack"}, "moveAfter": {"meet"}}.Encode()
	status, _, resp = f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", "")
	if status != http.StatusOK || f.calls != 2 || f.last.Values["row"] != "pack" || f.last.Values["moveAfter"] != "meet" || f.last.Values["moveBefore"] != "" {
		t.Fatalf("form move down: %d %s %+v", status, resp, f.last)
	}
	// Invalid move across disabled row refused with conflict.
	status, _, resp = f.request(t, "POST", webview.ActionPath, "application/json", "application/json",
		`{"route":"/reorder","action":"move","values":{"row":"meet","moveAfter":"archived"}}`)
	if status != http.StatusConflict || f.calls != 2 {
		t.Fatalf("move across disabled row admitted: %d %s", status, resp)
	}
}

func TestWebViewCapabilityAdmissionAndGalleryCollectionsRoutes(t *testing.T) {
	galleryApp, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(galleryApp, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)

	postProtocol := func(cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		payload, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, server.URL+webview.ActionPath, strings.NewReader(string(payload)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-GoFastr-Mobile-Protocol", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var reply nativeui.Reply
		if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}

	hello := postProtocol(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
			nativeui.CapabilityEditor:        nativeui.SupportAvailable,
			nativeui.CapabilityTable:         nativeui.SupportAvailable,
			nativeui.CapabilityGrid:          nativeui.SupportAvailable,
			nativeui.CapabilitySectionedList: nativeui.SupportAvailable,
			nativeui.CapabilityListReorder:   nativeui.SupportAvailable,
		},
	}})
	if hello.Error != nil || hello.Contract == nil {
		t.Fatalf("webview hello failed: %+v", hello)
	}
	for _, cap := range []nativeui.Capability{
		nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder,
	} {
		if hello.Contract.Capabilities[cap] != nativeui.SupportAvailable {
			t.Errorf("webview contract did not admit %s: %+v", cap, hello.Contract.Capabilities)
		}
	}

	// Open all four Gallery collection routes through the negotiated webview runtime.
	tableOpen := postProtocol(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/gallery/table"})
	if tableOpen.Error != nil || tableOpen.Screen == nil || tableOpen.Screen.Table == nil {
		t.Fatalf("open /gallery/table: %+v", tableOpen)
	}
	gridOpen := postProtocol(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/lists/grid"})
	if gridOpen.Error != nil || gridOpen.Screen == nil || gridOpen.Screen.List == nil || gridOpen.Screen.List.Grid == nil {
		t.Fatalf("open /lists/grid: %+v", gridOpen)
	}
	sectionsOpen := postProtocol(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/lists/sections"})
	if sectionsOpen.Error != nil || sectionsOpen.Screen == nil || sectionsOpen.Screen.List == nil || len(sectionsOpen.Screen.List.Sections) == 0 {
		t.Fatalf("open /lists/sections: %+v", sectionsOpen)
	}
	reorderOpen := postProtocol(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/lists/reorder"})
	if reorderOpen.Error != nil || reorderOpen.Screen == nil || reorderOpen.Screen.List == nil || reorderOpen.Screen.List.ReorderAction != "move" {
		t.Fatalf("open /lists/reorder: %+v", reorderOpen)
	}
	moveAction := postProtocol(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: reorderOpen.Instance, RequestID: "move-1", Action: "move", Values: map[string]string{"row": "pack", "moveBefore": "plan"}})
	if moveAction.Error != nil {
		t.Fatalf("reorder action on webview: %+v", moveAction)
	}
	moveDone := postProtocol(nativeui.Command{Kind: "complete", Connection: hello.Connection, Instance: reorderOpen.Instance, RequestID: "move-1"})
	if moveDone.Error != nil || moveDone.Response == nil || moveDone.Response.Announcement == "" {
		t.Fatalf("reorder complete on webview: %+v", moveDone)
	}

	// Verify SSR HTTP GET for the Gallery collection routes returns 200 OK.
	for route, marker := range map[string]string{
		"/gallery/table":  `data-gfw-table`,
		"/lists/sections": `data-gfw-section="todo"`,
		"/lists/reorder":  `data-gfw-reorder="up"`,
		"/lists/grid":     `data-gfw-list`,
	} {
		req, _ := http.NewRequest(http.MethodGet, server.URL+route, nil)
		req.Header.Set("X-Gofastr-Navigate", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rerr := res.Body.Read(buf)
			if n > 0 {
				sb.Write(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(sb.String(), marker) {
			t.Errorf("SSR GET %s: status=%d, missing %q", route, res.StatusCode, marker)
		}
	}
}
