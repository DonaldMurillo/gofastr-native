package nativeframe

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestMapMediaRequiresPDFPreviewCapability(t *testing.T) {
	pdf := files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
	screen := nativeui.Screen{Route: "/", FilePreview: &nativeui.FilePreview{
		File: nativeui.Attachment{ID: "sample", Name: pdf.Name, MediaType: pdf.MediaType, Size: len(pdf.Data)},
		PDF:  &pdf,
	}}
	for _, support := range []nativeui.Support{"", nativeui.SupportAvailable} {
		renderer := Renderer{MediaComponent: media.Name, Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityPDFPreview: support,
		}}
		pane := renderer.MapScreen(screen)
		if len(pane.Media) != 1 || pane.Media[0].Preview == nil {
			t.Fatal("preview metadata disappeared")
		}
		got := pane.Media[0].Preview
		if support == nativeui.SupportAvailable {
			if got.PDF != &pdf || got.Notice != "" {
				t.Fatalf("PDF capability did not expose the document: %+v", got)
			}
		} else if got.PDF != nil || got.Notice == "" {
			t.Fatalf("expected PDF fallback without the document: %+v", got)
		}
	}
}

func TestMapScreenReportsOmittedMedia(t *testing.T) {
	for _, test := range []struct {
		name     string
		renderer Renderer
		screen   nativeui.Screen
	}{
		{"renderer without media", Renderer{}, nativeui.Screen{Title: "Editor", Attachments: []nativeui.Attachment{mediaTestFile("note")}}},
		{"invalid compiled media", Renderer{MediaComponent: media.Name}, nativeui.Screen{Title: "Editor", Components: []extension.Component{{
			ID: "files", Name: media.Name, Payload: `{"images":[{"id":"preview","alt":"Note","width":1,"height":1,"data":"AA=="}]}`,
		}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pane := test.renderer.MapScreen(test.screen)
			if len(pane.Media) != 0 || !strings.Contains(pane.Notice, "not shown in this window") {
				t.Fatalf("omitted media was presented or had no notice: %+v", pane)
			}
		})
	}
}

func TestRefreshMediaChecksScreenIdentity(t *testing.T) {
	for _, test := range []struct {
		name, replyRoute, wantFile string
		closed                     bool
	}{
		{"current", "/", "new", false},
		{"other route", "/other", "old", false},
		{"closed", "/", "old", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			q := &queue{}
			renderer := Renderer{MediaComponent: media.Name}
			screen := nativeui.Screen{Route: "/", Attachments: []nativeui.Attachment{mediaTestFile("old")}}
			s := &session{instance: "editor", screen: screen, media: renderer.mapMedia(screen)}
			app := App{Command: func(payload string) (string, error) {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				if command.Kind != "render-media" || command.Instance != s.instance {
					t.Fatalf("unexpected read: %+v", command)
				}
				encoded, err := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Screen: &nativeui.Screen{
					Route: test.replyRoute, Attachments: []nativeui.Attachment{mediaTestFile("new")},
				}})
				return string(encoded), err
			}}
			c := NewController(renderer, app, &recorder{}, q.run)
			completed := false
			c.refreshMedia(s, func() { completed = true })
			s.closed = test.closed
			q.drain(t)
			if !completed || len(s.media.groups) != 1 || len(s.media.groups[0].Files) != 1 || s.media.groups[0].Files[0].Name != test.wantFile+".txt" {
				t.Fatalf("refresh completed = %v, media = %+v, want %s", completed, s.media, test.wantFile)
			}
		})
	}
}

func TestOpenMediaRefusesIneligiblePresses(t *testing.T) {
	for _, name := range []string{"stale pane", "busy", "asking", "pending save", "unconfirmed save", "behind sheet"} {
		t.Run(name, func(t *testing.T) {
			c, q, _ := mediaTestController(t, true)
			s := c.at(0)
			pane := fmt.Sprint(s.serial)
			switch name {
			case "stale pane":
				pane = fmt.Sprint(s.serial - 1)
			case "busy":
				c.busy = true
			case "asking":
				c.asking = true
			case "pending save":
				s.editor.Pending = true
			case "unconfirmed save":
				s.editor.Unknown = true
			case "behind sheet":
				c.OpenMedia(0, pane, "screen/file/other")
				q.drain(t)
				if sheet := c.at(1); sheet == nil || sheet.screen.Route != "/other" || c.sheetAt != 1 {
					t.Fatal("the first attachment sheet did not open")
				}
			}
			c.OpenMedia(0, pane, "screen/file/note")
			if len(q.work) != 0 {
				t.Fatal("the press started a checkpoint or opened a sheet")
			}
		})
	}
}

