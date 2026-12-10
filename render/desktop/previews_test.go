//go:build windows || darwin || linux

package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const previewText = "# Schedule\n<em>plain text</em>"

var previewInk = color.RGBA{37, 184, 116, 255}

func previewImageElement(t *testing.T) accElement {
	t.Helper()
	pane := nativeframe.PaneView{Media: []nativeframe.MediaView{{Images: []nativeframe.MediaImageView{{
		Key: "screen/image/park", Picture: nativeui.Image{ID: "park", Alt: "A green park"},
	}}}}}
	window := &screens{}
	snap := accScene(t, View{Content: VStack(8, window.mediaNodes(pane)...)}, image.Pt(600, 400))
	return accFind(t, snap, "pane0-media/screen/image/park", -1)
}

func TestPreviewImageAccessibility(t *testing.T) {
	if image := previewImageElement(t); image.Role != accImageRole || image.Name != "A green park" || image.Focusable {
		t.Fatalf("unlinked preview accessibility: %+v", image)
	}
}

func previewFixture(compiled bool, pdfData []byte) (nativeframe.App, error) {
	photo := image.NewRGBA(image.Rect(0, 0, 380, 150))
	draw.Draw(photo, photo.Bounds(), image.NewUniform(previewInk), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, photo); err != nil {
		return nativeframe.App{}, err
	}
	picture, err := nativeui.NewImage("park", "A green park", encoded.Bytes(), 380)
	if err != nil {
		return nativeframe.App{}, err
	}
	file := nativeui.Attachment{ID: "agenda", Name: "agenda.md", MediaType: "text/markdown", Size: len(previewText), Destination: "/agenda"}
	pdf := nativeui.Attachment{ID: "map", Name: "map.pdf", MediaType: "application/pdf", Size: 42, Destination: "/map"}
	if len(pdfData) != 0 {
		pdf.Size = len(pdfData)
	}
	removed := false
	decorate := func(screen nativeui.Screen, content nativeui.Media) (nativeui.Screen, error) {
		if compiled {
			block, err := media.Block("files", content)
			screen.Components = []extension.Component{block}
			return screen, err
		}
		screen.Images, screen.Attachments, screen.FilePreview = content.Images, content.Attachments, content.Preview
		return screen, nil
	}
	var definitions []extension.Definition
	if compiled {
		definitions = []extension.Definition{media.Definition()}
	}
	app, err := nativeui.NewWithExtensions("/", definitions,
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			list := &nativeui.List{}
			for i := range 30 {
				list.Rows = append(list.Rows, nativeui.Row{ID: fmt.Sprint(i), Title: fmt.Sprintf("Note %d", i), Destination: fmt.Sprintf("/note/%d", i)})
			}
			return nativeui.Screen{Title: "Notes", List: list}, nil
		}}, nativeui.Route{Path: "/note/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			thumbnail := picture
			thumbnail.Destination = "/photo"
			content := nativeui.Media{Images: []nativeui.Image{thumbnail}, Attachments: []nativeui.Attachment{pdf}}
			if !removed {
				content.Attachments = append([]nativeui.Attachment{file}, content.Attachments...)
			}
			return decorate(nativeui.Screen{Title: "Note", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Label: "Note", Kind: "multiline", Value: "Saved body"},
			}, Draft: &nativeui.Draft{Key: "note", Title: "Keep draft?", Message: "Keep your changes?", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard"}}}, content)
		}}, nativeui.Route{Path: "/agenda", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return decorate(nativeui.Screen{Title: "Attachment", Actions: []nativeui.Action{{ID: "remove", Label: "Remove", Primary: true}}},
				nativeui.Media{Preview: &nativeui.FilePreview{File: file, Caption: "Meeting agenda", PreviewTitle: "Markdown source", Text: previewText}})
		}, Actions: map[string]nativeui.Handle{"remove": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			removed = true
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
		}}}, nativeui.Route{Path: "/map", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			preview := &nativeui.FilePreview{File: pdf}
			if len(pdfData) != 0 {
				preview.PDF = &files.Document{Name: pdf.Name, MediaType: pdf.MediaType, Data: pdfData}
			}
			return decorate(nativeui.Screen{Title: "Attachment"}, nativeui.Media{Preview: preview})
		}}, nativeui.Route{Path: "/photo", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			file := nativeui.Attachment{ID: picture.ID, Name: "park.jpg", MediaType: "image/jpeg", Size: len(picture.Data), Destination: "/photo"}
			return decorate(nativeui.Screen{Title: "Attachment"}, nativeui.Media{Preview: &nativeui.FilePreview{File: file}, Images: []nativeui.Image{picture}})
		}})
	if err != nil {
		return nativeframe.App{}, err
	}
	var runtime *nativeui.Runtime
	return nativeframe.App{Name: "Attachment fixture", ID: "dev.example.attachment", Root: app.Root, Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err == nil {
				runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
			}
			return err
		},
		Command: func(payload string) (string, error) { return runtime.CommandJSON(context.Background(), payload) },
	}, nil
}

