package webview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/middleware"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/chromedp/chromedp"
)

func TestGalleryWebViewMapHeadless(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	tile := tilePNG(t, 256)
	var unavailable atomic.Bool
	var requests atomic.Int32
	provider := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(tile)
	}))
	for _, test := range []struct {
		name       string
		configured bool
	}{
		{"default", false},
		{"configured", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
				t.Run(string(platform), func(t *testing.T) {
					unavailable.Store(false)
					app, err := gallery.New()
					if err != nil {
						t.Fatal(err)
					}
					var renderer *Renderer
					if test.configured {
						renderer, err = NewWithMapTiles(app, platform, fixtureTiles)
					} else {
						renderer, err = New(app, platform)
					}
					if err != nil {
						t.Fatal(err)
					}
					if test.configured {
						renderer.mapTiles.client.Transport = provider.Client().Transport
					}
					session := openWebViewBrowser(t, renderer, platform)
					check := func(actions ...chromedp.Action[chromedp.Void]) {
						t.Helper()
						if err := chromedp.Do(session.Context(), actions...); err != nil {
							t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
						}
					}
					navigate := func(path string) {
						t.Helper()
						if err := session.Navigate(path); err != nil {
							t.Fatal(err)
						}
					}
					poll := func(expression string) chromedp.Action[chromedp.Void] {
						return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(10*time.Second))
					}
					before := requests.Load()
					navigate("/")
					check(poll("document.querySelector('[data-gfw-instance]')"))
					if requests.Load() != before {
						t.Fatal("a screen without a map requested tiles")
					}
					navigate("/gallery/map")
					if !test.configured {
						check(poll("document.querySelector('[data-gfw-status]').textContent.includes('gofastr.maps/v1')"))
						if requests.Load() != before {
							t.Fatal("the default map screen requested tiles")
						}
						for _, request := range session.Requests() {
							if strings.Contains(request, mapTilePrefix) {
								t.Fatalf("the default screen requested %s", request)
							}
						}
						return
					}
					check(
						poll(`document.querySelectorAll('[data-gfw-map-pin]').length === 3 &&
							[...document.querySelectorAll('[data-gfw-map] img')].some(img => !img.hidden && img.naturalWidth === 256)`),
						poll(`document.querySelector('[data-gfw-map-attribution]').textContent.includes('Fixture tile authors')`),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-pin="hall"]`)),
						poll(`document.querySelector('[data-gfw-map-callout] strong').textContent === 'City Hall'`),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-open]`)),
						poll(`location.pathname === '/gallery/places/hall' && document.body.innerText.includes('Selected place: hall')`),
						poll(`!document.querySelector('[data-gfw-map]')`),
					)
					unavailable.Store(true)
					navigate("/gallery/map")
					check(
						poll(`document.querySelector('[data-gfw-map-status]')?.textContent === 'Map tiles could not load.'`),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-pin="hall"]`)),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-open]`)),
						poll(`location.pathname === '/gallery/places/hall'`),
					)
				})
			}
		})
	}
}

func openWebViewBrowser(t *testing.T, renderer *Renderer, platform mobileui.Platform) *browsersim.Session {
	t.Helper()
	t.Cleanup(func() { owner.SetExtractor(nil) })
	data, err := localapp.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })
	web := framework.NewApp(framework.WithDB(data.DB), framework.WithSecret(data.Secret),
		framework.WithSecurityHeaders(middleware.SecurityHeadersConfig{ContentSecurityPolicy: "default-src 'self'; img-src 'self' data:"}))
	web.Router().Post(ActionPath, renderer.Actions())
	renderer.MountMapTiles(web.Router())
	web.Mount(renderer.UIHost())
	host, err := mobilehost.New(web, mobilehost.Config{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	session, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: platform, Headless: true, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}
