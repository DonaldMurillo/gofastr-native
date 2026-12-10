package nativeframe

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

type serviceSurface struct {
	streamRecorder
	services DesktopServices
}

func (s *serviceSurface) DesktopServices() DesktopServices { return s.services }

func TestServiceDiscoveryAndUnsupportedResult(t *testing.T) {
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var hello *nativeui.Hello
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
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	surface := &serviceSurface{services: DesktopServices{WriteClipboard: func(string) bool { return true }}}
	c := NewController(renderer, app, surface, inline)
	c.Start(t.TempDir())
	if hello == nil || hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardWrite}) ||
		!slices.Equal(hello.Operations[nativeui.CapabilityFiles], []string{nativeui.FileStreamOperation}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilityOpenURL]) != 0 ||
		hello.Capabilities[nativeui.CapabilitySharing] == nativeui.SupportAvailable {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	c.Action(0, "open")
	c.Action(0, "copy")
	if len(f.Calls) != 2 || f.Calls[0].Outcome.Status != nativeui.EffectUnsupported || f.Calls[1].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("outcomes and foreground ownership: %+v", f.Calls)
	}
}

func TestServiceReportsHostFailures(t *testing.T) {
	for _, test := range []struct{ action, message string }{
		{"copy", "Could not write to the clipboard."},
		{"open", "Could not hand off the link."},
	} {
		t.Run(test.action, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
			fail := func(string) bool { return false }
			surface := &serviceSurface{services: DesktopServices{WriteClipboard: fail, OpenURL: fail}}
			c := NewController(testRenderer, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})

			c.Action(0, test.action)
			if len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectFailed {
				t.Fatalf("expected one failed continuation, got %+v", f.Calls)
			}
			if status := c.Frame(true).Status; status != test.message {
				t.Fatalf("window status %q, want %q", status, test.message)
			}
		})
	}
}

func TestServiceUsesAdmittedInputAndSettlesOnce(t *testing.T) {
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root}
	var c *Controller
	var actionID string
	var results []nativeui.Command
	var completions int
	app.Command = func(payload string) (string, error) {
		var command nativeui.Command
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			t.Fatal(err)
		}
		reply, err := f.Command(payload)
		switch {
		case command.Kind == "action":
			actionID = command.RequestID
		case command.Kind == "complete" && command.RequestID == actionID:
			c.Edit(0, "body", "edited after admission")
		case command.Kind == "service-result":
			results = append(results, command)
			return "", errors.New("lost service-result acknowledgement")
		case command.Kind == "complete" && len(results) > 0 && command.RequestID == results[0].RequestID:
			completions++
			if completions == 1 {
				c.Edit(0, "body", "latest draft")
			}
		}
		return reply, err
	}
	var writes []string
	surface := &serviceSurface{services: DesktopServices{WriteClipboard: func(text string) bool {
		writes = append(writes, text)
		c.Close(func() { t.Error("close interrupted service settlement") })
		return true
	}}}
	dir := t.TempDir()
	c = NewController(testRenderer, app, surface, inline)
	c.Start(dir)
	initial, _ := c.State(0)
	if len(writes) != 0 || len(f.Calls) != 0 {
		t.Fatal("opening the editor performed a service")
	}
	c.Edit(0, "body", "text to copy")
	c.Action(0, "copy")
	state, _ := c.State(0)
	if c.Busy() || state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "latest draft" {
		t.Fatalf("editor after settlement: %+v", state)
	}
	if !slices.Equal(writes, []string{"text to copy"}) || len(f.Calls) != 1 || len(results) != 1 || completions != 2 {
		t.Fatalf("writes %q, continuations %d, result commands %d, completion reads %d", writes, len(f.Calls), len(results), completions)
	}
	call, result := f.Calls[0], results[0]
	if result.RequestID == actionID || result.ServiceID == "" || result.ServiceID == "copy" || result.Revision != 2 ||
		call.Request.ServiceValues["body"] != "text to copy" || call.Request.Values["body"] != "edited after admission" ||
		call.Outcome.Status != nativeui.EffectCompleted || c.Frame(true).Status != "Copied to the clipboard." {
		t.Fatalf("result command %+v, continuation %+v, status %q", result, call, c.Frame(true).Status)
	}
	c.service(c.at(0), state.Values, result.ServiceID, *call.Request.Service)
	if len(writes) != 1 || len(results) != 1 {
		t.Fatal("replayed opaque service ID dispatched again")
	}
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	c = NewController(testRenderer, app, surface, inline)
	c.Start(dir)
	state, _ = c.State(0)
	if !state.Dirty || state.Values["body"] != "latest draft" {
		t.Fatalf("reopened draft: %+v", state)
	}
}