func TestScreensAttachmentCardsKeepTheEditor(t *testing.T) {
	for _, compiled := range []bool{false, true} {
		group := "screen"
		if compiled {
			group = "component/files"
		}
		t.Run(group, func(t *testing.T) {
			app, err := previewFixture(compiled, nil)
			if err != nil {
				t.Fatal(err)
			}
			w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
			t.Cleanup(func() { _ = w.controller.Shutdown() })
			window, err := newGPUWindow(t.Context(), w.view)
			if err != nil {
				t.Fatal(err)
			}
			window.scene.layout(image.Pt(1100, 680))
			w.controller.OpenRow(0, 12)
			w.controller.Edit(1, "body", "My unsaved edit")
			window.refresh()
			before, _ := w.controller.State(1)
			list, _ := window.scene.find("pane0-rows")
			body, _ := window.scene.find("pane1-field-body")
			key := "pane1-media/" + group + "/file/agenda"
			card, ok := window.scene.find(key)
			if !ok || !card.focusable() || card.controlBox() != card.box {
				t.Fatalf("attachment card is missing or not fully interactive: %v", card.box)
			}
			a := accFind(t, window.scene.accSnapshot(), key, -1)
			if a.Role != accButtonRole || !a.Focusable || a.Name != "agenda.md, Markdown · 30 B" {
				t.Fatalf("attachment semantics: %+v", a)
			}
			window.scene.request(key)
			window.handleKeys(keyEvents{enter: true})
			text, ok := window.scene.find("pane2-media/" + group + "/text")
			if !ok {
				t.Fatalf("Enter did not open the text preview: %v", w.controller.Frame(true))
			}
			if field := text.node.value.(Field); !field.ReadOnly || field.Value != previewText || field.Label != "Markdown source" {
				t.Fatalf("text preview: %+v", field)
			}
			window.handleKeys(keyEvents{escape: true})
			after, _ := w.controller.State(1)
			if window.scene.focus != key || after.Instance != before.Instance || after.Values["body"] != "My unsaved edit" {
				t.Fatalf("return lost focus or editor: %s %+v", window.scene.focus, after)
			}
			if now, _ := window.scene.find("pane0-rows"); now.state != list.state || now.node.value.(Table).Selected != 12 {
				t.Fatal("return rebuilt the list viewport or changed its selection")
			}
			window.accDefaultActions().Invoke("pane1-media/" + group + "/file/map")
			fallback := false
			for _, el := range window.scene.accSnapshot().Elements {
				fallback = fallback || el.Name == "No preview is available for this file."
			}
			if !fallback {
				t.Fatal("unsupported PDF has no message")
			}
			window.handleKeys(keyEvents{escape: true})
			window.accDefaultActions().Invoke(key)
			window.accDefaultActions().Invoke("sheet-confirm")
			after, _ = w.controller.State(1)
			if _, ok := window.scene.find(key); ok || after.Instance != before.Instance || after.Values["body"] != "My unsaved edit" {
				t.Fatalf("remove left stale media or replaced the editor: %+v", after)
			}
			if now, _ := window.scene.find("pane1-field-body"); now.state != body.state {
				t.Fatal("media refresh replaced the field's control state")
			}
		})
	}
}
