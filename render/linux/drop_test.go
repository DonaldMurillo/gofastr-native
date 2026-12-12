package linux

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestDropPath(t *testing.T) {
	for _, list := range []string{"file:///docs/a%20b.txt", "# File\r\nfile://localhost/docs/a%20b.txt\r\n", "file://LOCALHOST/docs/a%20b.txt"} {
		if got := dropPath(list); got != "/docs/a b.txt" {
			t.Errorf("decoded %q as %q", list, got)
		}
	}
	for _, list := range []string{"", "# empty", "file:///a\r\nfile:///b", "file:///a\nhttps://example.org",
		"file:///a\x00file:///b", "https://example.org/a", "smb://host/a", "file://remote/a", "file://user@localhost/a",
		"file://localho%C5%BFt/docs/a.txt", "file://localho\u017ft/docs/a.txt",
		"file:///a?b", "file:///a#b", "file:relative", "file:////host/share", "file:///../b", "file:///a/%2E%2e/b",
		"file:///a%2fb", "file:///a%00b", "file:///a%0ab", "file:///%ff", "file:///a%", "file:///", "file:///" + strings.Repeat("x", maxDropURIBytes)} {
		if got := dropPath(list); got != "" {
			t.Errorf("accepted %q as %q", list, got)
		}
	}
}

type dropFixture struct {
	App
	commands        []nativeui.Command
	outcomes        []nativeui.EffectStatus
	contents, draft string
	info            files.StreamInfo
	holdComplete    bool
	held            string
	lastReply       nativeui.Reply
}

func newDropFixture(t *testing.T) *dropFixture {
	t.Helper()
	f := &dropFixture{}
	route := func(path, action string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Drop", FileDropAction: action,
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}},
				Actions: []nativeui.Action{{ID: "import", Label: "Open"}, {ID: "sheet", Label: "Sheet"}, {ID: "next", Label: "Next"},
					{ID: "save", Label: "Save", Commit: true}}}, nil
		}, Actions: map[string]nativeui.Handle{
			"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{}, errors.New("save failed")
			},
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "import",
					StreamPick: &files.StreamPick{Title: "Open", Extensions: []string{".txt"}, MaxBytes: 8}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
			"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/other"}}, nil
			},
		}, Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
			if result.Handle == nil {
				return nativeui.Result{}, nil
			}
			defer result.Handle.Close()
			r, err := result.Handle.Open()
			if err != nil {
				return nativeui.Result{}, err
			}
			defer r.Close()
			data, err := io.ReadAll(r)
			f.contents, f.draft, f.info = string(data), req.Values["body"], result.Handle.Info()
			return nativeui.Result{}, err
		}}}
	}
	app, err := nativeui.New("/", route("/", "import"), route("/sheet", "import"), route("/other", ""))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.App = App{Name: "Drop", ID: "dev.gofastr.drop", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			f.commands = append(f.commands, cmd)
			if cmd.Kind == "complete" && f.holdComplete {
				f.holdComplete, f.held = false, payload
				return "", errors.New("completion not delivered")
			}
			if cmd.Kind == "file-result" {
				f.outcomes = append(f.outcomes, cmd.FileResult.Status)
			}
			reply, err := rt.CommandJSON(t.Context(), payload)
			f.lastReply = nativeui.Reply{}
			if err == nil {
				err = json.Unmarshal([]byte(reply), &f.lastReply)
			}
			if strings.Contains(payload+reply, "private-drop-") {
				t.Error("drop path appeared on the wire")
			}
			return reply, err
		}}
	return f
}

