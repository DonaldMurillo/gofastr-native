package nativeframe

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

// streamRecorder keeps each stream it is asked to run and answers it
// with outcome when set.
type streamRecorder struct {
	recorder
	streams []streamCall
	outcome func(id string) nativeui.FileResult
}

type streamCall struct {
	id      string
	request nativeui.FileRequest
}

func (r *streamRecorder) StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
	r.streams = append(r.streams, streamCall{id, request})
	if r.outcome != nil {
		answer(r.outcome(id))
	}
}

func TestHelloAdvertisesStreamsOnlyWithAChooser(t *testing.T) {
	for _, test := range []struct {
		name      string
		surface   Surface
		files     nativeui.Support
		multiPick bool
		want      []string
	}{
		{"stream surface with files", &streamRecorder{}, nativeui.SupportAvailable, false, []string{nativeui.FileStreamOperation}},
		{"stream surface with multi-file picker", &streamRecorder{}, nativeui.SupportAvailable, true, []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation}},
		{"stream surface without files", &streamRecorder{}, nativeui.SupportUnavailable, true, nil},
		{"stream surface with fallback files", &streamRecorder{}, nativeui.SupportFallback, true, nil},
		{"plain surface with files", &recorder{}, nativeui.SupportAvailable, true, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.New(t)
			var hello *nativeui.Hello
			app := appOf(f)
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				if command.Kind == "hello" {
					hello = command.Hello
				}
				return f.Command(payload)
			}
			renderer := testRenderer
			renderer.MultiFilePick = test.multiPick
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			if test.files != nativeui.SupportUnavailable {
				renderer.Capabilities[nativeui.CapabilityFiles] = test.files
			}
			NewController(renderer, app, test.surface, inline).Start(t.TempDir())
			if hello == nil {
				t.Fatal("no hello was sent")
			}
			if advertised := hello.Operations[nativeui.CapabilityFiles]; !slices.Equal(advertised, test.want) {
				t.Fatalf("advertised file operations %v, want %v", advertised, test.want)
			}
		})
	}
}

func TestHelloDowngradesLegacyRuntimeRejectingOperations(t *testing.T) {
	f := framefixture.New(t)
	var hellos []*nativeui.Hello
	app := appOf(f)
	app.Command = func(payload string) (string, error) {
		var command nativeui.Command
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			t.Fatal(err)
		}
		if command.Kind == "hello" {
			hellos = append(hellos, command.Hello)
			if len(command.Hello.Operations) > 0 {
				return "", errors.New("nativeui: invalid command")
			}
		}
		return f.Command(payload)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	c := NewController(renderer, app, &streamRecorder{}, inline)
	c.Start(t.TempDir())
	if !c.Started() {
		t.Fatal("controller did not start after legacy hello downgrade")
	}
	if len(hellos) != 2 || !slices.Equal(hellos[0].Operations[nativeui.CapabilityFiles], []string{nativeui.FileStreamOperation}) || len(hellos[1].Operations) != 0 {
		t.Fatalf("hello sequence = %+v", hellos)
	}
}

func TestHelloDoesNotDowngradeAfterLosingReply(t *testing.T) {
	f := framefixture.New(t)
	app := appOf(f)
	var hellos, opens int
	lostReply := errors.New("hello reply was lost")
	app.Command = func(payload string) (string, error) {
		var command nativeui.Command
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			t.Fatal(err)
		}
		switch command.Kind {
		case "hello":
			hellos++
			if hellos == 1 {
				raw, err := f.Command(payload)
				var admitted nativeui.Reply
				if err != nil || json.Unmarshal([]byte(raw), &admitted) != nil || admitted.Connection == "" || admitted.Error != nil {
					t.Fatalf("runtime did not accept the first hello: %v %s", err, raw)
				}
				if len(command.Hello.Operations) == 0 {
					t.Fatal("the first hello omitted operations")
				}
				return "", lostReply
			}
		case "open":
			opens++
		}
		return f.Command(payload)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	if err := app.Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Stop() })
	c := NewController(renderer, app, &streamRecorder{}, inline)
	var readyErr error
	c.Connect(app.Root(), func(err error) { readyErr = err })
	if readyErr == nil || readyErr.Error() != lostReply.Error() || hellos != 1 || opens != 0 || c.Started() {
		t.Fatalf("lost hello reply: error=%v, hellos=%d, opens=%d, started=%t", readyErr, hellos, opens, c.Started())
	}
}
