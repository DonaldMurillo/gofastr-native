package gallery

import (
	"context"
	"fmt"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func documentScanRoute() nativeui.Route {
	return nativeui.Route{
		Path: "/device/document-scan",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Scan document", Text: "Scanning needs a native Android build with document scanning enabled and an installed camera app."}
			if contract, ok := nativeui.RendererContract(ctx); ok && contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDocumentScanOperation) == nativeui.SupportAvailable {
				screen.Text = "Frame one sheet at a time. To scan two sheets, capture the first, choose Add page, then capture the second. Choose Use PDF to finish. Gallery reports its size and discards the scan."
				screen.Actions = []nativeui.Action{{ID: "scan", Label: "Scan first page", Primary: true}}
			}
			return screen, nil
		},
		Actions: map[string]nativeui.Handle{"scan": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "scan", DocumentScan: &files.DocumentScan{MaxPages: 4, MaxBytes: files.MaxScanBytes}}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"scan": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
			defer result.Handle.Close()
			return nativeui.Result{Announcement: fmt.Sprintf("Scanned PDF received, %d bytes.", result.Handle.Info().Size)}, nil
		}},
	}
}