func dropInput(t *testing.T, suffix, data string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "private-drop-input"+suffix)
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestFileDropAdmissionAndStream(t *testing.T) {
	f := newDropFixture(t)
	owner := fileOwner{id: 1}
	m := newFileManager(fileHost{dir: t.TempDir(), activeOwner: func() (fileOwner, bool) { return owner, true }, run: func(fn func()) { fn() }})
	defer m.closeAll()
	c := nativeframe.NewController(rendererFor(true), f.App, newFileSurface(&surface{}, m), func(work func() func()) { work()() })
	c.Start(m.host.dir)
	defer c.Shutdown()
	target := func() nativeframe.FileDropTarget {
		t.Helper()
		p := dropTarget(c.Frame(false), owner.sheet)
		if p == nil {
			t.Fatal("missing target")
		}
		return *p
	}
	drop := fileDrop{owner: owner, path: dropInput(t, ".txt", "12345678")}
	stale := target()
	c.Edit(0, "body", "unsaved")
	before := len(f.commands)
	if m.dropFile(c, stale, drop) || len(f.commands) != before {
		t.Fatal("stale draft revision started an action")
	}
	if !m.dropFile(c, target(), drop) || f.contents != "12345678" || f.info.Size != 8 || f.info.Name != filepath.Base(drop.path) ||
		!strings.HasPrefix(f.info.MediaType, "text/plain") || f.draft != "unsaved" {
		t.Fatalf("drop contents=%q info=%+v draft=%q outcomes=%v", f.contents, f.info, f.draft, f.outcomes)
	}
	if state, ok := c.State(0); !ok || !state.Dirty || state.Values["body"] != "unsaved" {
		t.Fatal("import discarded the dirty draft")
	}
	cmd := f.commands[before:]
	if len(cmd) < 4 || cmd[0].Kind != "action" || !cmd[0].FileDrop || cmd[0].Action != "import" || cmd[0].Revision == 0 ||
		cmd[1].Kind != "complete" || cmd[1].RequestID != cmd[0].RequestID ||
		cmd[2].Kind != "file-result" || cmd[2].FileID == "" || cmd[2].FileResult.File != nil || cmd[2].FileResult.Status != nativeui.EffectCompleted ||
		cmd[3].Kind != "complete" || cmd[3].RequestID != cmd[2].RequestID {
		t.Fatalf("unexpected drop protocol: %+v", cmd)
	}
	for _, name := range []string{dropInput(t, ".txt", "123456789"), dropInput(t, ".bin", "wrong"), t.TempDir(), filepath.Join(t.TempDir(), "missing.txt")} {
		n := len(f.outcomes)
		if !m.dropFile(c, target(), fileDrop{owner: owner, path: name}) || len(f.outcomes) != n+1 || f.outcomes[n] != nativeui.EffectFailed || c.Busy() || m.active != nil {
			t.Fatalf("invalid input failed to settle: %v", f.outcomes)
		}
	}
	// Pause before the worker opens its input, then lose the owner.
	var copyFile func()
	m.host.run = func(run func()) { copyFile = run }
	active := target()
	if !m.dropFile(c, active, drop) || copyFile == nil {
		t.Fatal("drop did not schedule the file worker")
	}
	if !c.Busy() || m.dropFile(c, active, drop) {
		t.Error("second drop admitted while copying")
	}
	m.ownerLost(owner)
	copyFile()
	if c.Busy() || m.active != nil || f.outcomes[len(f.outcomes)-1] != nativeui.EffectCancelled {
		t.Fatalf("owner loss did not cancel the import: %v", f.outcomes)
	}
	m.host.run = func(run func()) { run() }
	c.Edit(0, "body", "")
	main := target()
	c.Action(0, "sheet")
	if c.Frame(false).Sheet == nil {
		t.Fatalf("sheet action failed: %+v", c.Frame(false))
	}
	owner = fileOwner{sheet: true, id: 2}
	if m.dropFile(c, main, drop) {
		t.Fatal("covered pane accepted a drop")
	}
	drop.owner = owner
	if !m.dropFile(c, target(), drop) || f.outcomes[len(f.outcomes)-1] != nativeui.EffectCompleted {
		t.Fatal("sheet drop failed")
	}
	sheet := target()
	c.Action(1, "next")
	if dropTarget(c.Frame(false), true) != nil || m.dropFile(c, sheet, drop) {
		t.Fatal("undeclared screen accepted a drop")
	}
}
