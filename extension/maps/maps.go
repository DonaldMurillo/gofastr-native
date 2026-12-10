// Package maps provides a compiled map component.
package maps

import (
	"embed"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
)

// Name is the compiled component capability.
const Name = "gofastr.maps/v1"

// RouteOverlayOperation is advertised by map adapters that draw route overlays.
const RouteOverlayOperation = "route-overlay"

// MaxRoutePoints bounds the number of coordinates in a route overlay.
const MaxRoutePoints = 2048

// Region describes the initial map center and span in degrees.
type Region struct {
	Latitude       float64 `json:"latitude"`
	Longitude      float64 `json:"longitude"`
	LatitudeDelta  float64 `json:"latitudeDelta"`
	LongitudeDelta float64 `json:"longitudeDelta"`
}

// Pin is a keyed annotation with an optional local navigation destination.
type Pin struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Subtitle    string  `json:"subtitle"`
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Destination string  `json:"destination,omitempty"`
}

// Coordinate is a geographic point in degrees.
type Coordinate struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// UnmarshalJSON requires both coordinates, including when either is zero.
func (point *Coordinate) UnmarshalJSON(data []byte) error {
	var value struct {
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	}
	if err := extension.DecodeComponent(string(data), &value); err != nil {
		return err
	}
	if value.Latitude == nil || value.Longitude == nil {
		return errors.New("maps: expected latitude and longitude in route point")
	}
	*point = Coordinate{Latitude: *value.Latitude, Longitude: *value.Longitude}
	return nil
}

// Route is a keyed polyline with 2 to MaxRoutePoints ordered coordinates.
// Reuse its ID to update the geometry. The route has no navigation events.
type Route struct {
	ID     string       `json:"id"`
	Points []Coordinate `json:"points"`
}

// Content is an immutable map presentation snapshot.
type Content struct {
	Region            *Region `json:"region,omitempty"`
	Pins              []Pin   `json:"pins"`
	ShowsUserLocation bool    `json:"showsUserLocation"`
	// Route is optional. Renderers without RouteOverlayOperation ignore it.
	// A region or pins still determine the initial camera.
	Route *Route `json:"route,omitempty"`
}

//go:embed gofastr-native.extension.json GofastrMaps.swift *.java maps.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

// Definition returns the renderer adapters and authoritative Go validation.
func Definition() extension.Definition {
	data, _ := assets.ReadFile(extension.ManifestName)
	manifest, _ := extension.ParseManifest(data)
	return extension.Definition{Manifest: manifest, Assets: assets, ValidateComponent: validate}
}

// Block validates and freezes content and its navigation event allowlist.
func Block(id string, content Content) (extension.Component, error) {
	if !behavior.SafeToken(id) {
		return extension.Component{}, errors.New("maps: invalid identity")
	}
	if err := validateContent(content); err != nil {
		return extension.Component{}, err
	}
	data, err := json.Marshal(content)
	if err != nil {
		return extension.Component{}, err
	}
	if len(data) > extension.MaxComponentPayload {
		return extension.Component{}, errors.New("maps: payload exceeds component limit")
	}
	return extension.Component{ID: id, Name: Name, Payload: string(data), Destinations: destinations(content)}, nil
}

func bounded(value, min, max float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= min && value <= max
}

func validCoordinates(latitude, longitude float64) bool {
	return bounded(latitude, -90, 90) && bounded(longitude, -180, 180)
}

func text(value string, limit int) bool {
	if !utf8.ValidString(value) || len(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validate(component extension.Component) error {
	if component.Name != Name || !behavior.SafeToken(component.ID) {
		return errors.New("maps: invalid identity")
	}
	var content Content
	if err := extension.DecodeComponent(component.Payload, &content); err != nil {
		return err
	}
	if err := validateContent(content); err != nil {
		return err
	}
	if !maps.Equal(component.Destinations, destinations(content)) {
		return errors.New("maps: navigation events do not match the content")
	}
	return nil
}

func validateContent(content Content) error {
	if len(content.Pins) > 200 || content.Region == nil && len(content.Pins) == 0 {
		return errors.New("maps: expected a region or 1 to 200 pins")
	}
	if r := content.Region; r != nil {
		if !validCoordinates(r.Latitude, r.Longitude) || !bounded(r.LatitudeDelta, 0, 180) || r.LatitudeDelta == 0 || !bounded(r.LongitudeDelta, 0, 360) || r.LongitudeDelta == 0 {
			return errors.New("maps: invalid region")
		}
	}
	seen := map[string]bool{}
	for _, p := range content.Pins {
		if !behavior.SafeToken(p.ID) || len(p.ID) > 64 || seen[p.ID] || !validCoordinates(p.Latitude, p.Longitude) || !text(p.Title, 256) || !text(p.Subtitle, 1024) || len(p.Destination) > 4096 || p.Destination != "" && p.Title == "" {
			return errors.New("maps: invalid pin")
		}
		seen[p.ID] = true
	}
	if route := content.Route; route != nil {
		if !behavior.SafeToken(route.ID) || len(route.ID) > 64 {
			return errors.New("maps: invalid route ID")
		}
		if len(route.Points) < 2 || len(route.Points) > MaxRoutePoints {
			return errors.New("maps: expected 2 to 2048 route points")
		}
		for _, point := range route.Points {
			if !validCoordinates(point.Latitude, point.Longitude) {
				return errors.New("maps: invalid route coordinates")
			}
		}
	}
	return nil
}

func destinations(content Content) map[string]string {
	result := map[string]string{}
	for _, p := range content.Pins {
		if p.Destination != "" {
			result["pin."+p.ID] = p.Destination
		}
	}
	return result
}
