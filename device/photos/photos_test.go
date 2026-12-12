package photos

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestRequestChecksRealBoundedJPEG(t *testing.T) {
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	document := files.Document{Name: "photo.JPG", MediaType: "image/jpeg", Data: encoded.Bytes()}
	request := Request{Title: "Choose photo", Source: Library, MaxBytes: files.MaxBytes, MaxDimension: 16}
	if err := request.Accept(document); err != nil {
		t.Fatal(err)
	}
	for _, source := range []Source{Library, Camera} {
		request.Source = source
		if err := request.Validate(); err != nil {
			t.Fatalf("valid source %q: %v", source, err)
		}
	}
	for _, invalid := range []files.Document{
		{Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte("not an image")},
		{Name: "photo.png", MediaType: "image/jpeg", Data: encoded.Bytes()},
		{Name: "photo.jpg", MediaType: "text/plain", Data: encoded.Bytes()},
		{Name: "../photo.jpg", MediaType: "image/jpeg", Data: encoded.Bytes()},
		{Name: "photo.jpg", MediaType: "image/jpeg", Data: encoded.Bytes()[:encoded.Len()/2]},
	} {
		if err := request.Accept(invalid); err == nil {
			t.Fatalf("accepted invalid document %q", invalid.Name)
		}
	}
	request.MaxDimension = 15
	if err := request.Accept(document); err == nil {
		t.Fatal("accepted pixels beyond the requested dimension")
	}
	request.MaxDimension, request.MaxBytes = 16, encoded.Len()-1
	if err := request.Accept(document); err == nil {
		t.Fatal("accepted bytes beyond the requested bound")
	}
}

func TestRequestRejectsInvalidLimits(t *testing.T) {
	valid := Request{Title: "Take photo", Source: Camera, MaxBytes: files.MaxBytes, MaxDimension: MaxDimension}
	for _, change := range []func(*Request){
		func(request *Request) { request.Source = "video" },
		func(request *Request) { request.Title = "" },
		func(request *Request) { request.MaxBytes = 0 },
		func(request *Request) { request.MaxBytes++ },
		func(request *Request) { request.MaxDimension = 0 },
		func(request *Request) { request.MaxDimension++ },
	} {
		invalid := valid
		change(&invalid)
		if err := invalid.Validate(); err == nil {
			t.Fatalf("accepted invalid request: %+v", invalid)
		}
	}
}

