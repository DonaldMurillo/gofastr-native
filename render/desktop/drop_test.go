package desktop

import (
	"context"
	"encoding/json"
	"image"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestDropRejectsInterveningDialogsAndEmptyInput(t *testing.T) {
	var admissions int
	var results []nativeui.EffectStatus
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Files", Text: "Choose a file", FileDropAction: "import",
			Actions: []nativeui.Action{{ID: "import", Label: "Open"}}}, nil
	}, Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		admissions++
		return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
	}}, Files: map[string]nativeui.FileRespond{"import": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
		return nativeui.Result{}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	binding := nativeframe.App{Name: "Files", ID: "dev.example.drop", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(wire), &command); err != nil {
				return "", err
			}
			if command.FileResult != nil {
				results = append(results, command.FileResult.Status)
			}
			return rt.CommandJSON(context.Background(), wire)
		}}
	inline := func(work func() func()) { work()() }
	dir := t.TempDir()
	w := newScreens(binding, dir, inline, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	renderer.FileDrop = true
	w.controller = nativeframe.NewController(renderer, binding, w, inline)
	w.controller.Start(dir)
	drop := w.dropFile(w.controller.Frame(true).Panes[0])
	if drop == nil {
		t.Fatal("no drop action")
	}
	workers := 0
	w.run = func(work func() func()) {
		workers++
		inline(work)
	}
	for _, guard := range []string{"presenting", "asking", "alert"} {
		t.Run(guard, func(t *testing.T) {
			switch guard {
			case "presenting":
				w.presenting = &screensPresent{}
			case "asking":
				w.asking = &screensAsk{}
			case "alert":
				w.alerts = []string{"An alert"}
			}
			defer func() { w.presenting, w.asking, w.alerts = nil, nil, nil }()
			drop("")
			if admissions != 0 || len(results) != 0 {
				t.Fatal("a drop ran under a dialog")
			}
		})
	}
	drop("")
	if admissions != 1 || workers != 0 || !slices.Equal(results, []nativeui.EffectStatus{nativeui.EffectFailed}) {
		t.Fatalf("empty drop: admissions %d, workers %d, results %v", admissions, workers, results)
	}
}

func TestSceneKeepsOnlyTheTopDialogDropArea(t *testing.T) {
	rootDrop, lowerDrop, topDrop := 0, 0, 0
	root := Heading("Files")
	root.dropFile = func(string) { rootDrop++ }
	lower := DialogLayer("lower", Dialog{Title: "Lower"}, root)
	lower.dropFile = func(string) { lowerDrop++ }
	top := DialogLayer("top", Dialog{Title: "Top"}, lower)
	top.dropFile = func(string) { topDrop++ }
	var s scene
	if err := s.set(top); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(800, 600))
	if len(s.fileDrops) != 1 {
		t.Fatalf("laid out %d drop areas, want only the top dialog", len(s.fileDrops))
	}
	s.fileDrops[0].drop("")
	if rootDrop != 0 || lowerDrop != 0 || topDrop != 1 {
		t.Fatalf("drop reached root=%d, lower=%d, top=%d", rootDrop, lowerDrop, topDrop)
	}
}

func TestDropImportRejectsDirectoryAndOversizeBeforeOpening(t *testing.T) {
	dir := t.TempDir()
	large := filepath.Join(dir, "large.txt")
	if err := os.WriteFile(large, []byte("oversized"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, large} {
		if err := importStream(t.Name(), path, dir, 4, func(string) (*os.File, error) {
			t.Fatal("an unsuitable input was opened")
			return nil, nil
		}); err == nil {
			t.Fatal("accepted an unsuitable input")
		}
	}
}

func TestDropImportRejectsGrowthBeforeWritingTheChunk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "growing.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := t.Name()
	filebridge.ClaimImport(id, 3, func(string, string) error {
		return os.Truncate(path, 4)
	})
	defer filebridge.Release(id)
	if err := importStream(id, path, dir, 3, os.Open); err == nil || err.Error() != "input file changed size" {
		t.Fatalf("unexpected result for a file that grew during import: %v", err)
	}
}
