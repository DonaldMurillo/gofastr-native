package webview

import (
	"bytes"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

const mapTilePrefix = "/_mobile/map-tiles/"
const maxTileBytes = 512 << 10
const mapsComponent = "gofastr.maps/v1"

// MapTiles opts a WebView renderer into a credential-free HTTPS XYZ provider.
// Tiles must contain one {z}, {x} and {y} as path segments, optionally with
// a .png suffix on the last token. The provider must serve 256 × 256 PNGs.
type MapTiles struct {
	Tiles       string `json:"tiles"`
	MaxZoom     int    `json:"maxZoom"`
	Attribution string `json:"attribution"`
}

type mapTileSource struct {
	template    string
	MaxZoom     int    `json:"maxZoom"`
	Attribution string `json:"attribution"`
	client      *http.Client
	active      chan struct{}
}

// NewWithMapTiles selects the map adapter for an app that registers
// maps.Definition. Mount the tile endpoint with Renderer.MountMapTiles.
func NewWithMapTiles(screens *nativeui.App, platform mobileui.Platform, tiles MapTiles, options ...nativeui.RuntimeOptions) (*Renderer, error) {
	if screens == nil {
		return nil, errors.New("webview: screens are required")
	}
	for _, definition := range screens.Extensions() {
		if definition.Manifest.Name == mapsComponent && definition.Manifest.HasWebView() {
			source, err := newMapTileSource(tiles)
			if err != nil {
				return nil, err
			}
			return newRenderer(screens, platform, source, options...)
		}
	}
	return nil, errors.New("webview: map tiles require maps.Definition")
}

func newMapTileSource(config MapTiles) (*mapTileSource, error) {
	if config.MaxZoom < 1 || config.MaxZoom > 22 {
		return nil, errors.New("webview: map maxZoom must be between 1 and 22")
	}
	if !uitext.Plain(config.Attribution, 256) || strings.TrimSpace(config.Attribution) == "" {
		return nil, errors.New("webview: map tiles require visible attribution")
	}
	sample := strings.NewReplacer("{z}", "0", "{x}", "0", "{y}", "0").Replace(config.Tiles)
	target, err := url.Parse(sample)
	if err != nil || !uitext.Plain(config.Tiles, 4096) || strings.ContainsAny(sample, " \\?#{}") ||
		!strings.HasPrefix(config.Tiles, "https://") || target.Hostname() == "" || target.User != nil {
		return nil, errors.New("webview: map tiles require an absolute HTTPS URL without credentials, query or fragment")
	}
	_, path, _ := strings.Cut(strings.TrimPrefix(config.Tiles, "https://"), "/")
	segments := strings.Split(path, "/")
	tokens := make(map[string]bool, 3)
	for index, segment := range segments {
		if index == len(segments)-1 {
			segment = strings.TrimSuffix(segment, ".png")
		}
		if segment == "{z}" || segment == "{x}" || segment == "{y}" {
			tokens[segment] = true
		}
	}
	for _, token := range []string{"{z}", "{x}", "{y}"} {
		if !tokens[token] || strings.Count(config.Tiles, token) != 1 {
			return nil, errors.New("webview: map tiles require one {z}, {x} and {y} in the XYZ path")
		}
	}
	return &mapTileSource{
		template: config.Tiles, MaxZoom: config.MaxZoom, Attribution: config.Attribution,
		active: make(chan struct{}, 8),
		client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

// MountMapTiles mounts the same-origin tile endpoint when maps are configured.
// Use the same router as Actions and UIHost.
func (renderer *Renderer) MountMapTiles(routes *router.Router) {
	if renderer.mapTiles != nil {
		routes.Get(mapTilePrefix+"{z}/{x}/{y}", renderer.mapTiles)
	}
}

func (source *mapTileSource) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	if request.Method != http.MethodGet {
		writer.Header().Set("Allow", "GET")
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	z, x, y := request.PathValue("z"), request.PathValue("x"), request.PathValue("y")
	zoom, zoomOK := tileNumber(z, source.MaxZoom)
	limit := (1 << zoom) - 1
	_, xOK := tileNumber(x, limit)
	_, yOK := tileNumber(y, limit)
	if !zoomOK || !xOK || !yOK || request.URL.EscapedPath() != mapTilePrefix+z+"/"+x+"/"+y || request.URL.RawQuery != "" || request.URL.ForceQuery {
		http.NotFound(writer, request)
		return
	}
	select {
	case source.active <- struct{}{}:
		defer func() { <-source.active }()
	default:
		http.Error(writer, "Map tiles are busy", http.StatusServiceUnavailable)
		return
	}
	target := strings.NewReplacer("{z}", z, "{x}", x, "{y}", y).Replace(source.template)
	upstream, err := http.NewRequestWithContext(request.Context(), http.MethodGet, target, nil)
	if err != nil {
		http.Error(writer, "Map tile unavailable", http.StatusBadGateway)
		return
	}
	data, err := source.tile(upstream)
	if err != nil {
		http.Error(writer, "Map tile unavailable", http.StatusBadGateway)
		return
	}
	writer.Header().Set("Content-Type", "image/png")
	_, _ = writer.Write(data)
}

func tileNumber(token string, maximum int) (int, bool) {
	value, err := strconv.ParseUint(token, 10, 32)
	if err != nil || value > uint64(maximum) || strconv.FormatUint(value, 10) != token {
		return 0, false
	}
	return int(value), true
}

func (source *mapTileSource) tile(request *http.Request) ([]byte, error) {
	request.Header.Set("Accept", "image/png")
	response, err := source.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength > maxTileBytes {
		return nil, errors.New("invalid tile response")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxTileBytes+1))
	if err != nil || len(data) > maxTileBytes {
		return nil, errors.New("invalid tile size")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != 256 || config.Height != 256 {
		return nil, errors.New("invalid tile dimensions")
	}
	tile, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// Publish a static PNG with its original dimensions and no provider metadata.
	var clean bytes.Buffer
	err = png.Encode(&clean, tile)
	return clean.Bytes(), err
}
