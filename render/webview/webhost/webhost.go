// Package webhost serves a nativeui app through the WebView renderer inside an
// in-process mobilehost, with no listener. Use it to preview an app, and the
// WebView adapters of the extensions it selects, in the browsersim phone
// simulator or in tests:
//
//	host, _, err := webhost.Build(dataDir, app, mobileui.IOS, nativeui.RuntimeOptions{})
//	if err != nil { ... }
//	if err := host.Start(); err != nil { ... }
//	defer host.Stop(context.Background())
//	session, err := browsersim.Open(ctx, host, browsersim.Options{Platform: mobileui.IOS, Headless: true})
package webhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/DonaldMurillo/gofastr/core/middleware"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	screenweb "github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

// Options names the hosted app and its WebView permissions policy.
type Options struct {
	// Name is the app name GoFastr reports. Default: "App".
	Name string
	// PermissionsPolicy is the page's Permissions-Policy header. Default:
	// "geolocation=(), microphone=(), camera=()". Loosen it for extensions
	// whose WebView adapters use those features.
	PermissionsPolicy string
	// MapTiles enables same-origin raster tiles for an app using maps.Definition.
	MapTiles *screenweb.MapTiles
	// Origin is the scheme://host the page is loaded from. Default:
	// mobilehost.DefaultOrigin. A development server on a loopback address
	// sets its own, so same-origin checks agree with the browser.
	Origin string
}

// Build hosts app for platform in dataDir, which must be an absolute
// directory the caller owns. runtime.Drafts defaults to a file store under
// dataDir/drafts. Start the returned host before use and Stop it to close
// the installation data.
func Build(dataDir string, app *nativeui.App, platform mobileui.Platform, runtime nativeui.RuntimeOptions, options ...Options) (*mobilehost.Host, *screenweb.Renderer, error) {
	if app == nil {
		return nil, nil, errors.New("webhost: an app is required")
	}
	if !filepath.IsAbs(dataDir) {
		return nil, nil, errors.New("webhost: data directory must be absolute")
	}
	if err := platform.Validate(); err != nil {
		return nil, nil, err
	}
	option := Options{Name: "App", PermissionsPolicy: "geolocation=(), microphone=(), camera=()"}
	if len(options) > 0 {
		if options[0].Name != "" {
			option.Name = options[0].Name
		}
		if options[0].PermissionsPolicy != "" {
			option.PermissionsPolicy = options[0].PermissionsPolicy
		}
		option.MapTiles = options[0].MapTiles
		option.Origin = options[0].Origin
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, nil, err
	}
	if runtime.Drafts == nil {
		drafts, err := behavior.NewFileDraftStore(filepath.Join(dataDir, "drafts"))
		if err != nil {
			return nil, nil, err
		}
		runtime.Drafts = drafts
	}
	var renderer *screenweb.Renderer
	var err error
	if option.MapTiles == nil {
		renderer, err = screenweb.New(app, platform, runtime)
	} else {
		renderer, err = screenweb.NewWithMapTiles(app, platform, *option.MapTiles, runtime)
	}
	if err != nil {
		return nil, nil, err
	}
	data, err := localapp.Open(dataDir)
	if err != nil {
		return nil, nil, err
	}
	web := framework.NewApp(framework.WithDB(data.DB), framework.WithSecret(data.Secret),
		framework.WithConfig(framework.AppConfig{Name: option.Name, APIPrefix: "api"}),
		framework.WithSecurityHeaders(middleware.SecurityHeadersConfig{
			PermissionsPolicy:     option.PermissionsPolicy,
			ContentSecurityPolicy: "default-src 'self'; img-src 'self' data:; object-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'self'",
		}))
	web.OnStop(data.Close)
	web.Router().Post(screenweb.ActionPath, renderer.Actions())
	renderer.MountMapTiles(web.Router())
	web.Mount(renderer.UIHost())
	host, err := mobilehost.New(web, mobilehost.Config{Data: data, Origin: option.Origin})
	if err != nil {
		_ = web.Shutdown(context.Background())
		return nil, nil, err
	}
	return host, renderer, nil
}
