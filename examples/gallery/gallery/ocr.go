package gallery

import (
	"context"
	_ "embed"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

//go:embed testdata/ocr.png
var ocrSample []byte

func ocrRoute(called func(string)) (nativeui.Route, error) {
	const path = "/device/ocr"
	preview, err := nativeui.NewImage("ocr-sample", "Sample image with two words", ocrSample, 512)
	if err != nil {
		return nativeui.Route{}, err
	}
	return nativeui.Route{
		Path: path,
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			called(path + " screen")
			screen := nativeui.Screen{Title: "Text recognition", Text: "Sample image", Images: []nativeui.Image{preview}}
			contract, _ := nativeui.RendererContract(ctx)
			if (contract.Renderer == "gpu" || contract.Renderer == "win32") && contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize) == nativeui.SupportAvailable {
				screen.Actions = []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}}
			} else {
				screen.Text = "Local text recognition is unavailable in this window."
			}
			return screen, nil
		},
		Actions: map[string]nativeui.Handle{ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called(path + " recognize")
			image := files.Document{Name: "sample.png", MediaType: "image/png", Data: ocrSample}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: image}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{ocr.Recognize: func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
			called(path + " recognize-result")
			if outcome.OCR == nil {
				return nativeui.Result{}, nil
			}
			if outcome.OCR.Text == "" {
				return nativeui.Result{Announcement: "No text found."}, nil
			}
			return nativeui.Result{Announcement: outcome.OCR.Text}, nil
		}},
	}, nil
}
