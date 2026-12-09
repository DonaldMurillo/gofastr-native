package gallery

import "github.com/DonaldMurillo/gofastr-native/nativeui"

func platformControlRows() []nativeui.Row { return nil }

func platformApp(routes []nativeui.Route) (*nativeui.App, error) {
	return nativeui.New(Root, routes...)
}
