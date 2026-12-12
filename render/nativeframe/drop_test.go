package nativeframe

import (
	"context"
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func dropTestController(t *testing.T) (*Controller, *fileTestApp, *streamRecorder, *queue) {
	t.Helper()
	route := func(path string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Files", FileDropAction: "transfer",
				Actions: []nativeui.Action{{ID: "transfer", Label: "Open"}, {ID: "sheet", Label: "Sheet"}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "text", Label: "Text"}}},
			}, nil
		}, Actions: map[string]nativeui.Handle{
			"transfer": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "transfer",
					StreamPick: &files.StreamPick{Title: "Choose file", MaxBytes: 16}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
		}, Files: map[string]nativeui.FileRespond{"transfer": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			return nativeui.Result{}, nil
		}}}
	}
	app, err := nativeui.New("/", route("/"), route("/sheet"))
	if err != nil {
		t.Fatal(err)
	}
	binding := bindFileTestApp(t, app)
	surface := &streamRecorder{}
	q := &queue{}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	renderer.FileDrop = true
	c := NewController(renderer, binding.App, surface, q.run)
	c.Start(t.TempDir())
	q.drain(t)
	return c, binding, surface, q
}

func TestFileDropRequiresTheDisplayedTarget(t *testing.T) {
	c, app, surface, q := dropTestController(t)
	pane := c.Frame(true).Panes[0]
	if pane.FileDrop == nil {
		t.Fatal("no file drop target")
	}
	c.busy = true
	if c.Frame(true).Panes[0].FileDrop != nil {
		t.Fatal("busy pane offered a drop target")
	}
	c.busy, c.asking = false, true
	if c.Frame(true).Panes[0].FileDrop != nil {
		t.Fatal("pane with a leave prompt offered a drop target")
	}
	c.asking = false

	target := *pane.FileDrop
	unexpected := func(string, nativeui.FileRequest, func(nativeui.FileResult)) {
		t.Fatal("an ineligible pane read a dropped file")
	}
	tests := []struct {
		name   string
		change func(*FileDropTarget)
	}{
		{"level", func(p *FileDropTarget) { p.level++ }},
		{"serial", func(p *FileDropTarget) { p.serial++ }},
		{"revision", func(p *FileDropTarget) { p.revision++ }},
		{"action", func(p *FileDropTarget) { p.action = "sheet" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wrong := target
			test.change(&wrong)
			c.DropFile(wrong, unexpected)
			if len(q.work) != 0 {
				t.Fatal("an ineligible target queued a drop action")
			}
		})
	}
	c.Action(0, "sheet")
	q.drain(t)
	frame := c.Frame(true)
	if frame.Sheet == nil || frame.Sheet.Pane.FileDrop == nil {
		t.Fatal("no file drop target on the sheet")
	}
	c.DropFile(target, unexpected)
	if len(q.work) != 0 {
		t.Fatal("drop started on the pane behind the sheet")
	}
	streamed := false
	c.DropFile(*frame.Sheet.Pane.FileDrop, func(id string, r nativeui.FileRequest, answer func(nativeui.FileResult)) {
		streamed = id != "" && r.StreamPick != nil
		answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
	})
	q.drain(t)
	if !streamed || len(surface.streams) != 0 || len(app.results) != 1 || app.results[0] != nativeui.EffectCancelled {
		t.Fatalf("sheet drop streamed=%t, picker calls=%d, outcomes=%v", streamed, len(surface.streams), app.results)
	}
}

func TestFileDropBlockedByUnresolvedSave(t *testing.T) {
	c, _, _, q := dropTestController(t)
	c.Edit(0, "body", "draft")
	target := c.Frame(true).Panes[0].FileDrop
	if target == nil {
		t.Fatal("ordinary draft lost its drop target")
	}
	for _, editor := range []*nativeui.EditorState{{Dirty: true, Pending: true}, {Dirty: true, Unknown: true}} {
		c.stack[0].editor = editor
		if c.Frame(true).Panes[0].FileDrop != nil {
			t.Fatalf("unresolved save offered a target: %+v", editor)
		}
		c.DropFile(*target, func(string, nativeui.FileRequest, func(nativeui.FileResult)) {
			t.Fatal("read a file during an unresolved save")
		})
		if len(q.work) != 0 {
			t.Fatal("stale target queued an import")
		}
	}
}

func TestFileDropCancelsWhenAnEditSupersedesIt(t *testing.T) {
	for _, when := range []string{"before stream", "during completion read", "before stream answer"} {
		t.Run(when, func(t *testing.T) {
			c, app, surface, q := dropTestController(t)
			target := c.Frame(true).Panes[0].FileDrop
			if target == nil {
				t.Fatal("no file drop target")
			}
			var answer func(nativeui.FileResult)
			c.DropFile(*target, func(_ string, _ nativeui.FileRequest, finish func(nativeui.FileResult)) {
				answer = finish
			})
			switch when {
			case "before stream":
				c.Edit(0, "body", "New text")
			case "during completion read":
				q.step(t) // action reply queues complete
				deliver := q.work[0]()
				q.work = q.work[1:]
				c.Edit(0, "body", "New text")
				deliver()
				if !c.filePending {
					t.Fatal("stale completion did not begin cancelling the admitted transfer")
				}
			case "before stream answer":
				q.drain(t)
				if answer == nil {
					t.Fatal("drop did not reach the selected stream")
				}
				c.Edit(0, "body", "New text")
				answer(nativeui.FileResult{Status: nativeui.EffectCompleted})
			}
			q.drain(t)
			if when != "before stream answer" && answer != nil {
				t.Fatal("drop reached the host after its source revision changed")
			}
			if len(app.results) != 1 || app.results[0] != nativeui.EffectCancelled || len(surface.streams) != 0 || c.Busy() {
				t.Fatalf("outcomes=%v, picker calls=%d, busy=%t", app.results, len(surface.streams), c.Busy())
			}
		})
	}
}
