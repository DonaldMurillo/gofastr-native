//go:build !android

package gallery

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/arkit"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func platformControlRows() []nativeui.Row {
	return []nativeui.Row{
		mapRow(),
		{ID: "ar", Title: "AR scene", Subtitle: "ARKit planes and placed objects (iOS)", Destination: "/gallery/ar"},
	}
}

func platformApp(routes []nativeui.Route) (*nativeui.App, error) {
	routes = append(appendMapRoutes(routes), nativeui.Route{Path: "/gallery/ar", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		block, err := arkit.Block("scene", arkit.Content{Planes: []arkit.Plane{arkit.Horizontal}, ShowsPlanes: true, Coaching: true, LightEstimation: true, Objects: []arkit.Object{
			{ID: "cube", Title: "Blue cube", Shape: arkit.Box, Size: 0.25, Color: "#2F6FDE", Position: &arkit.Vector{Y: -0.45, Z: -1.2}, Destination: "/gallery/ar/objects/cube"},
			{ID: "ball", Title: "Orange ball", Shape: arkit.Sphere, Size: 0.15, Color: "#F28C28", Destination: "/gallery/ar/objects/ball"},
		}})
		return nativeui.Screen{Title: "AR scene", Text: "Tap a surface to place the ball, then tap an object to open it.", Components: []extension.Component{block}}, err
	}}, nativeui.Route{Path: "/gallery/ar/objects/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Object", Text: "Selected object: " + request.Params["id"]}, nil
	}})
	return nativeui.NewWithExtensions(Root, []extension.Definition{maps.Definition(), arkit.Definition()}, routes...)
}
