package gallery

import (
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func platformControlRows() []nativeui.Row { return []nativeui.Row{mapRow()} }

func platformApp(routes []nativeui.Route) (*nativeui.App, error) {
	return nativeui.NewWithExtensions(Root, []extension.Definition{maps.Definition()}, appendMapRoutes(routes)...)
}
