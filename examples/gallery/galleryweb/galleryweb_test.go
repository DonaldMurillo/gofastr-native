package galleryweb

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr/framework/owner"

	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/devtrace"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestBuildServesGalleryInProcess(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	if _, _, err := Build("relative", mobileui.IOS, nativeui.RuntimeOptions{}); err == nil {
		t.Fatal("relative data directory accepted")
	}
	recorder := devtrace.NewRecorder(0)
	host, renderer, err := Build(t.TempDir(), mobileui.Android, nativeui.RuntimeOptions{Observer: recorder.Observe})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Fatal(err)
		}
	}()
	response, err := host.Do(context.Background(), &mobilehost.Request{Method: http.MethodGet, URL: mobilehost.DefaultOrigin + "/", Header: http.Header{}})
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != http.StatusOK || !strings.Contains(string(response.Body), "data-gfw-screen") || !strings.Contains(string(response.Body), "Controls") {
		t.Fatalf("root page: %d %.400s", response.Status, response.Body)
	}
	if response.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("security headers missing")
	}
	if renderer.Runtime() == nil || len(renderer.Runtime().Inspect().Connections) != 0 {
		t.Fatal("renderer runtime unavailable or already connected before the page said hello")
	}
	response, err = host.Do(t.Context(), &mobilehost.Request{Method: http.MethodGet, URL: mobilehost.DefaultOrigin + "/gallery/slider"})
	if err != nil || response.Status != http.StatusOK ||
		!strings.Contains(string(response.Body), `name="gain"`) {
		t.Fatalf("slider GET: %+v, %v", response, err)
	}
	response, err = host.Do(t.Context(), &mobilehost.Request{Method: http.MethodPost, URL: mobilehost.DefaultOrigin + webview.ActionPath,
		Header: http.Header{"Content-Type": {"application/json"}, "Origin": {mobilehost.DefaultOrigin}},
		Body:   []byte(`{"route":"/gallery/slider","action":"save","values":{"gain":"9"}}`)})
	if err != nil || response.Status != http.StatusOK {
		t.Fatalf("slider POST: %+v, %v", response, err)
	}
	assertOrder := func(first, second string) {
		t.Helper()
		page, err := host.Do(t.Context(), &mobilehost.Request{Method: http.MethodGet, URL: mobilehost.DefaultOrigin + "/lists/reorder"})
		if err != nil {
			t.Fatal(err)
		}
		html := string(page.Body)
		firstRow := strings.Index(html, `data-gfw-row="`+first+`"`)
		secondRow := strings.Index(html, `data-gfw-row="`+second+`"`)
		if page.Status != http.StatusOK || !strings.Contains(html, `data-gfw-reorder="up"`) ||
			!strings.Contains(html, `data-gfw-reorder="down"`) || firstRow < 0 || secondRow <= firstRow {
			t.Fatalf("reorder GET: status %d, expected visible reorder controls and %q before %q", page.Status, first, second)
		}
	}
	assertOrder("plan", "pack")
	response, err = host.Do(t.Context(), &mobilehost.Request{Method: http.MethodPost, URL: mobilehost.DefaultOrigin + webview.ActionPath,
		Header: http.Header{"Content-Type": {"application/json"}, "Origin": {mobilehost.DefaultOrigin}},
		Body:   []byte(`{"route":"/lists/reorder","action":"move","values":{"row":"pack","moveBefore":"plan"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != http.StatusOK || !strings.Contains(string(response.Body), "Moved Pack supplies.") {
		t.Fatalf("reorder POST: %d %.400s", response.Status, response.Body)
	}
	assertOrder("pack", "plan")
}
