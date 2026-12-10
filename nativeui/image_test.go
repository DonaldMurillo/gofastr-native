package nativeui

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestImageDecodeEnforcesPreviewBounds(t *testing.T) {
	makePreview := func(width int) Image {
		var data bytes.Buffer
		if err := jpeg.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, 1)), nil); err != nil {
			t.Fatal(err)
		}
		return Image{ID: "photo", Alt: "Preview", Width: width, Height: 1, Data: data.Bytes()}
	}
	valid := makePreview(2)
	if result, err := valid.Decode(); err != nil || result == nil || result.Bounds().Dx() != 2 {
		t.Fatalf("valid preview did not decode: %v", err)
	}
	overBytes := valid
	// JPEG decoders ignore bytes after the end marker. The preview limit
	// must apply to the complete payload regardless of what is decoded.
	overBytes.Data = append(bytes.Clone(valid.Data), make([]byte, maxPreviewBytes+1-len(valid.Data))...)
	mismatched := valid
	mismatched.Width++
	for _, test := range []struct {
		name    string
		preview Image
	}{
		{"byte limit", overBytes},
		{"dimension limit", makePreview(1025)},
		{"declared dimensions", mismatched},
	} {
		t.Run(test.name, func(t *testing.T) {
			if decoded, err := test.preview.Decode(); err == nil || decoded != nil {
				t.Fatalf("invalid preview decoded with error %v", err)
			}
		})
	}
}

func TestImagePreviewBoundsAndRoutes(t *testing.T) {
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 2048, 1024))); err != nil {
		t.Fatal(err)
	}
	preview, err := NewImage("photo", "A note photo", source.Bytes(), 512)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Width != 512 || preview.Height != 256 || len(preview.Data) > maxPreviewBytes {
		t.Fatal("preview did not preserve its aspect ratio within the display bounds")
	}
	if _, err := jpeg.Decode(bytes.NewReader(preview.Data)); err != nil {
		t.Fatal(err)
	}
	preview.Destination = "/photo"
	app, err := New("/photo", Route{Path: "/photo", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Note", Text: "Text", Images: []Image{preview}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Render(context.Background(), "/photo", nil); err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{"https://example.com/image", "/missing"} {
		preview.Destination = destination
		if _, err := app.Render(context.Background(), "/photo", nil); err == nil {
			t.Fatalf("unregistered image destination was accepted: %q", destination)
		}
	}
	preview.Destination = ""
	preview.Width++
	if _, err := app.Render(context.Background(), "/photo", nil); err == nil {
		t.Fatal("incorrect image dimensions were accepted")
	}
	for _, input := range [][]byte{nil, []byte("fake image"), make([]byte, 1<<20+1)} {
		if _, err := NewImage("photo", "Photo", input, 512); err == nil {
			t.Fatal("invalid image was accepted")
		}
	}
}
