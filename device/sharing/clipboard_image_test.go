package sharing

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"reflect"
	"testing"
)

func testPNG(t *testing.T, width, height int) ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return ClipboardImage{MediaType: ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardPNGValidation(t *testing.T) {
	valid := testPNG(t, MaxImageDimension, 1)
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	padded := append(bytes.Clone(valid.Data), 0, 0, 42)
	parsed, err := ParseClipboardPNG(padded)
	if err != nil || !reflect.DeepEqual(parsed, valid) {
		t.Fatalf("padded native PNG did not round trip: %v", err)
	}
	badCRC := bytes.Clone(valid.Data)
	badCRC[len(badCRC)-1] ^= 1
	if _, err := png.DecodeConfig(bytes.NewReader(badCRC)); err != nil {
		t.Fatalf("corrupt PNG fixture must pass header decoding: %v", err)
	}
	var large bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&large, image.NewNRGBA(image.Rect(0, 0, 600, 600))); err != nil {
		t.Fatal(err)
	}
	if large.Len() <= MaxImageBytes {
		t.Fatalf("valid oversized PNG fixture is only %d bytes", large.Len())
	}
	for name, invalid := range map[string]ClipboardImage{
		"empty":      {MediaType: ClipboardPNGMediaType},
		"type":       {MediaType: "image/jpeg", Data: valid.Data},
		"oversize":   {MediaType: ClipboardPNGMediaType, Data: large.Bytes()},
		"wide":       testPNG(t, MaxImageDimension+1, 1),
		"tall":       testPNG(t, 1, MaxImageDimension+1),
		"truncated":  {MediaType: ClipboardPNGMediaType, Data: valid.Data[:len(valid.Data)-13]},
		"bad CRC":    {MediaType: ClipboardPNGMediaType, Data: badCRC},
		"padded":     {MediaType: ClipboardPNGMediaType, Data: padded},
		"wrong data": {MediaType: ClipboardPNGMediaType, Data: []byte("not an image")},
	} {
		t.Run(name, func(t *testing.T) {
			if invalid.Validate() == nil {
				t.Fatal("accepted invalid PNG")
			}
		})
	}
}

func TestClipboardImageWireAndOperation(t *testing.T) {
	image := testPNG(t, 2, 3)
	write := Clipboard{Operation: ClipboardWriteImage, Image: &image}
	wire, err := json.Marshal(write)
	if err != nil {
		t.Fatal(err)
	}
	var decodedWrite Clipboard
	if err := json.Unmarshal(wire, &decodedWrite); err != nil || decodedWrite.Validate() != nil || !reflect.DeepEqual(decodedWrite, write) {
		t.Fatalf("image write did not round trip: %v", err)
	}
	for _, bad := range []Clipboard{
		{Image: &image},
		{Operation: ClipboardRead, Image: &image},
		{Operation: ClipboardReadImage, Image: &image},
		{Operation: ClipboardReadImage, Text: "text"},
		{Operation: ClipboardWriteImage},
		{Operation: ClipboardWriteImage, Image: &ClipboardImage{MediaType: ClipboardPNGMediaType, Data: []byte("invalid PNG")}},
		{Operation: ClipboardWriteImage, Image: &image, Text: "text"},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid image request: %+v", bad)
		}
	}
	read := Clipboard{Operation: ClipboardReadImage}
	result := ClipboardResult{Image: &image}
	wire, err = json.Marshal(result)
	if err != nil || bytes.Contains(wire, []byte(`"text"`)) {
		t.Fatalf("image result has the wrong JSON shape: %s, %v", wire, err)
	}
	decodedResult := ClipboardResult{Text: "previous result"}
	if err := json.Unmarshal(wire, &decodedResult); err != nil || read.Accept(decodedResult) != nil || !reflect.DeepEqual(decodedResult, result) {
		t.Fatalf("image result did not round trip: %v", err)
	}
	var text ClipboardResult
	if err := json.Unmarshal([]byte(`{"text":""}`), &text); err != nil || text.Validate() != nil {
		t.Fatalf("empty text did not round trip: %v", err)
	}
	if read.Accept(text) == nil || (Clipboard{Operation: ClipboardRead}).Accept(result) == nil || write.Accept(result) == nil {
		t.Fatal("accepted a clipboard result for the wrong operation")
	}
	for _, wire := range []string{
		`{"text":"","image":{"mediaType":"image/png","data":"AA=="}}`,
		`{"image":{"mediaType":"image/png","data":"!"}}`,
		`{"image":{"mediaType":"image/png","data":"AA==","path":"image.png"}}`,
	} {
		if json.Unmarshal([]byte(wire), &decodedResult) == nil {
			t.Fatalf("accepted an invalid clipboard result: %s", wire)
		}
	}
}
