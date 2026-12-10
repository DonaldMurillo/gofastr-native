package simtest

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/webhost"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestSelectedImageScannerWebView(t *testing.T) {
	const payload = "selected-image-fixture"
	const picker = "[data-gfw-scan-input]"
	outcomes := make(chan nativeui.ServiceResult, 8)
	t.Cleanup(func() { owner.SetExtractor(nil) })
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Scanner", Text: "Select an image to scan.",
				Actions: []nativeui.Action{{ID: "scan", Label: "Scan selected image"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"scan": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "scanned", Scan: &scanner.Request{
				Title: "Scan selected image", Mode: scanner.ModeImage, Symbologies: []scanner.Symbology{scanner.QR},
			}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{"scanned": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			outcomes <- result
			return nativeui.Result{Announcement: string(result.Status)}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	host, _, err := webhost.Build(t.TempDir(), app, mobileui.IOS, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx, traffic := mobileScreensBrowser(t, host, false)
	check := deviceBrowserCheck(t, ctx)
	closed := func() chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service="scan"]')`)
	}
	selectImage := func(path string) {
		t.Helper()
		check(clickMobileAction("Scan selected image"),
			chromedp.WaitVisible(chromedp.CSS(picker)),
			chromedp.SetUploadFiles(chromedp.CSS(picker), []string{path}), closed())
	}
	expect := func(status nativeui.EffectStatus, scan *scanner.Result) {
		t.Helper()
		select {
		case result := <-outcomes:
			if result.Status != status || (scan == nil && result.Scan != nil) || (scan != nil && (result.Scan == nil || *scan != *result.Scan)) || result.File != nil {
				t.Fatalf("unexpected scanner outcome: %#v", result)
			}
		default:
			t.Fatal("the dialog closed without settling the Go continuation")
		}
	}
	directory := t.TempDir()
	qr := filepath.Join(directory, "code.png")
	blank := filepath.Join(directory, "blank.png")
	matrix, err := qrcode.NewQRCodeWriter().Encode(payload, gozxing.BarcodeFormat_QR_CODE, 116, 116, nil)
	if err != nil {
		t.Fatal(err)
	}
	fixture := image.NewGray(image.Rect(0, 0, matrix.GetWidth(), matrix.GetHeight()))
	for y := range fixture.Bounds().Dy() {
		for x := range fixture.Bounds().Dx() {
			if !matrix.Get(x, y) {
				fixture.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	writeScannerPNG(t, qr, fixture)
	writeScannerPNG(t, blank, image.NewGray(image.Rect(0, 0, 16, 16)))
	decoded := &scanner.Result{Value: payload, Symbology: scanner.QR}

	check(chromedp.Navigate(origin+"/"), waitForFileScreen("/"))
	var supported bool
	check(keep(chromedp.Evaluate[bool](`(async () => {
		const facts = await window.__gofastr_services.negotiate();
		return !!facts.operations['scanner/v1']?.includes('image') && (await BarcodeDetector.getSupportedFormats()).includes('qr_code');
	})()`, chromedp.EvalAwaitPromise), &supported))
	if supported {
		selectImage(qr)
		expect(nativeui.EffectCompleted, decoded)
		t.Log("browser BarcodeDetector decoded the QR fixture")
	} else {
		check(clickMobileAction("Scan selected image"),
			chromedp.Click(chromedp.CSS(`[data-gfw-service="scan"] [data-gfw-service-perform]`)), closed())
		expect(nativeui.EffectUnsupported, nil)
		t.Log("browser did not expose a usable BarcodeDetector, and the scan settled as unsupported")
	}

	marker := matrix.GetTopLeftOnBit()
	check(command(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: fmt.Sprintf(`
		window.__scanDocument = document;
		window.__scanDetections = 0;
		window.BarcodeDetector = class {
			static async getSupportedFormats() { return ['qr_code']; }
			constructor({ formats }) {
				if (formats.length !== 1 || formats[0] !== 'qr_code') throw new Error('Unexpected formats');
			}
			async detect(bitmap) {
				window.__scanDetections++;
				const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
				const context = canvas.getContext('2d');
				context.drawImage(bitmap, 0, 0);
				const pixel = (x, y) => context.getImageData(x, y, 1, 1).data[0];
				return bitmap.width === %d && pixel(0, 0) === 255 && pixel(%d, %d) === 0
					? [{ format: 'qr_code', rawValue: %q }]
					: [];
			}
		};`, matrix.GetWidth(), marker[0], marker[1], payload)}), chromedp.Reload(), waitForFileScreen("/"),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwContract).operations['scanner/v1'][0] === 'image'`),
		clickMobileAction("Scan selected image"), chromedp.WaitVisible(chromedp.CSS(picker)),
		chromedp.Click(chromedp.CSS("[data-gfw-service-cancel]")), closed())
	expect(nativeui.EffectCancelled, nil)
	selectImage(blank)
	expect(nativeui.EffectFailed, nil)
	selectImage(qr)
	expect(nativeui.EffectCompleted, decoded)
	check(chromedp.Poll[chromedp.Void](`document === window.__scanDocument && window.__scanDetections === 2`))
	if len(outcomes) != 0 {
		t.Fatal("scanner ran an extra continuation")
	}
	assertDeviceTraffic(t, traffic)
}

func writeScannerPNG(t *testing.T, path string, fixture image.Image) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(file, fixture)
	closeErr := file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}
