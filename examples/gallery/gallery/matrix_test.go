package gallery

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func matrixList(t *testing.T, s *session, route string) *nativeui.List {
	t.Helper()
	reply := s.send(nativeui.Command{Kind: "open", Route: route})
	if reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil || reply.Screen.Text != "" ||
		reply.Screen.List.Footer != MatrixFooter || reply.Screen.List.SearchKey != "q" {
		t.Fatalf("open %s: %+v, screen %+v", route, reply.Error, reply.Screen)
	}
	return reply.Screen.List
}

func TestMatrixNegotiatedSupport(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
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
	if !slices.Equal(headers, []string{"Renderer & Protocol", "Status Summary", "UI & Controls", "Files & Media", "Device Services"}) {
		t.Fatalf("sections: %v", headers)
	}
	renderer := list.Sections[0].Rows[0]
	if renderer.Title != "uikit" || renderer.Subtitle != "Protocol 1 · Negotiated" {
		t.Fatalf("renderer: %+v", renderer)
	}
	builtins := nativeui.BuiltinCapabilities()
	summary := list.Sections[1].Rows
	wantCounts := []string{"4 available", "1 fallback", "1 unavailable", fmt.Sprintf("%d not advertised", len(builtins)-len(caps))}
	if !slices.EqualFunc(summary, wantCounts, func(row nativeui.Row, want string) bool { return row.Title == want }) {
		t.Fatalf("counts: %+v", summary)
	}
	available := matrixList(t, s, summary[0].Destination).OrderedRows()
	if len(available) != 4 || slices.ContainsFunc(available, func(row nativeui.Row) bool { return row.Subtitle != "Available" }) {
		t.Fatalf("available filter: %+v", available)
	}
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
	if !slices.Equal(ids, builtins) {
		t.Fatalf("expected every built-in capability once, got %v", ids)
	}
	for query, want := range map[string]string{"sheets/v1": "Fallback", "Camera": "Unavailable", " PRIVACY ": "Not advertised"} {
		reply := s.send(nativeui.Command{Kind: "open-collection", Route: matrixPath, Values: map[string]string{"q": query}})
		if reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil {
			t.Fatalf("query %q: %+v", query, reply.Error)
		}
		if rows := reply.Screen.List.OrderedRows(); len(rows) != 1 || rows[0].Subtitle != want {
			t.Errorf("query %q: %+v", query, rows)
		}
	}
	empty := matrixList(t, s, matrixPath+"?q=no-such-feature")
	if len(empty.OrderedRows()) != 0 || empty.Empty == "" {
		t.Fatalf("empty state: %+v", empty)
	}
}

func TestMatrixWithoutSectionSupport(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for _, renderer := range []string{"uikit", "appkit", "android", "win32", "gpu", "gtk", "webview", "tui"} {
		t.Run(renderer, func(t *testing.T) {
			caps := map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			}
			for _, support := range []nativeui.Support{"", nativeui.SupportFallback, nativeui.SupportUnavailable} {
				if support != "" {
					caps[nativeui.CapabilitySectionedList] = support
				}
				list := matrixList(t, connect(t, app, renderer, caps), matrixPath)
				if len(list.Sections) != 0 || len(list.Rows) < len(nativeui.BuiltinCapabilities()) || list.Rows[0].Title != renderer {
					t.Fatalf("support %q: %+v", support, list)
				}
			}
		})
	}
}

func TestLegacyMatrixAndTextReport(t *testing.T) {
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	screen, err := app.Render(t.Context(), matrixPath, nil)
	if err != nil || screen.List == nil || screen.List.Footer != MatrixFooter || screen.Text != "" || len(screen.Requires) != 0 {
		t.Fatalf("legacy screen: %+v, %v", screen, err)
	}
	rows := screen.List.OrderedRows()
	if len(rows) != len(nativeui.BuiltinCapabilities())+2 || rows[0].Subtitle != LegacyRenderPath || rows[1].Title != fmt.Sprintf("%d unknown", len(rows)-2) {
		t.Fatalf("legacy summary: %+v", rows)
	}
	for _, row := range rows[2:] {
		if row.Subtitle != "Unknown" {
			t.Fatalf("legacy render guessed support: %+v", row)
		}
	}
	legacy := Matrix(t.Context())
	if !strings.HasPrefix(legacy, "Renderer: "+LegacyRenderPath+"\n\n") || !strings.Contains(legacy, "privacy/v1: "+LegacyRenderPath) || !strings.HasSuffix(legacy, MatrixFooter) {
		t.Fatalf("legacy report: %s", legacy)
	}
	report, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Report", Text: Matrix(ctx)}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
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