func TestSaveRequestValidationAndResultAcceptance(t *testing.T) {
	var jpegBuf, pngBuf, widePngBuf, wideJpegBuf, tallJpegBuf, patternedJpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&widePngBuf, image.NewRGBA(image.Rect(0, 0, MaxDimension+1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&wideJpegBuf, image.NewRGBA(image.Rect(0, 0, MaxDimension+1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&tallJpegBuf, image.NewRGBA(image.Rect(0, 0, 1, MaxDimension+1)), nil); err != nil {
		t.Fatal(err)
	}
	if wideJpegBuf.Len() > files.MaxBytes || tallJpegBuf.Len() > files.MaxBytes {
		t.Fatalf("oversized-dimension JPEG fixtures must stay under MaxBytes: wide=%d tall=%d", wideJpegBuf.Len(), tallJpegBuf.Len())
	}
	patterned := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			patterned.SetRGBA(x, y, color.RGBA{R: uint8((x * 7) ^ (y * 13)), G: uint8(x * 4), B: uint8(y * 4), A: 255})
		}
	}
	if err := jpeg.Encode(&patternedJpegBuf, patterned, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	// Truncate inside the entropy-coded scan data so DecodeConfig succeeds and only full jpeg.Decode catches it.
	truncScanJpeg := append([]byte(nil), patternedJpegBuf.Bytes()[:patternedJpegBuf.Len()-32]...)
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(truncScanJpeg)); err != nil || cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("truncated-scan JPEG fixture must pass DecodeConfig: cfg=%+v err=%v", cfg, err)
	}

	validJPEG := SaveRequest{Name: "sunset.JPG", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}
	validJPEGAlt := SaveRequest{Name: "sunset.jpeg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}
	validPNG := SaveRequest{Name: "diagram.png", MediaType: "image/png", Data: pngBuf.Bytes()}
	for _, valid := range []SaveRequest{validJPEG, validJPEGAlt, validPNG} {
		if err := valid.Validate(); err != nil {
			t.Fatalf("rejected valid save request %q: %v", valid.Name, err)
		}
		if err := valid.Accept(SaveResult{Saved: true}); err != nil {
			t.Fatalf("rejected valid save result for %q: %v", valid.Name, err)
		}
		if err := valid.Accept(SaveResult{Saved: false}); err == nil {
			t.Fatalf("accepted unsaved result for %q", valid.Name)
		}
	}

	oversized := make([]byte, files.MaxBytes+1)
	copy(oversized, jpegBuf.Bytes())

	for _, tc := range []struct {
		name    string
		request SaveRequest
	}{
		{"empty data", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg"}},
		{"oversized bytes", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: oversized}},
		{"oversized dimension png", SaveRequest{Name: "wide.png", MediaType: "image/png", Data: widePngBuf.Bytes()}},
		{"oversized width jpeg", SaveRequest{Name: "wide.jpg", MediaType: "image/jpeg", Data: wideJpegBuf.Bytes()}},
		{"oversized height jpeg", SaveRequest{Name: "tall.jpg", MediaType: "image/jpeg", Data: tallJpegBuf.Bytes()}},
		{"corrupt jpeg", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte("not a jpeg")}},
		{"truncated jpeg", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()[:jpegBuf.Len()/2]}},
		{"truncated jpeg inside scan data", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: truncScanJpeg}},
		{"corrupt png", SaveRequest{Name: "photo.png", MediaType: "image/png", Data: []byte("not a png")}},
		{"truncated png", SaveRequest{Name: "photo.png", MediaType: "image/png", Data: pngBuf.Bytes()[:pngBuf.Len()/2]}},
		{"png bytes as jpeg", SaveRequest{Name: "photo.jpg", MediaType: "image/jpeg", Data: pngBuf.Bytes()}},
		{"jpeg bytes as png", SaveRequest{Name: "photo.png", MediaType: "image/png", Data: jpegBuf.Bytes()}},
		{"jpeg mime with png ext", SaveRequest{Name: "photo.png", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"png mime with jpg ext", SaveRequest{Name: "photo.jpg", MediaType: "image/png", Data: pngBuf.Bytes()}},
		{"unsupported media type", SaveRequest{Name: "photo.gif", MediaType: "image/gif", Data: jpegBuf.Bytes()}},
		{"empty name", SaveRequest{Name: "", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"hidden extension only", SaveRequest{Name: ".jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"leading dot", SaveRequest{Name: ".secret.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"forward slash", SaveRequest{Name: "dir/photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"backslash", SaveRequest{Name: `dir\photo.jpg`, MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"traversal prefix", SaveRequest{Name: "../photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"double dot inside", SaveRequest{Name: "a..b.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"colon in name", SaveRequest{Name: "c:photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"nul byte", SaveRequest{Name: "photo\x00.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"control char", SaveRequest{Name: "photo\n.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"leading space", SaveRequest{Name: " photo.jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"invalid utf8", SaveRequest{Name: string([]byte{0xff}) + ".jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
		{"too long name", SaveRequest{Name: strings.Repeat("a", 200) + ".jpg", MediaType: "image/jpeg", Data: jpegBuf.Bytes()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.request.Validate(); err == nil {
				t.Fatalf("accepted invalid SaveRequest (%s)", tc.name)
			}
			if err := tc.request.Accept(SaveResult{Saved: true}); err == nil {
				t.Fatalf("Accept succeeded for invalid SaveRequest (%s)", tc.name)
			}
		})
	}

	// Ensure arbitrary path or URI fields are rejected by strict JSON decoding.
	for _, raw := range []string{
		`{"path":"/sdcard/DCIM/photo.jpg"}`,
		`{"name":"a.jpg","mediaType":"image/jpeg","data":"","uri":"content://media/1"}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(new(SaveRequest)) == nil {
			t.Fatalf("accepted unknown field in SaveRequest JSON: %s", raw)
		}
	}
	for _, raw := range []string{
		`{"saved":true,"path":"/sdcard/DCIM/photo.jpg"}`,
		`{"saved":true,"uri":"content://media/external/images/media/42"}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(new(SaveResult)) == nil {
			t.Fatalf("accepted unknown field in SaveResult JSON: %s", raw)
		}
	}
}
