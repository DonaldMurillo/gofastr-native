package featuresnative

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const statusBarPath = "/features/status-bar"

var statusBarChoices = []struct {
	operation statusbar.Operation
	label     string
	completed string
}{
	{statusbar.LightIcons, "Use light icons", "Set light status-bar icons."},
	{statusbar.DarkIcons, "Use dark icons", "Set dark status-bar icons."},
	{statusbar.Reset, "Use app theme", "Restored the app theme for status-bar icons."},
}

func statusBarActions(ctx context.Context) []nativeui.Action {
	contract, ok := nativeui.RendererContract(ctx)
	if !ok || (contract.Renderer != "android" && contract.Renderer != "uikit") {
		return nil
	}
	var actions []nativeui.Action
	for _, choice := range statusBarChoices {
		if contract.OperationSupport(nativeui.CapabilityStatusBar, string(choice.operation)) == nativeui.SupportAvailable {
			actions = append(actions, nativeui.Action{ID: string(choice.operation), Label: choice.label})
		}
	}
	return actions
}

func statusBarRoute() nativeui.Route {
	const serviceID = "appearance"
	actions := make(map[string]nativeui.Handle)
	for _, choice := range statusBarChoices {
		actions[string(choice.operation)] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{
				ID: serviceID, StatusBar: &statusbar.Request{Operation: choice.operation},
			}}, nil
		}
	}
	return nativeui.Route{
		Path: statusBarPath,
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			actions := statusBarActions(ctx)
			text := "The app theme returns when you leave this screen or switch apps."
			if len(actions) == 0 {
				text = "Status-bar controls are available in the native Android and iOS apps."
			}
			return nativeui.Screen{Title: "Status-bar icons", Text: text, Actions: actions}, nil
		},
		Actions: actions,
		Services: map[string]nativeui.ServiceRespond{serviceID: func(_ context.Context, request nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			if result.Status == nativeui.EffectCompleted {
				for _, choice := range statusBarChoices {
					if choice.operation == request.Service.StatusBar.Operation {
						return nativeui.Result{Announcement: choice.completed}, nil
					}
				}
			}
			if result.Status == nativeui.EffectCancelled {
				return nativeui.Result{}, nil
			}
			return nativeui.Result{Announcement: "Could not change the status-bar icons."}, nil
		}},
	}
}
