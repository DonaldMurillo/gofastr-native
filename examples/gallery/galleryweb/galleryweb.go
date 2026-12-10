// Package galleryweb serves the component gallery through the WebView
// renderer inside an in-process mobilehost. It opens no listener.
package galleryweb

import (
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	screenweb "github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/webhost"
)

// Build composes the gallery for platform in dataDir, which must be an
// absolute directory the caller owns. options.Drafts defaults to a file
// store under dataDir/drafts; options.Observer is passed through. Start the
// returned host before use and Stop it to close the installation data.
func Build(dataDir string, platform mobileui.Platform, options nativeui.RuntimeOptions) (*mobilehost.Host, *screenweb.Renderer, error) {
	return build(dataDir, platform, options, nil)
}

// BuildWithMapTiles enables the Gallery map using the supplied tile provider.
func BuildWithMapTiles(dataDir string, platform mobileui.Platform, options nativeui.RuntimeOptions, tiles screenweb.MapTiles) (*mobilehost.Host, *screenweb.Renderer, error) {
	return build(dataDir, platform, options, &tiles)
}

func build(dataDir string, platform mobileui.Platform, options nativeui.RuntimeOptions, tiles *screenweb.MapTiles) (*mobilehost.Host, *screenweb.Renderer, error) {
	screens, err := gallery.New()
	if err != nil {
		return nil, nil, err
	}
	return webhost.Build(dataDir, screens, platform, options, webhost.Options{Name: "Gallery", MapTiles: tiles})
}
