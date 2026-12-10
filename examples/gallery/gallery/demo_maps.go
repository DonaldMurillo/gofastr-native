package gallery

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func mapRow() nativeui.Row {
	return nativeui.Row{ID: "map", Title: "Map", Subtitle: "Pins and optional location (iOS and configured Android builds)", Destination: "/gallery/map"}
}

func appendMapRoutes(routes []nativeui.Route) []nativeui.Route {
	return append(routes, nativeui.Route{Path: "/gallery/map", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		content := maps.Content{Region: &maps.Region{Latitude: 37.78, Longitude: -122.42, LatitudeDelta: 0.08, LongitudeDelta: 0.08}, ShowsUserLocation: true, Pins: []maps.Pin{
			{ID: "ferry", Title: "Ferry Building", Latitude: 37.7955, Longitude: -122.3937, Destination: "/gallery/places/ferry"},
			{ID: "park", Title: "Yerba Buena Gardens", Latitude: 37.785, Longitude: -122.402, Destination: "/gallery/places/park"},
			{ID: "hall", Title: "City Hall", Latitude: 37.7793, Longitude: -122.4193, Destination: "/gallery/places/hall"},
		}}
		if contract, ok := nativeui.RendererContract(ctx); ok && contract.OperationSupport(maps.Name, maps.RouteOverlayOperation) == nativeui.SupportAvailable {
			content.Route = &maps.Route{ID: "city-hall-to-ferry", Points: []maps.Coordinate{
				{Latitude: 37.7793, Longitude: -122.4193},
				{Latitude: 37.7795, Longitude: -122.4157},
				{Latitude: 37.7906, Longitude: -122.4008},
				{Latitude: 37.7955, Longitude: -122.3937},
			}}
		}
		block, err := maps.Block("places", content)
		return nativeui.Screen{Title: "Map", Text: "Select a pin to see its details.", Components: []extension.Component{block}}, err
	}}, nativeui.Route{Path: "/gallery/places/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Place", Text: "Selected place: " + request.Params["id"]}, nil
	}})
}
