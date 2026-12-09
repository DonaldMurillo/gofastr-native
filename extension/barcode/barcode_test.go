package barcode

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/barcode/barcodebind"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/fabiomarini/zxinggo"
	"github.com/fabiomarini/zxinggo/aztec"
	"github.com/fabiomarini/zxinggo/pdf417"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestDefinitionProvidesScannerServiceOnly(t *testing.T) {
	definition := Definition()
	registry, err := extension.New(definition)
	if err != nil {
		t.Fatal(err)
	}
	if definition.Manifest.HasIOS() || definition.Manifest.HasWebView() {
		t.Fatal("the adapter should be Android-only; iOS implements scanner/v1 in the renderer")
	}
	if !registry.Allows(string(nativeui.CapabilityScanner)) {
		t.Fatal("adapter does not declare scanner/v1")
	}
	if _, err := registry.Validate(extension.FileOperation{Name: definition.Manifest.Name, Payload: `{"source":"camera"}`}); err == nil {
		t.Fatal("accepted a file operation; scans go through ServiceRequest.Scan")
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{definition}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Scan", Text: "Scan"}, nil
	}})
	if err != nil || app == nil {
		t.Fatalf("app with the scanner adapter: %v", err)
	}
}

func TestBindingReturnsAcceptedScannerResult(t *testing.T) {
	code, err := qrcode.NewQRCodeWriter().Encode("hello", gozxing.BarcodeFormat_QR_CODE, 200, 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	width, height := code.GetWidth(), code.GetHeight()
	img := image.NewGray(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if !code.Get(x, y) {
				img.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	request := scanner.Request{Title: "Scan code", Symbologies: []scanner.Symbology{scanner.QR}}
	encoded, _ := json.Marshal(request)
	if !barcodebind.Supports(string(encoded)) {
		t.Fatal("QR request reported unsupported")
	}
	payload, err := barcodebind.Decode(string(encoded), img.Pix, width, height)
	if err != nil {
		t.Fatal(err)
	}
	var result scanner.Result
	if err := json.Unmarshal([]byte(payload), &result); err != nil || request.Accept(result) != nil || result.Value != "hello" {
		t.Fatalf("payload %q: %+v, %v", payload, result, err)
	}

	blank := make([]byte, 640*480)
	for i := range blank {
		blank[i] = 255
	}
	if payload, err := barcodebind.Decode(string(encoded), blank, 640, 480); payload != "" || err != nil {
		t.Fatalf("blank image: %q, %v", payload, err)
	}
	if _, err := barcodebind.Decode(string(encoded), blank[:len(blank)-1], 640, 480); err == nil {
		t.Fatal("malformed image became a no-code result")
	}
	for _, invalid := range []string{`{"title":""}`, `{"title":"Scan","symbologies":["unknown"]}`, `not json`} {
		if barcodebind.Supports(invalid) {
			t.Fatalf("supported %s", invalid)
		}
	}
	if _, err := barcodebind.Decode(`{"title":""}`, blank, 640, 480); err == nil {
		t.Fatal("decoded with an invalid request")
	}
}

func TestBindingDecodesAztecAndPDF417Fixtures(t *testing.T) {
	for _, tc := range []struct {
		format    zxinggo.Format
		symbology scanner.Symbology
		value     string
		writer    zxinggo.Writer
	}{
		{zxinggo.FormatAztec, scanner.Aztec, "AZTEC lot-1234", aztec.NewWriter()},
		{zxinggo.FormatPDF417, scanner.PDF417, "PDF417 boarding pass 0123456789", pdf417.NewPDF417Writer()},
	} {
		t.Run(string(tc.symbology), func(t *testing.T) {
			matrix, err := tc.writer.Encode(tc.value, tc.format, 640, 480, nil)
			if err != nil {
				t.Fatal(err)
			}
			img := zxinggo.BitMatrixToImage(matrix)
			for _, requested := range [][]scanner.Symbology{{tc.symbology}, nil, {scanner.QR}} {
				request := scanner.Request{Title: "Scan code", Symbologies: requested}
				encoded, _ := json.Marshal(request)
				if !barcodebind.Supports(string(encoded)) {
					t.Fatalf("unsupported request %s", encoded)
				}
				payload, err := barcodebind.Decode(string(encoded), img.Pix, img.Bounds().Dx(), img.Bounds().Dy())
				if err != nil {
					t.Fatal(err)
				}
				if len(requested) == 1 && requested[0] == scanner.QR {
					if payload != "" {
						t.Fatalf("QR-only request decoded %s", payload)
					}
					continue
				}
				var result scanner.Result
				if err := json.Unmarshal([]byte(payload), &result); err != nil || result != (scanner.Result{Value: tc.value, Symbology: tc.symbology}) {
					t.Fatalf("payload %q: %+v, %v", payload, result, err)
				}
			}
			// Camera luma follows sensor orientation even when the preview is rotated.
			if err := matrix.Rotate(90); err != nil {
				t.Fatal(err)
			}
			rotated := zxinggo.BitMatrixToImage(matrix)
			payload, err := barcodebind.Decode(`{"title":"Scan code"}`, rotated.Pix, rotated.Bounds().Dx(), rotated.Bounds().Dy())
			var result scanner.Result
			if err != nil || json.Unmarshal([]byte(payload), &result) != nil || result != (scanner.Result{Value: tc.value, Symbology: tc.symbology}) {
				t.Fatalf("rotated fixture: %q, %v", payload, err)
			}
		})
	}
}
