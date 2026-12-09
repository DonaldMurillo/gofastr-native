package nativeframe

import (
	"encoding/json"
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
		name    string
		surface Surface
		files   nativeui.Support
		stream  bool
	}{
		{"stream surface with files", &streamRecorder{}, nativeui.SupportAvailable, true},
		{"stream surface without files", &streamRecorder{}, nativeui.SupportUnavailable, false},
		{"stream surface with fallback files", &streamRecorder{}, nativeui.SupportFallback, false},
		{"plain surface with files", &recorder{}, nativeui.SupportAvailable, false},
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
			renderer.Capabilities = maps.Clone(renderer.Capabilities)
			if test.files != nativeui.SupportUnavailable {
				renderer.Capabilities[nativeui.CapabilityFiles] = test.files
			}
			NewController(renderer, app, test.surface, inline).Start(t.TempDir())
			if hello == nil {
				t.Fatal("no hello was sent")
			}
			advertised := slices.Contains(hello.Operations[nativeui.CapabilityFiles], nativeui.FileStreamOperation)
			if advertised != test.stream {
				t.Fatalf("stream advertised %t, want %t: %+v", advertised, test.stream, hello.Operations)
			}
		})
	}
}
