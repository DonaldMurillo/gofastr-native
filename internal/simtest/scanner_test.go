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
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/webhost"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func scannerWebViewHost(t *testing.T, mode, label string, options ...webhost.Options) (*mobilehost.Host, <-chan nativeui.ServiceResult) {
	t.Helper()
	outcomes := make(chan nativeui.ServiceResult, 8)
	t.Cleanup(func() { owner.SetExtractor(nil) })
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Scanner", Text: "Scan a barcode.", Actions: []nativeui.Action{{ID: "scan", Label: label}}}, nil
		},
		Actions: map[string]nativeui.Handle{"scan": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "scanned", Scan: &scanner.Request{
				Title: label, Mode: mode, Symbologies: []scanner.Symbology{scanner.QR},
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
	host, _, err := webhost.Build(t.TempDir(), app, mobileui.IOS, nativeui.RuntimeOptions{}, options...)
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
	return host, outcomes
}

func expectScannerOutcome(t *testing.T, outcomes <-chan nativeui.ServiceResult, status nativeui.EffectStatus, scan *scanner.Result) nativeui.ServiceResult {
	t.Helper()
	select {
	case result := <-outcomes:
		if result.Status != status || (scan == nil && result.Scan != nil) ||
			(scan != nil && (result.Scan == nil || *scan != *result.Scan)) || result.File != nil {
			t.Fatalf("unexpected scanner outcome: %#v", result)
		}
		return result
	default:
		t.Fatal("the dialog closed without settling the Go continuation")
		return nativeui.ServiceResult{}
	}
}

func scannerDialogClosed() chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service="scan"]')`)
}

func TestSelectedImageScannerWebView(t *testing.T) {
	const payload = "selected-image-fixture"
	const picker = "[data-gfw-scan-input]"
	host, outcomes := scannerWebViewHost(t, scanner.ModeImage, "Scan selected image")
	ctx, traffic := mobileScreensBrowser(t, host, false)
	check := deviceBrowserCheck(t, ctx)
	selectImage := func(path string) {
		t.Helper()
		check(clickMobileAction("Scan selected image"),
			chromedp.WaitVisible(chromedp.CSS(picker)),
			chromedp.SetUploadFiles(chromedp.CSS(picker), []string{path}), scannerDialogClosed())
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
		expectScannerOutcome(t, outcomes, nativeui.EffectCompleted, decoded)
		t.Log("browser BarcodeDetector decoded the QR fixture")
	} else {
		check(clickMobileAction("Scan selected image"),
			chromedp.Click(chromedp.CSS(`[data-gfw-service="scan"] [data-gfw-service-perform]`)), scannerDialogClosed())
		expectScannerOutcome(t, outcomes, nativeui.EffectUnsupported, nil)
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
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwContract).operations['scanner/v1'].join() === 'image'`),
		clickMobileAction("Scan selected image"), chromedp.WaitVisible(chromedp.CSS(picker)),
		chromedp.Click(chromedp.CSS("[data-gfw-service-cancel]")), scannerDialogClosed())
	expectScannerOutcome(t, outcomes, nativeui.EffectCancelled, nil)
	selectImage(blank)
	expectScannerOutcome(t, outcomes, nativeui.EffectFailed, nil)
	selectImage(qr)
	expectScannerOutcome(t, outcomes, nativeui.EffectCompleted, decoded)
	check(chromedp.Poll[chromedp.Void](`document === window.__scanDocument && window.__scanDetections === 2`))
	if len(outcomes) != 0 {
		t.Fatal("scanner ran an extra continuation")
	}
	assertDeviceTraffic(t, traffic)
}

func TestLiveScannerWebView(t *testing.T) {
	const label = "Scan live"
	const payload = "live-camera-fixture"
	const start = "[data-gfw-scan-start]"
	host, outcomes := scannerWebViewHost(t, scanner.ModeLive, label, webhost.Options{
		PermissionsPolicy: "geolocation=(), microphone=(), camera=(self)",
	})
	ctx, traffic := mobileScreensBrowser(t, host, false,
		chromedp.Flag("use-fake-ui-for-media-stream", true), chromedp.Flag("use-fake-device-for-media-stream", true))
	check := deviceBrowserCheck(t, ctx)
	check(command(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: fmt.Sprintf(`
		const fixture = window.__liveScan = { requests: 0, detections: 0, tracks: [], detect: false, deny: false };
		const getUserMedia = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
		navigator.mediaDevices.getUserMedia = async constraints => {
			fixture.requests++;
			if (!constraints.video || constraints.audio !== false) throw new Error('Expected a video-only request');
			if (fixture.deny) throw new DOMException('Fixture denied', 'NotAllowedError');
			const stream = await getUserMedia(constraints);
			fixture.tracks.push(...stream.getTracks());
			return stream;
		};
		window.BarcodeDetector = class {
			static async getSupportedFormats() { return ['qr_code']; }
			constructor({ formats }) {
				if (formats.length !== 1 || formats[0] !== 'qr_code') throw new Error('Unexpected formats');
			}
			async detect(video) {
				if (!(video instanceof HTMLVideoElement) || !(video.srcObject instanceof MediaStream) ||
					!video.videoWidth || video.readyState < video.HAVE_CURRENT_DATA) throw new Error('No camera frame');
				fixture.detections++;
				return fixture.detect ? [{ format: 'qr_code', rawValue: %q }] : [];
			}
		};`, payload)}), chromedp.Navigate(origin+"/"), waitForFileScreen("/"),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwContract).operations['scanner/v1']?.includes('live')`))
	check(clickMobileAction(label), chromedp.WaitVisible(chromedp.CSS(start)),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('[data-gfw-scan-start]').click()`),
		chromedp.Poll[chromedp.Void](`window.__liveScan.requests === 0 && !document.querySelector('[data-gfw-scan-preview]').srcObject`),
		chromedp.Click(chromedp.CSS(start)), chromedp.Poll[chromedp.Void](`window.__liveScan.detections > 0`),
		chromedp.Click(chromedp.CSS("[data-gfw-service-cancel]")), scannerDialogClosed(),
		chromedp.Poll[chromedp.Void](`window.__liveScan.tracks.length === 1 && window.__liveScan.tracks[0].readyState === 'ended'`))
	expectScannerOutcome(t, outcomes, nativeui.EffectCancelled, nil)

	check(chromedp.Evaluate[chromedp.Void](`window.__liveScan.detect = true`),
		clickMobileAction(label), chromedp.Click(chromedp.CSS(start)), scannerDialogClosed(),
		chromedp.Poll[chromedp.Void](`window.__liveScan.tracks.length === 2 && window.__liveScan.tracks.every(track => track.readyState === 'ended')`))
	expectScannerOutcome(t, outcomes, nativeui.EffectCompleted, &scanner.Result{Value: payload, Symbology: scanner.QR})

	check(chromedp.Evaluate[chromedp.Void](`window.__liveScan.deny = true`),
		clickMobileAction(label), chromedp.Click(chromedp.CSS(start)), scannerDialogClosed(),
		chromedp.Poll[chromedp.Void](`window.__liveScan.requests === 3 && window.__liveScan.tracks.length === 2`))
	if denied := expectScannerOutcome(t, outcomes, nativeui.EffectDenied, nil); denied.Permission != "camera" {
		t.Fatalf("unexpected permission: %q", denied.Permission)
	}
	if len(outcomes) != 0 {
		t.Fatal("live scanner ran an extra continuation")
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
