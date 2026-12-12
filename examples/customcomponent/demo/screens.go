package demo

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/DonaldMurillo/gofastr-native/examples/customcomponent/chart"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func Root() string { return "/rides" }

func newApp() (*nativeui.App, error) {
	weeks := []struct {
		name, prefix string
		series       chart.Series
	}{
		{"This week", "/current", chart.Series{Unit: "km", Points: []chart.Point{
			{ID: "canal", Label: "Canal path", Value: 18},
			{ID: "ridge", Label: "Ridgeline", Value: 32},
			{ID: "park", Label: "Park loop", Value: 10},
			{ID: "lake", Label: "Lakeshore", Value: 22},
		}}},
		{"Last week", "/previous", chart.Series{Unit: "km", Points: []chart.Point{
			{ID: "canal", Label: "Canal path", Value: 26},
			{ID: "lake", Label: "Lakeshore", Value: 12},
			{ID: "ridge", Label: "Ridgeline", Value: 0},
		}}},
	}
	var week atomic.Uint32
	overview := func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		w := weeks[week.Load()%2]
		block, err := w.series.Block("distance", w.prefix)
		if err != nil {
			return nativeui.Screen{}, err
		}
		total := 0
		for _, p := range w.series.Points {
			total += p.Value
		}
		return nativeui.Screen{
			Title: "Trail rides", Text: "Choose a trail to see its share of the weekly goal.",
			Progress:   &nativeui.Progress{Label: w.name + " · 100 km goal", Value: int32(total), Max: 100},
			Components: []extension.Component{block},
			Actions:    []nativeui.Action{{ID: "switch", Label: "Switch week", Primary: true}},
		}, nil
	}
	change := func(context.Context, nativeui.Request) (nativeui.Result, error) {
		week.Add(1)
		return nativeui.Result{}, nil
	}
	routes := []nativeui.Route{{Path: Root(), Screen: overview, Actions: map[string]nativeui.Handle{"switch": change}}}
	for _, w := range weeks {
		routes = append(routes, nativeui.Route{Path: w.prefix + "/{point}", Screen: w.series.OnSelect(func(_ context.Context, p chart.Point) (nativeui.Screen, error) {
			return nativeui.Screen{Title: p.Label, Text: fmt.Sprintf("%s · %d km\n%d%% of the 100 km goal", w.name, p.Value, p.Value)}, nil
		})})
	}
	return nativeui.NewWithExtensions(Root(), []extension.Definition{chart.Definition()}, routes...)
}
