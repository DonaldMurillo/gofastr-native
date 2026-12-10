package ocr

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestOCRImageBounds(t *testing.T) {
	encode := func(encode func(*bytes.Buffer, image.Image) error, width, height int) []byte {
		t.Helper()
		var data bytes.Buffer
		if err := encode(&data, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	pngData := func(dst *bytes.Buffer, src image.Image) error { return png.Encode(dst, src) }
	jpegData := func(dst *bytes.Buffer, src image.Image) error { return jpeg.Encode(dst, src, nil) }
	valid := encode(pngData, MaxDimension, 1)
	for _, tc := range []struct {
		name, kind string
		data       []byte
		wantValid  bool
	}{
		{"PNG", "image/png", valid, true},
		{"JPEG", "image/jpeg", encode(jpegData, 2, 2), true},
		{"too wide", "image/png", encode(pngData, MaxDimension+1, 1), false},
		{"too high", "image/jpeg", encode(jpegData, 1, MaxDimension+1), false},
		{"too many bytes", "image/png", append(bytes.Clone(valid), make([]byte, MaxBytes)...), false},
		{"wrong type", "image/jpeg", valid, false},
		{"PDF", "application/pdf", []byte("%PDF-1.7"), false},
		{"invalid header", "image/png", []byte("invalid"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := Request{Operation: Recognize, Image: files.Document{Name: "sample.png", MediaType: tc.kind, Data: tc.data}}
			if err := request.Validate(); (err == nil) != tc.wantValid {
				t.Fatalf("Validate = %v", err)
			}
			if _, err := request.Decode(); (err == nil) != tc.wantValid {
				t.Fatalf("Decode = %v", err)
			}
		})
	}
	request := Request{Operation: Recognize, Image: files.Document{Name: "sample.png", MediaType: "image/png", Data: valid[:len(valid)-14]}}
	if request.Validate() != nil {
		t.Fatal("truncated fixture must have a valid header")
	}
	if _, err := request.Decode(); err == nil {
		t.Fatal("decoded a truncated image")
	}
	request.Image.Name = `C:\sample.png`
	if request.Validate() == nil {
		t.Fatal("accepted a device path as a filename")
	}
}

func TestOCRTextBounds(t *testing.T) {
	for _, text := range []string{"", "a\n\u00e9", strings.Repeat("\u00e9", MaxTextBytes/2)} {
		if err := (Result{Text: text}).Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"\xff", "a\x00b", strings.Repeat("\u00e9", MaxTextBytes/2+1)} {
		if (Result{Text: text}).Validate() == nil {
			t.Fatalf("accepted invalid text of %d bytes", len(text))
		}
	}
	for _, wire := range []string{`{}`, `{"text":null}`, `{"text":"\ud800"}`, `{"text":"\u0000"}`} {
		var result Result
		if json.Unmarshal([]byte(wire), &result) == nil {
			t.Fatalf("accepted %q", wire)
		}
	}
}
