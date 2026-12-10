package webview

import (
	"bytes"
	"encoding/json"
	"html"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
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
	// A valid tile followed by padding decodes, so only the byte limit rejects it.
	padded := append(append([]byte{}, tile...), make([]byte, maxTileBytes)...)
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
		case "/tiles/3/6/0.png":
			w.(http.Flusher).Flush()
			_, _ = w.Write(padded)
		case "/tiles/3/7/0.png":
			// Declare an oversized body, send a valid tile, then stall: only the
			// Content-Length check rejects the response before the client timeout.
			w.Header().Set("Content-Length", strconv.Itoa(len(padded)))
			_, _ = w.Write(tile)
			w.(http.Flusher).Flush()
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
	for _, path := range []string{"3/1/0", "3/2/0", "3/3/0", "3/4/0", "3/6/0"} {
		if got := request(http.MethodGet, path).Code; got != http.StatusBadGateway {
			t.Errorf("%s returned %d", path, got)
		}
	}
	if got := requests.Load(); got != 6 {
		t.Fatalf("provider received %d requests, want 6 including the unfollowed redirect", got)
	}
	started := time.Now()
	if w := request(http.MethodGet, "3/7/0"); w.Code != http.StatusBadGateway {
		t.Errorf("oversized Content-Length returned %d", w.Code)
	}
	if elapsed := time.Since(started); elapsed >= source.client.Timeout/2 {
		t.Errorf("oversized Content-Length took %v; the body was read instead of refused", elapsed)
	}
	source.client.Timeout = 100 * time.Millisecond
	if w := request(http.MethodGet, "3/5/0"); w.Code != http.StatusBadGateway {
		t.Errorf("timed-out source returned %d", w.Code)
	}
	if len(source.active) != 0 {
		t.Fatal("timed-out request retained its slot")
	}
}

func TestMapTileTemplateStaysOutOfThePage(t *testing.T) {
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := NewWithMapTiles(app, mobileui.IOS, fixtureTiles)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	renderer.MountMapTiles(routes)
	renderer.UIHost().Mount(routes)
	for _, partial := range []bool{false, true} {
		r := httptest.NewRequest(http.MethodGet, "http://localhost/gallery/map", nil)
		r.Header.Set("Accept", "text/html")
		if partial {
			r.Header.Set("Accept", "partial")
			r.Header.Set("X-Gofastr-Navigate", "1")
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		page := html.UnescapeString(w.Body.String())
		match := regexp.MustCompile(`data-gfw-config="([^"]+)"`).FindStringSubmatch(w.Body.String())
		if w.Code != http.StatusOK || len(match) != 2 {
			t.Fatalf("partial=%v: status %d, no client config", partial, w.Code)
		}
		var config struct {
			ComponentOptions map[string]map[string]any `json:"componentOptions"`
		}
		if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &config); err != nil {
			t.Fatal(err)
		}
		options := config.ComponentOptions[mapsComponent]
		if options["maxZoom"] != float64(fixtureTiles.MaxZoom) || options["attribution"] != fixtureTiles.Attribution {
			t.Fatalf("partial=%v: map options %v", partial, options)
		}
		for _, private := range []string{fixtureTiles.Tiles, "tiles.example", "/tiles/{z}", "/tiles/"} {
			if strings.Contains(page, private) {
				t.Errorf("partial=%v: the page contains the provider template part %q", partial, private)
			}
		}
	}
}
