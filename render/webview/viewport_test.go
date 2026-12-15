package webview_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

type viewportServer struct {
	server *httptest.Server
	mu     sync.Mutex
	seen   []nativeui.Viewport
}

func newViewportServer(t *testing.T) *viewportServer {
	t.Helper()
	fixture := &viewportServer{}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		fixture.mu.Lock()
		fixture.seen = append(fixture.seen, request.Viewport)
		fixture.mu.Unlock()
		layout := "One column"
		if request.Viewport.IsExpanded() {
			layout = "Two columns"
		}
		return nativeui.Screen{Title: "Viewport", Text: layout}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	fixture.server = httptest.NewServer(routes)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (fixture *viewportServer) get(t *testing.T, path, cookie string) string {
	t.Helper()
	request, err := http.NewRequest("GET", fixture.server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	if cookie != "" {
		request.AddCookie(&http.Cookie{Name: "gfw_viewport", Value: cookie})
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, response.StatusCode, body)
	}
	return string(body)
}

func (fixture *viewportServer) command(t *testing.T, command nativeui.Command) nativeui.Reply {
	t.Helper()
	command.Version = nativeui.ProtocolVersion
	encoded, _ := json.Marshal(command)
	request, err := http.NewRequest("POST", fixture.server.URL+webview.ActionPath, strings.NewReader(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GoFastr-Mobile-Protocol", "1")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var reply nativeui.Reply
	if err := json.NewDecoder(response.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestWebViewServerRenderUsesTheViewportCookie(t *testing.T) {
	fixture := newViewportServer(t)
	if page := fixture.get(t, "/", ""); !strings.Contains(page, "One column") {
		t.Fatal("a page without a viewport cookie is not laid out for the default size")
	}
	if page := fixture.get(t, "/", "1180x820x2xtablet"); !strings.Contains(page, "Two columns") {
		t.Fatal("the viewport cookie did not reach the server render")
	}
	fixture.mu.Lock()
	last := fixture.seen[len(fixture.seen)-1]
	fixture.mu.Unlock()
	if last.Width != 1180 || last.Height != 820 || last.Scale != 2 || last.DeviceClass != nativeui.DeviceClassTablet || last.Orientation != nativeui.OrientationLandscape {
		t.Fatalf("server render viewport = %+v", last)
	}
	for _, malformed := range []string{"1180x820", "wide", "1180x820x2xwatch", "99999x820x2xtablet", "1180x820x9xtablet", "-5x820x2xphone", "0x0x1xphone"} {
		if page := fixture.get(t, "/", malformed); !strings.Contains(page, "One column") {
			t.Fatalf("malformed cookie %q changed the layout", malformed)
		}
	}
}

func TestWebViewActionEndpointAcceptsViewportCommands(t *testing.T) {
	fixture := newViewportServer(t)
	hello := fixture.command(t, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityViewport: nativeui.SupportAvailable,
		},
		Viewport: &nativeui.Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: nativeui.DeviceClassPhone}}})
	if hello.Error != nil || hello.Contract == nil || hello.Contract.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable {
		t.Fatalf("hello: %+v", hello)
	}
	opened := fixture.command(t, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.Text != "One column" {
		t.Fatalf("open: %+v", opened)
	}
	if reply := fixture.command(t, nativeui.Command{Kind: "viewport", Connection: hello.Connection, Viewport: &nativeui.Viewport{Width: 1180, Height: 820, Scale: 3, DeviceClass: nativeui.DeviceClassTablet}}); reply.Error != nil {
		t.Fatalf("viewport: %+v", reply.Error)
	}
	refreshed := fixture.command(t, nativeui.Command{Kind: "viewport", Connection: hello.Connection, Instance: opened.Instance})
	if refreshed.Error != nil || refreshed.Screen == nil || refreshed.Screen.Text != "Two columns" {
		t.Fatalf("viewport refresh: %+v", refreshed)
	}
}

func TestWebViewServesTheViewportAdapter(t *testing.T) {
	fixture := newViewportServer(t)
	source := fixture.get(t, "/__gofastr/runtime/gfm-webview-viewport.js", "")
	if !strings.Contains(source, "__gofastr_viewport") || !strings.Contains(source, "gfw_viewport") || !strings.Contains(source, "orientationchange") {
		t.Fatal("the viewport adapter was not served by the host")
	}
	for _, forbidden := range []string{"innerHTML", "fetch(", "history.", "location."} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("the viewport adapter contains %q", forbidden)
		}
	}
	main := fixture.get(t, "/__gofastr/runtime/gfm-webview.js", "")
	if !strings.Contains(main, "viewport/v1") || !strings.Contains(main, "'viewport'") {
		t.Fatal("the renderer does not advertise or report viewport/v1")
	}
}
