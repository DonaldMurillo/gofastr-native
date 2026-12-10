package webview

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr/core/router"
)

func TestMapTileConfiguration(t *testing.T) {
	valid := MapTiles{Tiles: "https://tiles.example/terrain/{z}/{x}/{y}.png", MaxZoom: 22, Attribution: "© Tile authors"}
	if _, err := newMapTileSource(valid); err != nil {
		t.Fatal(err)
	}
	for _, template := range []string{
		"http://tiles.example/{z}/{x}/{y}.png", "//tiles.example/{z}/{x}/{y}",
		"https://user@tiles.example/{z}/{x}/{y}", "https://tiles.example/{z}/{x}/{y}?token=value",
		"https://tiles.example/{z}/{x}/{y}#fragment", "https://tiles.example/{z}/{x}/{y}?",
		"https://{z}.tiles.example/{x}/{y}", "https://tiles.example/{z}/{x}{y}", "https://tiles.example/{z}/{x}/{y}/{x}",
		"https://tiles.example/{z}/{x}/{y}/{other}", "https://tiles.example/{z}/{x}/{y}\\test",
	} {
		invalid := valid
		invalid.Tiles = template
		if _, err := newMapTileSource(invalid); err == nil {
			t.Errorf("accepted tile template %s", template)
		}
	}
	for _, invalid := range []MapTiles{
		{Tiles: valid.Tiles, MaxZoom: 23, Attribution: valid.Attribution},
		{Tiles: valid.Tiles, MaxZoom: 0, Attribution: valid.Attribution},
		{Tiles: valid.Tiles, MaxZoom: 18, Attribution: "  "},
		{Tiles: valid.Tiles, MaxZoom: 18, Attribution: "Tile authors\nMore text"},
	} {
		if _, err := newMapTileSource(invalid); err == nil {
			t.Errorf("accepted tile config %+v", invalid)
		}
	}
}

func tilePNG(t *testing.T, size int) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, size, size))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

var fixtureTiles = MapTiles{
	Tiles: "https://tiles.example/tiles/{z}/{x}/{y}.png", MaxZoom: 3, Attribution: "© Fixture tile authors",
}

func TestMapTileEndpointChecksCoordinatesAndBoundsProviderResponses(t *testing.T) {
	tile, wrongSize := tilePNG(t, 256), tilePNG(t, 512)
	var requests atomic.Int32
	provider := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Accept") != "image/png" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.URL.RawQuery != "" || r.TLS == nil {
			t.Errorf("unexpected upstream request headers or query")
		}
		switch r.URL.Path {
		case "/tiles/3/1/0.png":
			_, _ = w.Write(wrongSize)
		case "/tiles/3/2/0.png":
			http.Redirect(w, r, "/tiles/3/0/0.png", http.StatusFound)
		case "/tiles/3/3/0.png":
			w.(http.Flusher).Flush()
			_, _ = io.Copy(w, strings.NewReader(strings.Repeat("a", maxTileBytes+1)))
		case "/tiles/3/4/0.png":
			_, _ = w.Write([]byte("broken PNG"))
		case "/tiles/3/5/0.png":
			<-r.Context().Done()
		default:
			_, _ = w.Write(tile)
		}
	}))
	source, err := newMapTileSource(fixtureTiles)
	if err != nil {
		t.Fatal(err)
	}
	source.client.Transport = provider.Client().Transport
	routes := router.New()
	(&Renderer{mapTiles: source}).MountMapTiles(routes)
	request := func(method, suffix string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, mapTilePrefix+suffix, nil)
		r.Header.Set("Cookie", "app=private")
		r.Header.Set("Authorization", "Bearer private")
		r.Header.Set("Referer", "https://app.example/private")
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"4/0/0", "3/8/0", "3/0/8", "0/1/0", "3/00/0", "3/-1/0", "3/%30/0", "3/0/0?source=other"} {
		if got := request(http.MethodGet, path).Code; got != http.StatusNotFound {
			t.Errorf("%s returned %d", path, got)
		}
	}
	if w := request(http.MethodHead, "3/0/0"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("HEAD returned %d", w.Code)
	}
	for range cap(source.active) {
		source.active <- struct{}{}
	}
	if w := request(http.MethodGet, "3/0/0"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("saturated source returned %d", w.Code)
	}
	for range cap(source.active) {
		<-source.active
	}
	if requests.Load() != 0 {
		t.Fatal("an invalid or saturated request reached the provider")
	}
	w := request(http.MethodGet, "3/0/0")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("tile status %d, headers %v", w.Code, w.Header())
	}
	if _, err := png.Decode(w.Body); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"3/1/0", "3/2/0", "3/3/0", "3/4/0"} {
		if got := request(http.MethodGet, path).Code; got != http.StatusBadGateway {
			t.Errorf("%s returned %d", path, got)
		}
	}
	if got := requests.Load(); got != 5 {
		t.Fatalf("provider received %d requests, want 5 including the unfollowed redirect", got)
	}
	source.client.Timeout = 100 * time.Millisecond
	if w := request(http.MethodGet, "3/5/0"); w.Code != http.StatusBadGateway {
		t.Errorf("timed-out source returned %d", w.Code)
	}
	if len(source.active) != 0 {
		t.Fatal("timed-out request retained its slot")
	}
}
