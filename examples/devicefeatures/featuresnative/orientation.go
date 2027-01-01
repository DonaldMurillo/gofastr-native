package featuresnative

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/orientation"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

var orientationChoices = []struct {
	operation orientation.Operation
	label     string
}{
	{orientation.Portrait, "Request portrait"},
	{orientation.Landscape, "Request landscape"},
	{orientation.Reset, "Restore app preference"},
}

func orientationActions(contract nativeui.Contract) []nativeui.Action {
	if contract.Renderer != "android" && contract.Renderer != "uikit" {
		return nil
	}
	var actions []nativeui.Action
	for _, choice := range orientationChoices {
		if contract.OperationSupport(nativeui.CapabilityScreenOrientation, string(choice.operation)) == nativeui.SupportAvailable {
			actions = append(actions, nativeui.Action{ID: string(choice.operation), Label: choice.label})
		}
	}
	return actions
}

func newOrientationRoute() nativeui.Route {
	handlers := make(map[string]nativeui.Handle)
	for _, choice := range orientationChoices {
		operation := choice.operation
		handlers[string(operation)] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{
				ID: "orientation", Orientation: &orientation.Request{Operation: operation},
			}}, nil
		}
	}
	return nativeui.Route{
		Path: "/features/orientation",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			prompt := "Android decides whether to rotate. The app restores its previous preference when you leave this screen."
			if contract.Renderer == "uikit" {
				prompt = "iOS decides whether to rotate based on app declarations and scene mode. The app restores its previous preference when you leave this screen."
			}
			return nativeui.Screen{
				Title:    "App orientation",
				Prompt:   prompt,
				Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityScreenOrientation}},
				Actions:  orientationActions(contract),
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "sample", Kind: "text", Label: "Sample draft"}},
					Draft: &nativeui.Draft{Key: "orientation-demo", Changed: "Unsaved sample draft.", Restored: "Sample draft restored.",
						BackLabel: "Device features", Title: "Keep the sample draft?", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard draft"},
				},
			}, nil
		},
		Actions: handlers,
		Services: map[string]nativeui.ServiceRespond{"orientation": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			message := result.Message
			if message == "" && result.Status != nativeui.EffectCancelled {
				message = "The app orientation request failed."
			}
			return nativeui.Result{Announcement: message}, nil
		}},
	}
}