func TestOpenMediaCheckpointsDirtyEditorBeforeShowingSheet(t *testing.T) {
	for _, name := range []string{"stored draft", "no draft storage", "newer typing", "closed before reply", "checkpoint reports pending", "checkpoint reports unknown"} {
		t.Run(name, func(t *testing.T) {
			c, q, drafts := mediaTestController(t, name != "no draft storage")
			s := c.at(0)
			if name == "checkpoint reports pending" || name == "checkpoint reports unknown" {
				// The editor looked settled when pressed. The checkpoint
				// can observe a save the window has not heard about yet.
				command := c.app.Command
				c.app.Command = func(payload string) (string, error) {
					raw, err := command(payload)
					if err != nil {
						return "", err
					}
					var reply nativeui.Reply
					if err := json.Unmarshal([]byte(raw), &reply); err != nil {
						return "", err
					}
					if reply.Editor != nil {
						reply.Editor.Pending = name == "checkpoint reports pending"
						reply.Editor.Unknown = name == "checkpoint reports unknown"
					}
					encoded, err := json.Marshal(reply)
					return string(encoded), err
				}
			}
			c.Edit(0, "body", "First edit")
			if name == "stored draft" {
				// A read-only refresh keeps the displayed key when the session changes.
				c.serial++
				s.serial = c.serial
			}
			c.OpenMedia(0, c.Frame(false).Panes[0].Key, "screen/file/note")
			if len(q.work) != 1 || c.Depth() != 1 {
				t.Fatalf("expected one checkpoint with no sheet, got %d calls and depth %d", len(q.work), c.Depth())
			}
			if name == "newer typing" {
				c.Edit(0, "body", "Newer edit")
			}
			if name == "closed before reply" {
				// The backend accepts the checkpoint, then the controller
				// closes the pane before processing the queued reply.
				work := q.work[0]
				q.work = q.work[1:]
				reply := work()
				c.closeSession(s)
				reply()
				if len(q.work) != 1 {
					t.Fatal("the checkpoint reply opened a sheet for a closed editor")
				}
			}
			q.drain(t)
			if name == "stored draft" {
				snapshot, found, err := drafts.Load(t.Context(), "media-draft")
				if err != nil || !found || snapshot.Current["body"] != "First edit" || !s.editor.DraftStored {
					t.Fatalf("attachment opening did not store the draft: %v, found %v, error %v", snapshot, found, err)
				}
				if c.at(0) != s || c.sheetAt != 1 || c.at(1) == nil || c.at(1).screen.Route != "/note" {
					t.Fatal("checkpoint should open a sheet over the same editor")
				}
			} else if c.Depth() != 1 || c.sheetAt >= 0 || c.busy {
				t.Fatalf("refused checkpoint replaced the pane or left it busy, depth %d, sheet %d", c.Depth(), c.sheetAt)
			}
			if name == "newer typing" && s.values["body"] != "Newer edit" {
				t.Fatal("checkpoint overwrote newer typing")
			}
		})
	}
}

func mediaTestFile(id string) nativeui.Attachment {
	return nativeui.Attachment{ID: id, Name: id + ".txt", MediaType: "text/plain", Size: 4, Destination: "/" + id}
}

func mediaTestController(t *testing.T, storeDraft bool) (*Controller, *queue, behavior.DraftStore) {
	t.Helper()
	detail := func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Attachment", Text: "Preview"}, nil
	}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Editor", Attachments: []nativeui.Attachment{mediaTestFile("note"), mediaTestFile("other")},
			Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text", Value: "Saved"}},
				Draft: &nativeui.Draft{Key: "media-draft"}}}, nil
	}}, nativeui.Route{Path: "/note", Screen: detail}, nativeui.Route{Path: "/other", Screen: detail})
	if err != nil {
		t.Fatal(err)
	}
	options := nativeui.RuntimeOptions{}
	if storeDraft {
		options.Drafts, err = behavior.NewFileDraftStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	}
	runtime, err := nativeui.NewRuntime(app, options)
	if err != nil {
		t.Fatal(err)
	}
	binding := App{Name: "Attachments", ID: "dev.example.attachments", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) }}
	renderer := testRenderer
	renderer.MediaComponent = media.Name
	q := &queue{}
	c := NewController(renderer, binding, &recorder{}, q.run)
	c.Start(t.TempDir())
	q.drain(t)
	if !c.Started() || c.Depth() != 1 || c.at(0).editor == nil {
		t.Fatalf("editor did not open: %+v", c.Frame(true))
	}
	return c, q, options.Drafts
}
