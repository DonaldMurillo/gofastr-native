package featuresnative

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/handoff"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func handoffRoute() nativeui.Route {
	samples := []struct {
		label   string
		request handoff.Request
	}{
		{"Open email composer", handoff.Request{Operation: handoff.Mail, Recipient: "demo@example.invalid", Subject: "Sample email", Body: "This is a sample draft."}},
		{"Open SMS composer", handoff.Request{Operation: handoff.SMS, Number: "+12025550101", Body: "This is a sample draft."}},
		{"Open dialer", handoff.Request{Operation: handoff.Dial, Number: "+12025550101"}},
	}
	actions := make(map[string]nativeui.Handle, len(samples))
	for _, sample := range samples {
		actions[string(sample.request.Operation)] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "handoff", Handoff: &sample.request}}, nil
		}
	}
	return nativeui.Route{
		Path: "/features/handoff",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Composers and dialer"}
			contract, _ := nativeui.RendererContract(ctx)
			for _, sample := range samples {
				id := string(sample.request.Operation)
				if contract.OperationSupport(nativeui.CapabilitySystemHandoff, id) == nativeui.SupportAvailable {
					screen.Actions = append(screen.Actions, nativeui.Action{ID: id, Label: sample.label, Primary: len(screen.Actions) == 0})
				}
			}
			screen.Text = "Review the sample details in the system app, then return here."
			if len(screen.Actions) == 0 {
				screen.Text = "No email, SMS, or dialer app is available."
			}
			return screen, nil
		},
		Actions: actions,
		Services: map[string]nativeui.ServiceRespond{
			"handoff": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	}
}
