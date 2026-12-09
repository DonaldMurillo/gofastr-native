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
		{ID: "map", Title: "Map", Subtitle: "MapKit pins and optional location (iOS)", Destination: "/gallery/map"},
		{ID: "ar", Title: "AR scene", Subtitle: "ARKit planes and placed objects (iOS)", Destination: "/gallery/ar"},
	}
}

func platformApp(routes []nativeui.Route) (*nativeui.App, error) {
	routes = append(routes, nativeui.Route{Path: "/gallery/map", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		block, err := maps.Block("places", maps.Content{Region: &maps.Region{Latitude: 37.78, Longitude: -122.42, LatitudeDelta: 0.08, LongitudeDelta: 0.08}, ShowsUserLocation: true, Pins: []maps.Pin{
			{ID: "ferry", Title: "Ferry Building", Latitude: 37.7955, Longitude: -122.3937, Destination: "/gallery/places/ferry"},
			{ID: "park", Title: "Yerba Buena Gardens", Latitude: 37.785, Longitude: -122.402, Destination: "/gallery/places/park"},
			{ID: "hall", Title: "City Hall", Latitude: 37.7793, Longitude: -122.4193, Destination: "/gallery/places/hall"},
		}})
		return nativeui.Screen{Title: "Map", Text: "Select a pin, then its detail button to open the place.", Components: []extension.Component{block}}, err
	}}, nativeui.Route{Path: "/gallery/places/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Place", Text: "Selected place: " + request.Params["id"]}, nil
	}}, nativeui.Route{Path: "/gallery/ar", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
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
