package webview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

var testViewSlotDef = extension.Definition{
	Manifest: extension.Manifest{
		Name:         "example.viewslot/v1",
		API:          extension.APIVersion,
		Kind:         extension.ComponentKind,
		Capabilities: []string{"example.viewslot/v1"},
		WebView:      extension.WebView{Script: "slot.js"},
	},
	Assets: fstest.MapFS{
		extension.ManifestName: {Data: []byte(`{"name":"example.viewslot/v1","api":2,"kind":"component","capabilities":["example.viewslot/v1"],"webview":{"script":"slot.js"}}`)},
		"slot.js":              {Data: []byte(`// fixture`)},
	},
	ValidateComponent: func(extension.Component) error { return nil },
}

func init() {
	webassets.Register(testViewSlotDef)
}

func TestWebViewRendersComposableViewAndComponentSlot(t *testing.T) {
	app, err := nativeui.NewWithExtensions("/v", []extension.Definition{testViewSlotDef},
		nativeui.Route{
			Path: "/v",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				root := nativeui.ZStack(
					nativeui.VStack(10,
						nativeui.Box(
							nativeui.TextNode("42", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true}),
						).WithID("card").WithStyle(nativeui.ViewStyle{
							Background:  nativeui.Solid("#0B0D14"),
							Border:      &nativeui.BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 16},
							RotationDeg: 180,
						}).WithGestures(nativeui.ViewGestures{
							OnTap: &nativeui.ViewAction{Action: "inc", Values: map[string]string{"delta": "1"}},
						}),
						nativeui.SlotNode("embedded"),
					),
				).WithID("root").WithAnimation(nativeui.ViewAnimation{Kind: "pulse"})
				return nativeui.Screen{
					Title: "View Test",
					Theme: &nativeui.ScreenTheme{Appearance: "dark", Background: nativeui.Solid("#06070B"), FullBleed: true},
					Components: []extension.Component{
						{ID: "embedded", Name: "example.viewslot/v1", Payload: `{"ok":true}`},
					},
					View: &root,
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"inc": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(ActionPath, renderer.Actions())
	mux.Handle("/", renderer.UIHost())

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data-gfw-view=""`,
		`data-gfw-appearance="dark"`,
		`data-gfw-fullbleed="true"`,
		`rotate(180.00deg)`,
		`data-gfw-view-action="inc"`,
		`data-gfw-component="embedded"`,
		`gfw-anim-pulse`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected rendered HTML to contain %q", want)
		}
	}
	if strings.Count(body, `data-gfw-component="embedded"`) != 1 {
		t.Fatalf("expected slotted component to render exactly once, got %d", strings.Count(body, `data-gfw-component="embedded"`))
	}
}

func TestWebViewViewRuntimeDispatchJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	out, err := exec.Command(node, "--test", "view.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("node --test view.test.cjs failed: %v\n%s", err, out)
	}
}
