package featuresnative

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const mediaControlsPath = "/features/media-controls"

func mediaControlsActions(ctx context.Context) []nativeui.Action {
	contract, ok := nativeui.RendererContract(ctx)
	if !ok {
		return nil
	}
	var actions []nativeui.Action
	if contract.OperationSupport(nativeui.CapabilityMediaControls, string(mediacontrols.Publish)) == nativeui.SupportAvailable {
		actions = append(actions,
			nativeui.Action{ID: "publish-playing", Label: "Publish playing", Primary: true},
			nativeui.Action{ID: "publish-paused", Label: "Publish paused"},
		)
	}
	if contract.OperationSupport(nativeui.CapabilityMediaControls, string(mediacontrols.Clear)) == nativeui.SupportAvailable {
		actions = append(actions, nativeui.Action{ID: "clear-media", Label: "Clear Now Playing"})
	}
	return actions
}

func mediaControlsRoute() nativeui.Route {
	const serviceID = "media"
	publish := func(state mediacontrols.PlaybackState, rate float64, allowed []mediacontrols.Action) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{
				ID: serviceID,
				MediaControls: &mediacontrols.Request{
					Operation:      mediacontrols.Publish,
					Title:          "Sample Track",
					Artist:         "GoFastr Demo",
					Album:          "Device Features",
					State:          state,
					PositionMillis: 15000,
					DurationMillis: 180000,
					PlaybackRate:   rate,
					AllowedActions: allowed,
				},
			}}, nil
		}
	}
	return nativeui.Route{
		Path: mediaControlsPath,
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			actions := mediaControlsActions(ctx)
			text := "Publish Now Playing metadata and transport controls, then clear them when playback stops."
			if contract.Renderer == "uikit" {
				text = "Publish Now Playing metadata and Control Center/headset transport controls. Foreground sessions clear when you switch apps unless UIBackgroundModes includes audio."
			} else if len(actions) == 0 {
				text = "Media controls are unavailable in this renderer."
			}
			return nativeui.Screen{
				Title:    "Media controls",
				Text:     text,
				Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityMediaControls}},
				Actions:  actions,
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"publish-playing": publish(mediacontrols.StatePlaying, 1.0, []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek}),
			"publish-paused":  publish(mediacontrols.StatePaused, 0.0, []mediacontrols.Action{mediacontrols.ActionPlay, mediacontrols.ActionStop}),
			"clear-media": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:            serviceID,
					MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear},
				}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{serviceID: func(_ context.Context, request nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			if result.Status == nativeui.EffectCompleted {
				if request.Service.MediaControls.Operation == mediacontrols.Clear {
					return nativeui.Result{Announcement: "Cleared Now Playing controls."}, nil
				}
				return nativeui.Result{Announcement: "Published Now Playing controls (" + string(request.Service.MediaControls.State) + ")."}, nil
			}
			if result.Status == nativeui.EffectCancelled {
				return nativeui.Result{}, nil
			}
			if result.Message != "" {
				return nativeui.Result{Announcement: result.Message}, nil
			}
			return nativeui.Result{Announcement: "Media controls: " + string(result.Status) + "."}, nil
		}},
	}
}
