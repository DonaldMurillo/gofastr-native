// Package chart provides a horizontal bar chart with native selection buttons.
package chart

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const Name = "com.example.trailchart/v1"

//go:embed gofastr-native.extension.json TrailChart.swift TrailChartFactory.java
var assets embed.FS

func Definition() extension.Definition {
	data, _ := assets.ReadFile(extension.ManifestName)
	manifest, err := extension.ParseManifest(data)
	if err != nil {
		panic(err)
	}
	return extension.Definition{Manifest: manifest, Assets: assets, ValidateComponent: validate}
}

// Point.ID is a stable event key, independent of display order and label.
type Point struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value int    `json:"value"`
}

// Series scales each bar against the largest value in the snapshot.
type Series struct {
	Unit   string  `json:"unit"`
	Points []Point `json:"points"`
}

func plain(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (s Series) check() error {
	if !plain(s.Unit, 32) || len(s.Points) < 1 || len(s.Points) > 24 {
		return errors.New("chart: supply a unit and 1 to 24 points")
	}
	seen := map[string]bool{}
	for _, p := range s.Points {
		if !behavior.SafeToken(p.ID) || seen[p.ID] || !plain(p.Label, 128) || p.Value < 0 || p.Value > 1_000_000 {
			return errors.New("chart: expected unique point IDs, plain labels and values from 0 to 1000000")
		}
		seen[p.ID] = true
	}
	return nil
}

// Block freezes the series and declares one local route per point.
// Pair a prefix such as "/rides" with a "/rides/{point}" OnSelect route.
func (s Series) Block(id, prefix string) (extension.Component, error) {
	if err := s.check(); err != nil {
		return extension.Component{}, err
	}
	if !behavior.SafeToken(id) || !strings.HasPrefix(prefix, "/") || len(prefix) > 512 {
		return extension.Component{}, errors.New("chart: invalid component ID or route prefix")
	}
	for _, part := range strings.Split(prefix[1:], "/") {
		if !behavior.SafeToken(part) {
			return extension.Component{}, errors.New("chart: invalid route segment")
		}
	}
	destinations := make(map[string]string, len(s.Points))
	for _, p := range s.Points {
		destinations[p.ID] = prefix + "/" + p.ID
	}
	payload, err := json.Marshal(s)
	if err != nil {
		return extension.Component{}, err
	}
	return extension.Component{ID: id, Name: Name, Payload: string(payload), Destinations: destinations}, nil
}

func validate(c extension.Component) error {
	var s Series
	if err := extension.DecodeComponent(c.Payload, &s); err != nil {
		return err
	}
	if len(s.Points) == 0 {
		return errors.New("chart: no points")
	}
	first := s.Points[0].ID
	prefix := strings.TrimSuffix(c.Destinations[first], "/"+first)
	want, err := s.Block(c.ID, prefix)
	if err != nil {
		return err
	}
	// Require the constructor's exact field spellings and explicit zero values
	// so both native decoders see the same snapshot as Go.
	if c.Name != Name || want.Payload != c.Payload || !maps.Equal(want.Destinations, c.Destinations) {
		return errors.New("chart: inconsistent snapshot")
	}
	return nil
}

// OnSelect resolves the point parameter from a frozen copy. The callback
// renders a detail screen and may run again on refresh or direct navigation.
func (s Series) OnSelect(show func(context.Context, Point) (nativeui.Screen, error)) nativeui.Render {
	points := append([]Point(nil), s.Points...)
	return func(ctx context.Context, request nativeui.Request) (nativeui.Screen, error) {
		for _, p := range points {
			if p.ID == request.Params["point"] {
				return show(ctx, p)
			}
		}
		return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "Unknown chart point."}
	}
}
