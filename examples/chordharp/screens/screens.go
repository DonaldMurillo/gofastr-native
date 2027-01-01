// Package screens defines the chord harp's one screen: the instrument.
package screens

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"

	"github.com/DonaldMurillo/gofastr-native/examples/chordharp/harpview"
)

// Root is the instrument's route.
const Root = "/harp"

// New returns the app.
func New() (*nativeui.App, error) {
	return nativeui.NewWithExtensions(Root, []extension.Definition{harpview.Definition()},
		nativeui.Route{Path: Root, Screen: instrument})
}

func instrument(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
	block, err := harpview.Block("instrument")
	if err != nil {
		return nativeui.Screen{}, err
	}
	surface := nativeui.SlotNode(block.ID).WithID("harp")
	root := surface
	// Leave every point of a short landscape window for the instrument.
	if req.Viewport.Height == 0 || req.Viewport.Height >= 520 {
		tokens := nativeui.DarkTokens()
		tips := []string{"Hold a chord, then strum", "Slide to change chords", "Tap Latch to keep a chord", "Hold − or + to set tempo"}
		tip := nativeui.Button(tips[0], "").WithID("guide").
			WithLocalState("tip", nativeui.LocalString(tips[0])).
			WithBindings(nativeui.ViewBindings{TextTemplate: "{{tip}}   ›"}).
			WithLocalMutation(nativeui.LocalMutation{Key: "tip", Op: "cycle", Cycle: tips}).
			AnimateSequence([]nativeui.ViewAnimationStep{{Kind: "pulse", DurationMs: 160, Scale: 1.02}}, nativeui.AnimTriggerKey("tip")).
			Bg("#221F27").Radius(tokens.RadiusMD).MinSize(0, 44).
			Font(tokens.SizeCaption, "semibold", "#FFC857").
			A11yHint("Tap for the next playing tip").A11yID("chordharp.guide")
		root = nativeui.VStack(tokens.SpaceSM, tip, surface).WithID("player")
	}
	return nativeui.Screen{Title: "Chord Harp", View: &root, Components: []extension.Component{block}}, nil
}