func TestServiceSettlementAfterInvalidEdit(t *testing.T) {
	for _, correctInFlight := range []bool{false, true} {
		name := "after validation"
		if correctInFlight {
			name = "while validation is in flight"
		}
		t.Run(name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root}
			const correctedURL = "https://example.org/corrected"
			var c *Controller
			var actionID string
			var results []nativeui.Command
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				encoded, err := f.Command(payload)
				switch {
				case command.Kind == "action" && command.Action == "copy":
					actionID = command.RequestID
				case command.Kind == "complete" && command.RequestID == actionID:
					c.Edit(0, "url", "")
				case command.Kind == "service-result" && len(f.Calls) == 0:
					var reply nativeui.Reply
					if err == nil {
						err = json.Unmarshal([]byte(encoded), &reply)
					}
					if err != nil || reply.Error == nil || reply.Error.Code != "validation" || reply.Error.Fields["url"] == "" {
						t.Fatalf("expected URL validation before continuation, got %+v, %v", reply, err)
					}
					if correctInFlight {
						c.Edit(0, "url", correctedURL)
					}
				}
				if command.Kind == "service-result" {
					results = append(results, command)
				}
				return encoded, err
			}
			var writes, urls []string
			surface := &serviceSurface{services: DesktopServices{
				WriteClipboard: func(text string) bool { writes = append(writes, text); return true },
				OpenURL:        func(url string) bool { urls = append(urls, url); return true },
			}}
			c = NewController(testRenderer, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			c.Action(0, "copy")
			if !correctInFlight {
				if !c.Busy() || len(results) != 1 || len(f.Calls) != 0 || c.Frame(true).Panes[0].Form.Fields[1].Error == "" {
					t.Fatalf("expected a field error and a deferred continuation, got %d results and %d continuations", len(results), len(f.Calls))
				}
				c.Action(0, "open")
				c.Close(func() { t.Error("close interrupted service settlement") })
				c.Edit(0, "url", correctedURL)
			}
			surface.fire()
			if !slices.Equal(writes, []string{"saved text"}) || len(results) != 2 || len(f.Calls) != 1 {
				t.Fatalf("writes %q, result commands %d, continuations %d", writes, len(results), len(f.Calls))
			}
			first, retry := results[0], results[1]
			call := f.Calls[0]
			if first.ServiceID == "" || first.ServiceID != retry.ServiceID || first.RequestID == retry.RequestID ||
				first.Values["url"] != "" || retry.Values["url"] != correctedURL ||
				first.ServiceResult.Status != nativeui.EffectCompleted || !reflect.DeepEqual(first.ServiceResult, retry.ServiceResult) ||
				call.Request.Values["url"] != correctedURL || call.Request.ServiceValues["url"] == correctedURL {
				t.Fatalf("first result %+v, retry %+v, continuation %+v", first, retry, call)
			}
			state, _ := c.State(0)
			if c.Busy() || !state.Dirty || !c.at(0).editor.DraftStored || state.Values["url"] != correctedURL ||
				c.Frame(true).Status != "Copied to the clipboard." || c.Frame(true).Panes[0].Form.Fields[1].Error != "" {
				t.Fatalf("editor after settlement: %+v, status %q", state, c.Frame(true).Status)
			}
			c.Action(0, "open")
			if !slices.Equal(urls, []string{correctedURL}) || len(f.Calls) != 2 {
				t.Fatalf("the next service could not run, URLs %q, continuations %d", urls, len(f.Calls))
			}
		})
	}
}

func TestServiceRejectsInvalidRequestsBeforeHandlers(t *testing.T) {
	unreachable := func(value string) bool { t.Errorf("platform received %q", value); return true }
	services := DesktopServices{WriteClipboard: unreachable, OpenURL: unreachable}
	for _, request := range []nativeui.ServiceRequest{
		{ID: "open", OpenURL: &links.Open{URL: "file:///example"}},
		{ID: "open", OpenURL: &links.Open{URL: "https://example.org/path\\other"}},
		{ID: "open", OpenURL: &links.Open{URL: "https://user@example.org"}},
		{ID: "copy", Clipboard: &sharing.Clipboard{Text: "bad\x00text"}},
		{ID: "both", Clipboard: &sharing.Clipboard{}, OpenURL: &links.Open{URL: "https://example.org"}},
	} {
		if outcome := services.perform(request); outcome.Status != nativeui.EffectFailed {
			t.Errorf("invalid service reported %+v", outcome)
		}
	}
}
