package linux

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const previewText = "<b>Literal & selectable</b>\nhttps://example.org"

func mediaPhoto(t *testing.T) nativeui.Image {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 800, 400))
	draw.Draw(src, src.Bounds(), image.NewUniform(color.RGBA{R: 240, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, nil); err != nil {
		t.Fatal(err)
	}
	return nativeui.Image{ID: "sun", Alt: "Red sky", Width: 800, Height: 400, Data: buf.Bytes(), Destination: "/photo"}
}

func TestMediaPixels(t *testing.T) {
	photo := mediaPhoto(t)
	for _, tt := range []struct {
		detail bool
		size   image.Point
	}{{false, image.Pt(128, 64)}, {true, image.Pt(640, 320)}} {
		pixels := mediaPixels(photo, tt.detail)
		if pixels == nil || pixels.Bounds().Size() != tt.size || pixels.Pix[0] < 230 || pixels.Pix[2] > 10 || pixels.Pix[3] != 255 {
			t.Fatalf("expected red RGBA pixels at %v", tt.size)
		}
	}
	for _, change := range []func(*nativeui.Image){
		func(i *nativeui.Image) { i.Width++ },
		func(i *nativeui.Image) { i.Data = i.Data[:len(i.Data)-100] },
		func(i *nativeui.Image) { i.Data = make([]byte, 129<<10) },
		func(i *nativeui.Image) { i.Data = []byte("https://example.org/photo.jpg") },
	} {
		bad := photo
		change(&bad)
		if mediaPixels(bad, true) != nil {
			t.Fatal("decoded invalid preview")
		}
	}
}

func mediaTestApp(t *testing.T) (App, *behavior.FileDraftStore) {
	t.Helper()
	photo := mediaPhoto(t)
	agenda := nativeui.Attachment{ID: "agenda", Name: "Work & home.md", MediaType: "text/markdown", Size: len(previewText), Destination: "/agenda"}
	removed := false
	ui, err := nativeui.NewWithExtensions("/", []extension.Definition{media.Definition()},
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			s := nativeui.Screen{Title: "Editor", Requires: []nativeui.Requirement{{Capability: nativeui.Capability(media.Name)}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text", Value: "Saved"}},
					Draft: &nativeui.Draft{Key: "editor"}}}
			if removed {
				return s, nil
			}
			block, err := media.Block("files", media.Content{Attachments: []nativeui.Attachment{agenda}})
			s.Images = []nativeui.Image{photo}
			s.Components = []extension.Component{block}
			return s, err
		}},
		nativeui.Route{Path: "/agenda", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			block, err := media.Block("detail", media.Content{Images: []nativeui.Image{photo},
				Preview: &nativeui.FilePreview{File: agenda, Caption: "Agenda", PreviewTitle: "Markdown source", Text: previewText}})
			return nativeui.Screen{Title: "Agenda", Components: []extension.Component{block},
				Actions: []nativeui.Action{{ID: "remove", Label: "Remove"}}}, err
		}, Actions: map[string]nativeui.Handle{"remove": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			removed = true
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
		}}},
		nativeui.Route{Path: "/photo", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			file := nativeui.Attachment{ID: photo.ID, Name: "sky.jpg", MediaType: "image/jpeg", Size: len(photo.Data), Destination: "/photo"}
			return nativeui.Screen{Title: "Photo", FilePreview: &nativeui.FilePreview{File: file}, Images: []nativeui.Image{photo}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	return App{Name: "Attachments", Root: ui.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}, drafts
}

func TestGTKMediaNegotiationAndDraft(t *testing.T) {
	app, drafts := mediaTestApp(t)
	command := app.Command
	app.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
			t.Fatal(err)
		}
		if h := cmd.Hello; h != nil {
			if !slices.Equal(h.Components, []string{media.Name}) || h.Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable ||
				h.Capabilities[nativeui.CapabilityFiles] == nativeui.SupportAvailable {
				t.Fatalf("unexpected GTK advertisement without a chooser: %+v", h)
			}
		}
		return command(payload)
	}
	s := &surface{}
	c := nativeframe.NewController(rendererFor(false), app, s, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	defer c.Shutdown()
	main := mapFrame(c.Frame(false)).Content
	if !c.Started() || len(main.Media) != 2 || len(main.Media[0].Images) != 1 || len(main.Media[1].Files) != 1 {
		t.Fatalf("missing screen or component media: %v", s.alerts)
	}
	file := main.Media[1].Files[0]
	if !file.Linked || file.Key != "component/files/file/agenda" || file.Name != "Work & home.md" || file.Icon != nativeui.IconFile {
		t.Fatalf("attachment: %+v", file)
	}
	c.Edit(0, "body", "Unsaved")
	c.OpenMedia(0, main.Key, "/agenda")
	if c.Depth() != 1 {
		t.Fatal("accepted a raw route as a media key")
	}
	c.OpenMedia(0, main.Key, file.Key)
	v := mapFrame(c.Frame(false))
	if !v.Content.Busy || v.Sheet == nil || len(v.Sheet.Content.Media) != 1 {
		t.Fatal("expected an attachment sheet over the editor")
	}
	preview := v.Sheet.Content.Media[0].Preview
	if preview == nil || preview.File.Linked || preview.Text != previewText || preview.Title != "Markdown source" {
		t.Fatalf("preview: %+v", preview)
	}
	if draft, ok, err := drafts.Load(t.Context(), "editor"); err != nil || !ok || draft.Current["body"] != "Unsaved" {
		t.Fatalf("missing checkpoint before attachment opened: %v", err)
	}
	c.Action(1, "remove")
	after := mapFrame(c.Frame(false))
	if after.Sheet != nil || len(after.Content.Media) != 0 || !sameShape(main, after.Content) || after.Content.Form.Fields[0].Value != "Unsaved" {
		t.Fatal("media refresh failed to preserve the editor")
	}
	c.OpenMedia(0, main.Key, file.Key)
	if c.Depth() != 1 || len(s.alerts) > 0 {
		t.Fatalf("removed attachment remained active: %v", s.alerts)
	}
}

func TestMediaFallbacks(t *testing.T) {
	file := nativeui.Attachment{ID: "map", Name: "map.pdf", MediaType: "application/pdf", Size: 10, Destination: "/map"}
	pane := renderer.MapScreen(nativeui.Screen{Route: "/map", FilePreview: &nativeui.FilePreview{File: file},
		Components: []extension.Component{{ID: "bad", Name: media.Name, Payload: "invalid"}}})
	if len(pane.Media) != 1 || pane.Notice == "" || pane.Media[0].Preview.Notice == "" || pane.Media[0].Preview.File.Linked {
		t.Fatal("expected an inert file with fallback and omitted component notice")
	}
}
