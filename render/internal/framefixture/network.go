package framefixture

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// NewNetwork is a draft-backed editor whose primary action requests a
// one-shot network snapshot.
func NewNetwork(t testing.TB) *Services {
	t.Helper()
	f := &Services{}
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Network", Actions: []nativeui.Action{
				{ID: "network", Label: "Check network", Primary: true},
			}, Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Kind: "multiline", Label: "Notes", Value: "saved notes"},
			}, Draft: &nativeui.Draft{Key: "network"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"network": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "network", Network: &network.Request{Operation: network.Status}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"network": func(_ context.Context, request nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				f.Calls = append(f.Calls, ServiceCall{request, outcome})
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	return f
}
