package nativeframe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

type serviceSurface struct {
	streamRecorder
	services DesktopServices
}

func (s *serviceSurface) DesktopServices() DesktopServices { return s.services }

func serviceApp(f *framefixture.Services) App {
	return App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
}

func captureHello(t *testing.T, f *framefixture.Services) (App, **nativeui.Hello) {
	t.Helper()
	var hello *nativeui.Hello
	app := serviceApp(f)
	app.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &cmd))
		if cmd.Kind == "hello" {
			hello = cmd.Hello
		}
		return f.Command(payload)
	}
	return app, &hello
}

func startServiceCtrl(t *testing.T, r Renderer, app App, surface *serviceSurface, dir string) *Controller {
	t.Helper()
	c := NewController(r, app, surface, inline)
	c.Start(dir)
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return c
}

func TestServiceDiscoveryAndUnsupportedResult(t *testing.T) {
	f := framefixture.NewServices(t)
	app, helloPtr := captureHello(t, f)
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	surface := &serviceSurface{services: DesktopServices{WriteClipboard: func(string) bool { return true }}}
	c := NewController(renderer, app, surface, inline)
	c.Start(t.TempDir())
	hello := *helloPtr
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardWrite}) ||
		!slices.Equal(hello.Operations[nativeui.CapabilityFiles], []string{nativeui.FileStreamOperation}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilityOpenURL]) != 0 ||
		hello.Capabilities[nativeui.CapabilitySharing] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilitySharing]) != 0,
		"unexpected hello: %+v", hello)
	c.Action(0, "open")
	c.Action(0, "read")
	mustErrIf(t, c.Frame(true).Panes[0].Form.Status != "This window cannot read the clipboard." || len(f.Calls) != 1, "a read was issued to a write-only host")
	c.Action(0, "copy")
	mustErrIf(t, len(f.Calls) != 2 || f.Calls[0].Outcome.Status != nativeui.EffectUnsupported || f.Calls[1].Outcome.Status != nativeui.EffectCompleted,
		"outcomes and foreground ownership: %+v", f.Calls)
}

func TestClipboardReadHostOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome nativeui.ServiceResult
		want    nativeui.EffectStatus
		message string
	}{
		{"bounded", nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: strings.Repeat("é", sharing.MaxTextBytes/2)}, Message: "Read text from the clipboard."}, nativeui.EffectCompleted, "Read text from the clipboard."},
		{"empty text", nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{}, Message: "The clipboard text is empty."}, nativeui.EffectCompleted, "The clipboard text is empty."},
		{"nontext", nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard contains no text."}, nativeui.EffectFailed, "The clipboard contains no text."},
		{"owner unavailable", nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "The app window is unavailable for clipboard access."}, nativeui.EffectUnsupported, "The app window is unavailable for clipboard access."},
		{"busy", nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard is busy or unavailable."}, nativeui.EffectFailed, "The clipboard is busy or unavailable."},
		{"denied", nativeui.ServiceResult{Status: nativeui.EffectDenied, Permission: "clipboard", Message: "Clipboard access was denied."}, nativeui.EffectDenied, "Clipboard access was denied."},
		{"oversized", nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: strings.Repeat("a", sharing.MaxTextBytes+1)}}, nativeui.EffectFailed, "The clipboard returned invalid text."},
		{"NUL", nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "a\x00b"}}, nativeui.EffectFailed, "The clipboard returned invalid text."},
		{"invalid UTF-8", nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "\xff"}}, nativeui.EffectFailed, "The clipboard returned invalid text."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			reads := 0
			surface := &serviceSurface{services: DesktopServices{
				ReadClipboard:  func() nativeui.ServiceResult { reads++; return tc.outcome },
				WriteClipboard: func(string) bool { t.Error("reading the clipboard invoked a write"); return false },
			}}
			c := startServiceCtrl(t, testRenderer, serviceApp(f), surface, t.TempDir())
			initial, _ := c.State(0)
			c.Edit(0, "body", "unsaved draft")
			surface.fire()
			mustErrIf(t, reads != 0, "opening and editing the form read the clipboard")
			c.Action(0, "read")
			state, _ := c.State(0)
			if reads != 1 || len(f.Calls) != 1 || c.Busy() || state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved draft" {
				t.Fatalf("read count %d, continuation count %d, editor %+v", reads, len(f.Calls), state)
			}
			got := f.Calls[0].Outcome
			var wantClip *sharing.ClipboardResult
			if tc.want == nativeui.EffectCompleted {
				wantClip = tc.outcome.Clipboard
			}
			if got.Status != tc.want || got.Permission != tc.outcome.Permission || !reflect.DeepEqual(got.Clipboard, wantClip) || c.Frame(true).Status != tc.message {
				t.Fatalf("outcome %s, status %q", got.Status, c.Frame(true).Status)
			}
		})
	}
}

func TestClipboardReadResultRecovery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		delivered bool
	}{{"acknowledgement lost", true}, {"result lost", false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := serviceApp(f)
			var results int
			app.Command = func(payload string) (string, error) {
				var cmd nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &cmd))
				if cmd.Kind != "service-result" {
					return f.Command(payload)
				}
				results++
				if tc.delivered {
					if _, err := f.Command(payload); err != nil {
						t.Fatal(err)
					}
				}
				return "", errors.New("lost service-result response")
			}
			reads := 0
			surface := &serviceSurface{services: DesktopServices{ReadClipboard: func() nativeui.ServiceResult {
				reads++
				return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "transient clipboard sample"}, Message: "Read text from the clipboard."}
			}}}
			dir := t.TempDir()
			c := NewController(testRenderer, app, surface, inline)
			c.Start(dir)
			initial, _ := c.State(0)
			c.Edit(0, "body", "unsaved draft")
			c.Action(0, "read")
			state, _ := c.State(0)
			wantCalls, wantMessage, frame := 0, serviceUnconfirmed, c.Frame(true)
			message := frame.Panes[0].Form.Status
			if tc.delivered {
				wantCalls, wantMessage, message = 1, "Read text from the clipboard.", frame.Status
			}
			if reads != 1 || results != 1 || len(f.Calls) != wantCalls || c.Busy() || message != wantMessage {
				t.Fatalf("reads %d, result commands %d, continuation calls %d, status %q", reads, results, len(f.Calls), message)
			}
			mustErrIf(t, state.Instance != initial.Instance || state.Values["body"] != "unsaved draft" || !state.Dirty, "editor changed during recovery: %+v", state)
			mustErr(t, c.Shutdown())
			c = startServiceCtrl(t, testRenderer, app, surface, dir)
			if restored, _ := c.State(0); restored.Values["body"] != "unsaved draft" || reads != 1 {
				t.Fatal("restoring the draft copied or reread clipboard text")
			}
		})
	}
}

func TestServiceReportsHostFailures(t *testing.T) {
	for _, tc := range []struct{ action, message string }{
		{"copy", "Could not write to the clipboard."},
		{"open", "Could not hand off the link."},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := framefixture.NewServices(t)
			fail := func(string) bool { return false }
			c := startServiceCtrl(t, testRenderer, serviceApp(f), &serviceSurface{services: DesktopServices{WriteClipboard: fail, OpenURL: fail}}, t.TempDir())
			c.Action(0, tc.action)
			mustErrIf(t, len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectFailed, "expected one failed continuation, got %+v", f.Calls)
			if status := c.Frame(true).Status; status != tc.message {
				t.Fatalf("window status %q, want %q", status, tc.message)
			}
		})
	}
}

func TestServiceUsesAdmittedInputAndSettlesOnce(t *testing.T) {
	f := framefixture.NewServices(t)
	app := serviceApp(f)
	var c *Controller
	var actionID string
	var results []nativeui.Command
	var completions int
	app.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &cmd))
		reply, err := f.Command(payload)
		switch {
		case cmd.Kind == "action":
			actionID = cmd.RequestID
		case cmd.Kind == "complete" && cmd.RequestID == actionID:
			c.Edit(0, "body", "edited after admission")
		case cmd.Kind == "service-result":
			results = append(results, cmd)
			return "", errors.New("lost service-result acknowledgement")
		case cmd.Kind == "complete" && len(results) > 0 && cmd.RequestID == results[0].RequestID:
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
	mustErrIf(t, len(writes) != 0 || len(f.Calls) != 0, "opening the editor performed a service")
	c.Edit(0, "body", "text to copy")
	c.Action(0, "copy")
	state, _ := c.State(0)
	mustErrIf(t, c.Busy() || state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "latest draft", "editor after settlement: %+v", state)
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
	mustErrIf(t, len(writes) != 1 || len(results) != 1, "replayed opaque service ID dispatched again")
	mustErr(t, c.Shutdown())
	c = NewController(testRenderer, app, surface, inline)
	c.Start(dir)
	if state, _ = c.State(0); !state.Dirty || state.Values["body"] != "latest draft" {
		t.Fatalf("reopened draft: %+v", state)
	}
}

func TestServiceSettlementAfterInvalidEdit(t *testing.T) {
	for _, tc := range []struct {
		name            string
		correctInFlight bool
	}{{"after validation", false}, {"while validation is in flight", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := serviceApp(f)
			const correctedURL = "https://example.org/corrected"
			var c *Controller
			var actionID string
			var results []nativeui.Command
			app.Command = func(payload string) (string, error) {
				var cmd nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &cmd))
				encoded, err := f.Command(payload)
				switch {
				case cmd.Kind == "action" && cmd.Action == "copy":
					actionID = cmd.RequestID
				case cmd.Kind == "complete" && cmd.RequestID == actionID:
					c.Edit(0, "url", "")
				case cmd.Kind == "service-result" && len(f.Calls) == 0:
					var reply nativeui.Reply
					if err == nil {
						err = json.Unmarshal([]byte(encoded), &reply)
					}
					if err != nil || reply.Error == nil || reply.Error.Code != "validation" || reply.Error.Fields["url"] == "" {
						t.Fatalf("expected URL validation before continuation, got %+v, %v", reply, err)
					}
					if tc.correctInFlight {
						c.Edit(0, "url", correctedURL)
					}
				}
				if cmd.Kind == "service-result" {
					results = append(results, cmd)
				}
				return encoded, err
			}
			var writes, urls []string
			surface := &serviceSurface{services: DesktopServices{
				WriteClipboard: func(text string) bool { writes = append(writes, text); return true },
				OpenURL:        func(url string) bool { urls = append(urls, url); return true },
			}}
			c = startServiceCtrl(t, testRenderer, app, surface, t.TempDir())
			c.Action(0, "copy")
			if !tc.correctInFlight {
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
			first, retry, call := results[0], results[1], f.Calls[0]
			mustErrIf(t, first.ServiceID == "" || first.ServiceID != retry.ServiceID || first.RequestID == retry.RequestID ||
				first.Values["url"] != "" || retry.Values["url"] != correctedURL ||
				first.ServiceResult.Status != nativeui.EffectCompleted || !reflect.DeepEqual(first.ServiceResult, retry.ServiceResult) ||
				call.Request.Values["url"] != correctedURL || call.Request.ServiceValues["url"] == correctedURL,
				"first result %+v, retry %+v, continuation %+v", first, retry, call)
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
	services := DesktopServices{WriteClipboard: unreachable, OpenURL: unreachable,
		ShareText:  func(_, text string, _ func(nativeui.EffectStatus)) { t.Errorf("platform received %d bytes", len(text)) },
		ShareFiles: func(sharing.Request, func(nativeui.EffectStatus)) { t.Error("platform received an invalid file share") },
	}
	file := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("text")}
	tooMany := slices.Repeat([]files.Document{file}, sharing.MaxFiles+1)
	full := file
	full.Data = make([]byte, sharing.MaxBytes)
	invalidShares := [][]files.Document{tooMany, {full, file}, {{Name: file.Name, MediaType: "invalid", Data: file.Data}}}
	for _, name := range []string{".", "..", "../a.txt", "..\\a.txt", "bad\x00name"} {
		invalidShares = append(invalidShares, []files.Document{{Name: name, MediaType: file.MediaType, Data: file.Data}})
	}
	requests := []nativeui.ServiceRequest{
		{ID: "open", OpenURL: &links.Open{URL: "file:///example"}},
		{ID: "open", OpenURL: &links.Open{URL: "https://example.org/path\\other"}},
		{ID: "open", OpenURL: &links.Open{URL: "https://user@example.org"}},
		{ID: "copy", Clipboard: &sharing.Clipboard{Text: "bad\x00text"}},
		{ID: "both", Clipboard: &sharing.Clipboard{}, OpenURL: &links.Open{URL: "https://example.org"}},
		{ID: "share", Share: &sharing.Request{Text: "bad\x00text"}},
		{ID: "share", Share: &sharing.Request{Text: strings.Repeat("x", sharing.MaxTextBytes+1)}},
		{ID: "share", Share: &sharing.Request{Text: "text", Title: strings.Repeat("x", 201)}},
	}
	for _, docs := range invalidShares {
		requests = append(requests, nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{Files: docs}})
	}
	for _, req := range requests {
		services.perform(req, func(outcome nativeui.ServiceResult) {
			mustErrLogIf(t, outcome.Status != nativeui.EffectFailed, "invalid service reported %+v", outcome)
		})
	}
}

func TestShareServiceHandoffAndRepeat(t *testing.T) {
	f := framefixture.NewServices(t)
	var answer func(nativeui.EffectStatus)
	var sent []string
	surface := &serviceSurface{services: DesktopServices{ShareText: func(title, text string, done func(nativeui.EffectStatus)) {
		mustErrLogIf(t, title != "Editor text", "share title = %q", title)
		sent, answer = append(sent, text), done
	}}}
	hello := &nativeui.Hello{}
	surface.services.advertise(hello)
	mustErrIf(t, hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareText}) || hello.Capabilities[nativeui.CapabilityShare] == nativeui.SupportAvailable,
		"sharing advertisement: %+v", hello)
	c := startServiceCtrl(t, testRenderer, serviceApp(f), surface, t.TempDir())
	initial, _ := c.State(0)
	mustErrIf(t, answer != nil, "opening the editor called the share host")
	text := "first draft 🎵"
	for _, tc := range []struct {
		status  nativeui.EffectStatus
		message string
	}{
		{nativeui.EffectCompleted, "Text handed to the share chooser. Delivery is unconfirmed."},
		{nativeui.EffectCancelled, "Sharing cancelled."},
		{nativeui.EffectUnsupported, "The share chooser is unavailable."},
		{nativeui.EffectFailed, "Could not hand text to the share chooser."},
	} {
		c.Edit(0, "body", text)
		c.Action(0, "share")
		mustErrIf(t, answer == nil || !c.Busy() || len(sent) != len(f.Calls)+1, "share did not own the foreground while awaiting the host")
		c.Action(0, "share")
		mustErrIf(t, len(sent) != len(f.Calls)+1, "a second share ran while the first was pending")
		admitted := text
		text += " edited"
		c.Edit(0, "body", text)
		before := len(f.Calls)
		if tc.status == nativeui.EffectCompleted {
			c.Edit(0, "url", "")
		}
		answer(tc.status)
		answer(nativeui.EffectFailed)
		if tc.status == nativeui.EffectCompleted {
			mustErrIf(t, !c.Busy() || len(f.Calls) != before || c.Frame(true).Panes[0].Form.Fields[1].Error == "", "the share outcome did not wait for a correctable editor error")
			c.Edit(0, "url", "https://example.org/corrected")
			surface.fire()
		}
		if c.Busy() || len(sent) != len(f.Calls) || sent[len(sent)-1] != admitted {
			t.Fatalf("host calls %d, continuations %d, busy %v", len(sent), len(f.Calls), c.Busy())
		}
		call := f.Calls[len(f.Calls)-1]
		mustErrIf(t, call.Request.ServiceValues["body"] != admitted || call.Request.Values["body"] != text ||
			!reflect.DeepEqual(call.Outcome, nativeui.ServiceResult{Status: tc.status, Message: tc.message}),
			"unexpected share continuation: %+v", call)
		state, _ := c.State(0)
		if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != text || c.Frame(true).Status != tc.message {
			t.Fatalf("editor after sharing: %+v, status %q", state, c.Frame(true).Status)
		}
		answer = nil
	}
}

func TestShareWithAttachmentIsUnsupported(t *testing.T) {
	services := DesktopServices{ShareText: func(_, _ string, _ func(nativeui.EffectStatus)) {
		t.Fatal("a share containing an attachment reached the host")
	}}
	req := nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{Text: "text", Files: []files.Document{
		{Name: "example.txt", MediaType: "text/plain", Data: []byte("file")},
	}}}
	services.perform(req, func(outcome nativeui.ServiceResult) {
		mustErrIf(t, outcome.Status != nativeui.EffectUnsupported || outcome.Message != "This window cannot share attachments.", "share with attachments reported %+v", outcome)
	})
}

func TestShareFilesContinuesWithCurrentDraft(t *testing.T) {
	f := framefixture.NewFileSharing(t)
	var sent []sharing.Request
	var answer func(nativeui.EffectStatus)
	surface := &serviceSurface{services: DesktopServices{ShareFiles: func(req sharing.Request, done func(nativeui.EffectStatus)) {
		sent, answer = append(sent, req), done
	}}}
	hello := &nativeui.Hello{}
	surface.services.advertise(hello)
	mustErrIf(t, hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareFiles}),
		"file-only sharing advertisement: %+v", hello)
	c := startServiceCtrl(t, testRenderer, serviceApp(f), surface, t.TempDir())
	initial, _ := c.State(0)
	for _, status := range []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted} {
		c.Edit(0, "body", "admitted draft")
		c.Action(0, "share")
		c.Action(0, "share")
		mustErrIf(t, !c.Busy() || answer == nil || len(sent) != len(f.Calls)+1, "the controller did not hold the admitted share")
		payload := sent[len(sent)-1]
		mustErrIf(t, len(payload.Files) != 1 || payload.Files[0].Name != "draft.txt" || string(payload.Files[0].Data) != "admitted draft", "unexpected admitted payload: %+v", payload)
		c.Edit(0, "body", "current draft")
		answer(status)
		answer(nativeui.EffectCompleted)
		answer = nil
		mustErrIf(t, len(sent) != len(f.Calls) || c.Busy(), "the continuation did not settle exactly once")
		call := f.Calls[len(f.Calls)-1]
		mustErrIf(t, call.Request.ServiceValues["body"] != "admitted draft" || call.Request.Values["body"] != "current draft" || call.Outcome.Status != status,
			"unexpected continuation: %+v", call)
		if state, _ := c.State(0); state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "current draft" {
			t.Fatalf("editor after sharing files: %+v", state)
		}
	}
	if status := c.Frame(true).Status; status != "Files handed to the share chooser. Delivery is unconfirmed." {
		t.Fatalf("file handoff status: %q", status)
	}
}

func TestShareDropsAnswerWhenRuntimeHolderCloses(t *testing.T) {
	f := framefixture.NewServices(t)
	var answer func(nativeui.EffectStatus)
	surface := &serviceSurface{services: DesktopServices{
		ShareText:      func(_, _ string, done func(nativeui.EffectStatus)) { answer = done },
		WriteClipboard: func(string) bool { return true },
	}}
	app := serviceApp(f)
	c := startServiceCtrl(t, testRenderer, app, surface, t.TempDir())
	c.Action(0, "share")
	mustErrIf(t, answer == nil, "the share was not dispatched")
	c.closeFrom(0)
	answer(nativeui.EffectCancelled)
	mustErrIf(t, c.Busy() || c.servicePending || len(f.Calls) != 0, "a late share answer kept the foreground or ran a closed continuation")
	c.open(app.Root(), nil, func(s *session) { c.stack = []*session{s} }, func(message string) { t.Fatal(message) })
	c.Action(0, "copy")
	mustErrIf(t, len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCompleted, "the closed share holder blocked a new foreground action")
}

func TestAsyncClipboardAndOpenURLServices(t *testing.T) {
	f := framefixture.NewServices(t)
	var readDone, openDone func(nativeui.ServiceResult)
	var openedURL string
	surface := &serviceSurface{services: DesktopServices{
		ReadClipboardAsync: func(_ context.Context, done func(nativeui.ServiceResult)) { readDone = done },
		WriteClipboard:     func(string) bool { return true },
		OpenURLAsync: func(_ context.Context, target string, done func(nativeui.ServiceResult)) {
			openedURL, openDone = target, done
		},
	}}
	hello := &nativeui.Hello{}
	surface.services.advertise(hello)
	mustErrIf(t, hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}),
		"async advertisement: %+v", hello)
	c := startServiceCtrl(t, testRenderer, serviceApp(f), surface, t.TempDir())
	c.Edit(0, "body", "unsaved draft")
	c.Action(0, "read")
	mustErrIf(t, readDone == nil || !c.Busy(), "async clipboard read did not hold foreground")
	readDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Read text from the clipboard.", Clipboard: &sharing.ClipboardResult{Text: "async clip"}})
	readDone(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "late"})
	if c.Busy() || len(f.Calls) != 1 || f.Calls[0].Outcome.Clipboard == nil || f.Calls[0].Outcome.Clipboard.Text != "async clip" {
		t.Fatalf("async clipboard read settlement: busy=%v calls=%+v", c.Busy(), f.Calls)
	}
	c.Action(0, "open")
	mustErrIf(t, openDone == nil || openedURL != "https://example.org/help" || !c.Busy(), "async open URL did not hold foreground: url=%q", openedURL)
	openDone(nativeui.ServiceResult{Status: nativeui.EffectCancelled})
	openDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if c.Busy() || len(f.Calls) != 2 || f.Calls[1].Outcome.Status != nativeui.EffectCancelled || c.Frame(true).Status != "Opening the link was cancelled." {
		t.Fatalf("async open URL settlement: busy=%v calls=%+v status=%q", c.Busy(), f.Calls, c.Frame(true).Status)
	}
	if state, _ := c.State(0); !state.Dirty || state.Values["body"] != "unsaved draft" {
		t.Fatalf("draft changed during async services: %+v", state)
	}
	readDone = nil
	c.Action(0, "read")
	mustErrIf(t, readDone == nil, "second async read did not start")
	c.closeFrom(0)
	readDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "late"}})
	if c.Busy() || c.servicePending || len(f.Calls) != 2 {
		t.Fatalf("late async read after close mutated state: busy=%v pending=%v calls=%d", c.Busy(), c.servicePending, len(f.Calls))
	}
}

func TestAsyncClipboardAndOpenURLCancelOnShutdown(t *testing.T) {
	f := framefixture.NewServices(t)
	app, helloPtr := captureHello(t, f)
	var readCtx context.Context
	var readAnswer func(nativeui.ServiceResult)
	surface := &serviceSurface{services: DesktopServices{
		ReadClipboardAsync: func(ctx context.Context, answer func(nativeui.ServiceResult)) { readCtx, readAnswer = ctx, answer },
		WriteClipboardAsync: func(_ context.Context, text string, answer func(nativeui.ServiceResult)) {
			msg := "Copied to the clipboard."
			if text == "" {
				msg = "Clipboard cleared."
			}
			answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: msg})
		},
		OpenURLAsync: func(_ context.Context, _ string, answer func(nativeui.ServiceResult)) {
			answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."})
		},
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	hello := *helloPtr
	mustErrIf(t, hello == nil || !slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}),
		"unexpected async service hello: %+v", hello)
	c.Action(0, "copy")
	c.Edit(0, "url", "https://example.org/docs")
	c.Action(0, "open")
	mustErrIf(t, len(f.Calls) != 2, "expected copy and open to settle, got %d calls", len(f.Calls))
	c.Action(0, "read")
	mustErrIf(t, readCtx == nil || readAnswer == nil || readCtx.Err() != nil, "async read did not start with a live context")
	mustErr(t, c.Shutdown())
	if !errors.Is(readCtx.Err(), context.Canceled) {
		t.Fatalf("Controller.Shutdown did not cancel async service context: %v", readCtx.Err())
	}
	readAnswer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "late"}})
	mustErrIf(t, len(f.Calls) != 2, "late async callback after Shutdown ran continuation: %+v", f.Calls)
}

func TestMacGPUAsyncClipboardAndOpenURLServices(t *testing.T) {
	f := framefixture.NewServices(t)
	app, helloPtr := captureHello(t, f)
	var readCtx context.Context
	var readDone, writeDone, openDone func(nativeui.ServiceResult)
	var writeText, openTarget string
	surface := &serviceSurface{services: DesktopServices{
		ReadClipboardAsync: func(ctx context.Context, answer func(nativeui.ServiceResult)) { readCtx, readDone = ctx, answer },
		WriteClipboardAsync: func(_ context.Context, text string, answer func(nativeui.ServiceResult)) {
			writeText, writeDone = text, answer
		},
		OpenURLAsync: func(_ context.Context, url string, answer func(nativeui.ServiceResult)) {
			openTarget, openDone = url, answer
		},
	}}
	c := startServiceCtrl(t, testRenderer, app, surface, t.TempDir())
	hello := *helloPtr
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) ||
		hello.Capabilities[nativeui.CapabilitySharing] == nativeui.SupportAvailable || hello.Capabilities[nativeui.CapabilityPrint] == nativeui.SupportAvailable ||
		hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable,
		"unexpected async hello: %+v", hello)
	c.Edit(0, "body", "unsaved async draft")
	c.Action(0, "copy")
	if !c.Busy() || writeDone == nil || writeText != "unsaved async draft" {
		t.Fatalf("write was not dispatched asynchronously: busy=%v text=%q", c.Busy(), writeText)
	}
	writeDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Copied to the clipboard.", Clipboard: &sharing.ClipboardResult{Text: "leak"}})
	writeDone(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "duplicate"})
	writeDone = nil
	if c.Busy() || len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[0].Outcome.Clipboard != nil {
		t.Fatalf("unexpected write settlement: busy=%v calls=%+v", c.Busy(), f.Calls)
	}
	c.Action(0, "read")
	mustErrIf(t, !c.Busy() || readDone == nil || readCtx == nil || readCtx.Err() != nil, "read was not dispatched asynchronously")
	firstReadCtx := readCtx
	readDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "bad\x00text"}})
	readDone = nil
	if firstReadCtx.Err() == nil || c.serviceOwner != nil || c.serviceCancel != nil {
		t.Fatalf("settling async read did not cancel service context and clear owner: err=%v owner=%v", firstReadCtx.Err(), c.serviceOwner)
	}
	if c.Busy() || len(f.Calls) != 2 || f.Calls[1].Outcome.Status != nativeui.EffectFailed || f.Calls[1].Outcome.Clipboard != nil {
		t.Fatalf("invalid async read text was not rejected: %+v", f.Calls)
	}
	c.Edit(0, "url", "https://example.org/docs?q=1")
	c.Action(0, "open")
	if !c.Busy() || openDone == nil || openTarget != "https://example.org/docs?q=1" {
		t.Fatalf("open-url was not dispatched asynchronously: busy=%v url=%q", c.Busy(), openTarget)
	}
	openDone(nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Activate the app window to open links.", Clipboard: &sharing.ClipboardResult{Text: "leak"}})
	openDone = nil
	if c.Busy() || len(f.Calls) != 3 || f.Calls[2].Outcome.Status != nativeui.EffectDenied || f.Calls[2].Outcome.Clipboard != nil {
		t.Fatalf("unexpected open-url settlement: %+v", f.Calls)
	}
	if state, _ := c.State(0); !state.Dirty || state.Values["body"] != "unsaved async draft" || state.Values["url"] != "https://example.org/docs?q=1" {
		t.Fatalf("draft did not survive async services: %+v", state)
	}
	c.Action(0, "read")
	mustErrIf(t, readCtx == nil || readDone == nil || readCtx.Err() != nil, "second read was not active")
	c.closeFrom(0)
	mustErrIf(t, readCtx.Err() == nil, "closing the owning session did not cancel the async service context")
	readDone(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "cancelled"})
	if c.Busy() || c.servicePending || len(f.Calls) != 3 {
		t.Fatalf("late cancelled answer corrupted controller state: busy=%v pending=%v calls=%d", c.Busy(), c.servicePending, len(f.Calls))
	}
	var openCtx context.Context
	shutdownSurface := &serviceSurface{services: DesktopServices{
		OpenURLAsync: func(ctx context.Context, _ string, _ func(nativeui.ServiceResult)) { openCtx = ctx },
	}}
	c2 := NewController(testRenderer, app, shutdownSurface, inline)
	c2.Start(t.TempDir())
	c2.Edit(0, "url", "https://example.org/shutdown")
	c2.Action(0, "open")
	mustErrIf(t, openCtx == nil || openCtx.Err() != nil, "open-url async service was not active before shutdown")
	mustErr(t, c2.Shutdown())
	mustErrIf(t, openCtx.Err() == nil, "Controller.Shutdown did not cancel the active async service context")
}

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
		mustErrIf(t, len(pane.Media) != 1 || pane.Media[0].Preview == nil, "preview metadata disappeared")
		got := pane.Media[0].Preview
		if support == nativeui.SupportAvailable {
			mustErrIf(t, got.PDF != &pdf || got.Notice != "", "PDF capability did not expose the document: %+v", got)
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
			mustErrIf(t, len(pane.Media) != 0 || !strings.Contains(pane.Notice, "not shown in this window"), "omitted media was presented or had no notice: %+v", pane)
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
				mustErr(t, json.Unmarshal([]byte(payload), &command))
				mustErrIf(t, command.Kind != "render-media" || command.Instance != s.instance, "unexpected read: %+v", command)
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
			mustErrIf(t, len(q.work) != 0, "the press started a checkpoint or opened a sheet")
		})
	}
}

func TestOpenMediaCheckpointsDirtyEditorBeforeShowingSheet(t *testing.T) {
	for _, name := range []string{"stored draft", "no draft storage", "newer typing", "closed before reply", "checkpoint reports pending", "checkpoint reports unknown"} {
		t.Run(name, func(t *testing.T) {
			c, q, drafts := mediaTestController(t, name != "no draft storage")
			s := c.at(0)
			if name == "checkpoint reports pending" || name == "checkpoint reports unknown" {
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
				work := q.work[0]
				q.work = q.work[1:]
				reply := work()
				c.closeSession(s)
				reply()
				mustErrIf(t, len(q.work) != 1, "the checkpoint reply opened a sheet for a closed editor")
			}
			q.drain(t)
			if name == "stored draft" {
				snapshot, found, err := drafts.Load(t.Context(), "media-draft")
				mustErrIf(t, err != nil || !found || snapshot.Current["body"] != "First edit" || !s.editor.DraftStored,
					"attachment opening did not store the draft: %v, found %v, error %v", snapshot, found, err)
				mustErrIf(t, c.at(0) != s || c.sheetAt != 1 || c.at(1) == nil || c.at(1).screen.Route != "/note", "checkpoint should open a sheet over the same editor")
			} else if c.Depth() != 1 || c.sheetAt >= 0 || c.busy {
				t.Fatalf("refused checkpoint replaced the pane or left it busy, depth %d, sheet %d", c.Depth(), c.sheetAt)
			}
			mustErrIf(t, name == "newer typing" && s.values["body"] != "Newer edit", "checkpoint overwrote newer typing")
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
	mustErr(t, err)
	options := nativeui.RuntimeOptions{}
	if storeDraft {
		options.Drafts, err = behavior.NewFileDraftStore(t.TempDir())
		mustErr(t, err)
	}
	runtime, err := nativeui.NewRuntime(app, options)
	mustErr(t, err)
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

type stubMediaControls struct {
	mu          sync.Mutex
	published   []mediacontrols.Request
	updated     []mediacontrols.Request
	clears      int
	closes      int
	publication string
	observer    func(mediacontrols.ControlEvent)
}

func (s *stubMediaControls) Publish(request mediacontrols.Request, reportPublication bool) nativeui.ServiceResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published = append(s.published, request)
	res := nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Now Playing updated."}
	if reportPublication && request.State != mediacontrols.StateStopped {
		s.publication = "stub-pub-1"
		res.MediaControlsID = s.publication
	} else {
		s.publication = ""
	}
	return res
}

func (s *stubMediaControls) Update(publication string, request mediacontrols.Request) nativeui.ServiceResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if publication == "" || publication != s.publication {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "This media controls publication has ended."}
	}
	s.updated = append(s.updated, request)
	if request.Operation == mediacontrols.Clear || request.State == mediacontrols.StateStopped {
		s.publication = ""
		if request.Operation == mediacontrols.Clear {
			s.clears++
		}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Now Playing updated."}
}

func (s *stubMediaControls) Clear() nativeui.ServiceResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publication = ""
	s.clears++
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Media controls cleared."}
}

func (s *stubMediaControls) Observe(handler func(mediacontrols.ControlEvent)) {
	s.mu.Lock()
	s.observer = handler
	s.mu.Unlock()
}

func (s *stubMediaControls) Close() {
	s.mu.Lock()
	s.observer = nil
	s.publication = ""
	s.closes++
	s.mu.Unlock()
}

func (s *stubMediaControls) emit(ev mediacontrols.ControlEvent) bool {
	s.mu.Lock()
	obs := s.observer
	s.mu.Unlock()
	if obs == nil {
		return false
	}
	obs(ev)
	return true
}

func (s *stubMediaControls) hasObserver() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.observer != nil
}

func TestMediaControlsAdvertiseAndSelectiveLegacyHelloDowngrade(t *testing.T) {
	for _, tc := range []struct {
		renderer string
		want     bool
	}{{"win32", true}, {"gpu", true}, {"gtk", false}, {"appkit", false}} {
		hello := &nativeui.Hello{Renderer: tc.renderer}
		DesktopServices{MediaControls: &stubMediaControls{}}.advertise(hello)
		if got := hello.Capabilities[nativeui.CapabilityMediaControls] == nativeui.SupportAvailable; got != tc.want {
			t.Fatalf("renderer %q advertised media-controls=%t, want %t", tc.renderer, got, tc.want)
		}
		if tc.want {
			wantOps := []string{string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls}
			if !slices.Equal(hello.Operations[nativeui.CapabilityMediaControls], wantOps) {
				t.Fatalf("renderer %q ops = %v, want %v", tc.renderer, hello.Operations[nativeui.CapabilityMediaControls], wantOps)
			}
		}
	}
	for _, tc := range []struct{ name, err string }{
		{"unknown capability", fmt.Sprintf("nativeui: invalid capability %q", nativeui.CapabilityMediaControls)},
		{"unknown operation", fmt.Sprintf("nativeui: invalid operation %q for capability %q", mediacontrols.ObserveControls, nativeui.CapabilityMediaControls)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Home", Text: "OK"}, nil
			}})
			mustErr(t, err)
			rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
			mustErr(t, err)
			helloCount := 0
			app := App{
				Name: "Legacy", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: func() string { return "/" },
				Command: func(payload string) (string, error) {
					var cmd nativeui.Command
					if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
						helloCount++
						if _, present := cmd.Hello.Capabilities[nativeui.CapabilityMediaControls]; present {
							raw, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: tc.err}})
							return string(raw), nil
						}
					}
					return rt.CommandJSON(t.Context(), payload)
				},
			}
			stub := &stubMediaControls{}
			surface := &serviceSurface{services: DesktopServices{MediaControls: stub}}
			c := NewController(Renderer{Name: "win32", Label: "Windows", Capabilities: maps.Clone(testRenderer.Capabilities)}, app, surface, inline)
			c.Start(t.TempDir())
			if !c.Started() || helloCount != 2 || len(surface.alerts) != 0 {
				t.Fatalf("started=%t helloCount=%d alerts=%v", c.Started(), helloCount, surface.alerts)
			}
			if _, present := c.renderer.Capabilities[nativeui.CapabilityMediaControls]; present {
				t.Fatal("controller retained downgraded media-controls capability")
			}
			if err := c.Shutdown(); err != nil || stub.closes == 0 {
				t.Fatalf("Shutdown: err=%v closes=%d", err, stub.closes)
			}
		})
	}
}

func TestMediaControlsRoundTripUpdatesAndShutdown(t *testing.T) {
	events := new(nativeui.AppEvents)
	t.Cleanup(events.Close)
	published := make(chan *nativeui.MediaControlsPublication, 2)
	playing := mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Symphony", Artist: "Orchestra", State: mediacontrols.StatePlaying,
		PositionMillis: 2000, DurationMillis: 120000, PlaybackRate: 1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionSeek},
	}
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Player", Text: "Ready", Actions: []nativeui.Action{{ID: "play", Label: "Play"}, {ID: "clear", Label: "Clear"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"play": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &playing}}, nil
			},
			"clear": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"media": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				if outcome.MediaControls != nil {
					published <- outcome.MediaControls
				}
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Events: events})
	mustErr(t, err)
	app := App{
		Name: "Player", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: func() string { return "/" },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	r := Renderer{Name: "win32", Label: "Windows", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
		nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
	}}
	stub := &stubMediaControls{}
	bg := newBackground()
	c := NewController(r, app, &serviceSurface{services: DesktopServices{MediaControls: stub}}, bg.run)
	c.Start(t.TempDir())
	bg.settle(t, c.Started)
	controlsCh, cancelSub := events.SubscribeMediaControls()
	defer cancelSub()
	bg.settle(t, stub.hasObserver)
	c.Action(0, "play")
	bg.settle(t, func() bool { return !c.Busy() && len(published) == 1 })
	pub := <-published
	mustErrIf(t, pub == nil, "expected publication handle")
	wantEv := mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: 30000, TimestampNanos: 555}
	mustErrIf(t, !stub.emit(wantEv), "observer was nil")
	select {
	case gotEv := <-controlsCh:
		if gotEv != wantEv {
			t.Fatalf("event = %+v, want %+v", gotEv, wantEv)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for media control event")
	}
	paused := playing
	paused.State, paused.PlaybackRate, paused.PositionMillis, paused.AllowedActions = mediacontrols.StatePaused, 0, 30000, []mediacontrols.Action{mediacontrols.ActionPlay}
	updateDone := make(chan nativeui.ServiceResult, 1)
	go func() {
		outcome, err := pub.Update(context.Background(), paused)
		if err != nil {
			t.Error(err)
		}
		updateDone <- outcome
	}()
	deadline := time.After(5 * time.Second)
	for settled := false; !settled; {
		select {
		case res := <-updateDone:
			if res.Status != nativeui.EffectCompleted {
				t.Fatalf("live update status = %+v", res)
			}
			settled = true
		case done := <-bg.done:
			done()
		case <-deadline:
			t.Fatal("timed out waiting for live media controls update")
		}
	}
	stub.mu.Lock()
	updatedCount := len(stub.updated)
	stub.mu.Unlock()
	mustErrIf(t, updatedCount != 1, "stub.updated = %d, want 1", updatedCount)
	start := time.Now()
	mustErr(t, c.Shutdown())
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Shutdown blocked for %s", elapsed)
	}
	stub.mu.Lock()
	closes := stub.closes
	stub.mu.Unlock()
	mustErrIf(t, closes == 0, "Shutdown did not close MediaControlsService")
}

func TestMediaControlsRelayPreservesUpdateResultUnderEventFlood(t *testing.T) {
	relay := &mediaControlsRelay{resultCh: make(chan nativeui.Command, 4), eventCh: make(chan nativeui.Command, 32), stopCh: make(chan struct{}), sendDone: make(chan struct{}), lease: 1}
	relay.enqueueResult(nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "media-controls-result", Connection: "conn-1", MediaUpdateID: "upd-1", ServiceResult: &nativeui.ServiceResult{Status: nativeui.EffectCompleted}})
	for i := 1; i <= 64; i++ {
		ev := mediacontrols.ControlEvent{Command: mediacontrols.ActionNext, TimestampNanos: int64(i)}
		relay.enqueueEvent(nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "media-controls-event", Connection: "conn-1", EventGeneration: 1, MediaControl: &ev}, 1)
	}
	select {
	case got := <-relay.resultCh:
		if got.Kind != "media-controls-result" || got.MediaUpdateID != "upd-1" {
			t.Fatalf("result command = %+v, want upd-1", got)
		}
	default:
		t.Fatal("event flood evicted media-controls-result acknowledgement")
	}
}

type deviceAppFixture struct {
	runtime *nativeui.Runtime
	app     *nativeui.App
	calls   []nativeui.ServiceResult
	reloads int
}

func keepAwakeHandle(enabled bool) nativeui.Handle {
	return func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: enabled}}}, nil
	}
}

func deviceInfoHandle(op deviceinfo.Operation) nativeui.Handle {
	return func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: op}}}, nil
	}
}

func sheetNavHandle(context.Context, nativeui.Request) (nativeui.Result, error) {
	return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
}

func newDeviceAppFixture(t *testing.T) *deviceAppFixture {
	t.Helper()
	f := &deviceAppFixture{}
	settle := func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		f.calls = append(f.calls, outcome)
		return nativeui.Result{Announcement: outcome.Message}, nil
	}
	tabs := []nativeui.Tab{{ID: "home", Label: "Home", Route: "/"}, {ID: "other", Label: "Other", Route: "/other"}}
	awakeActs := []nativeui.Action{{ID: "awake", Label: "Keep awake"}, {ID: "sleep", Label: "Allow sleep"}}
	awakeMap := map[string]nativeui.Handle{"awake": keepAwakeHandle(true), "sleep": keepAwakeHandle(false)}
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Home", Tabs: tabs, ActiveTab: "home",
					Actions: append(slices.Clone(awakeActs), nativeui.Action{ID: "sheet", Label: "Open sheet"}),
					List:    &nativeui.List{Rows: []nativeui.Row{{ID: "dev", Title: "Device", Destination: "/device"}, {ID: "alt", Title: "Other detail", Destination: "/alt"}}},
				}, nil
			},
			Actions:  map[string]nativeui.Handle{"awake": keepAwakeHandle(true), "sleep": keepAwakeHandle(false), "sheet": sheetNavHandle},
			Services: map[string]nativeui.ServiceRespond{"awake": settle},
		},
		nativeui.Route{
			Path: "/device",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				f.reloads++
				return nativeui.Screen{
					Title: "Device", Tabs: tabs, ActiveTab: "home", Text: "Snapshots and keep-awake",
					Actions: append([]nativeui.Action{{ID: "info", Label: "Info"}, {ID: "battery", Label: "Battery"}, {ID: "locale", Label: "Locale"}, {ID: "thermal", Label: "Thermal"}},
						append(slices.Clone(awakeActs), nativeui.Action{ID: "sheet", Label: "Open sheet"})...),
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"info": deviceInfoHandle(deviceinfo.ReadInfo), "battery": deviceInfoHandle(deviceinfo.ReadBattery),
				"locale": deviceInfoHandle(deviceinfo.ReadLocale), "thermal": deviceInfoHandle(deviceinfo.ReadThermal),
				"awake": keepAwakeHandle(true), "sleep": keepAwakeHandle(false), "sheet": sheetNavHandle,
			},
			Services: map[string]nativeui.ServiceRespond{"device": settle, "awake": settle},
		},
		nativeui.Route{Path: "/alt", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Alt", Tabs: tabs, ActiveTab: "home", Text: "Alternate detail"}, nil
		}},
		nativeui.Route{Path: "/other", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Other", Tabs: tabs, ActiveTab: "other", Text: "Second tab"}, nil
		}},
		nativeui.Route{
			Path: "/sheet",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Sheet", Text: "Modal sheet", Actions: awakeActs}, nil
			},
			Actions:  awakeMap,
			Services: map[string]nativeui.ServiceRespond{"awake": settle},
		},
	)
	mustErr(t, err)
	f.app = app
	return f
}

func (f *deviceAppFixture) toApp(intercept func(nativeui.Command)) App {
	return App{
		Name: "Device", ID: "dev.example.device",
		Start: func(string) error {
			var err error
			f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Root: func() string { return f.app.Root() },
		Command: func(payload string) (string, error) {
			if intercept != nil {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err == nil {
					intercept(cmd)
				}
			}
			return f.runtime.CommandJSON(context.Background(), payload)
		},
	}
}

func startKeepAwakeCtrl(t *testing.T, f *deviceAppFixture, allow *bool) (*Controller, *[]bool) {
	t.Helper()
	var calls []bool
	surface := &serviceSurface{services: DesktopServices{KeepAwake: func(enabled bool) bool {
		calls = append(calls, enabled)
		return allow == nil || *allow
	}}}
	c := NewController(testRenderer, f.toApp(nil), surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	return c, &calls
}

func TestKeepAwakeAndDeviceInfoAdvertisementAndDispatch(t *testing.T) {
	f := newDeviceAppFixture(t)
	var hello *nativeui.Hello
	var awakeCalls []bool
	sampleInfo := deviceinfo.Info{Platform: "windows", Manufacturer: "Contoso", Model: "Desk", OSVersion: "10.0.22631", Locale: "en-US"}
	sampleBattery := deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC}
	sampleLocale := deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}
	surface := &serviceSurface{services: DesktopServices{
		KeepAwake: func(enabled bool) bool { awakeCalls = append(awakeCalls, enabled); return true },
		ReadDeviceInfo: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &sampleInfo}}
		},
		ReadDeviceBattery: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Battery: &sampleBattery}}
		},
		ReadDeviceLocale: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &sampleLocale}}
		},
	}}
	c := NewController(testRenderer, f.toApp(func(cmd nativeui.Command) {
		if cmd.Kind == "hello" {
			hello = cmd.Hello
		}
	}), surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityKeepAwake] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityKeepAwake], []string{keepawake.Set}) || hello.Capabilities[nativeui.CapabilityDeviceInfo] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityDeviceInfo], []string{string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale)}),
		"unexpected hello advertisement: %+v", hello)
	mustErrIf(t, len(awakeCalls) != 0, "discovery invoked keep-awake: %v", awakeCalls)
	c.OpenRow(0, 0)
	for _, act := range []string{"info", "battery", "locale"} {
		c.Action(1, act)
	}
	mustErrIf(t, len(f.calls) != 3 || f.calls[0].Status != nativeui.EffectCompleted || *f.calls[0].DeviceInfo.Info != sampleInfo ||
		f.calls[1].Status != nativeui.EffectCompleted || *f.calls[1].DeviceInfo.Battery != sampleBattery ||
		f.calls[2].Status != nativeui.EffectCompleted || *f.calls[2].DeviceInfo.Locale != sampleLocale,
		"unexpected snapshot outcomes: %+v", f.calls)
	c.Action(1, "thermal")
	mustErrIf(t, len(f.calls) != 3, "unadvertised thermal read reached continuation: %+v", f.calls)
}

func TestDeviceInfoRejectsInvalidOrMismatchedSnapshots(t *testing.T) {
	services := DesktopServices{
		ReadDeviceInfo: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "windows", APILevel: 34, Locale: "en-US"}}}
		},
		ReadDeviceBattery: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "windows", Locale: "en-US"}}}
		},
		ReadDeviceLocale: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "locale failed", DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US"}}}
		},
	}
	for _, tc := range []struct {
		name   string
		op     deviceinfo.Operation
		status nativeui.EffectStatus
	}{
		{"invalid info", deviceinfo.ReadInfo, nativeui.EffectFailed},
		{"mismatched battery", deviceinfo.ReadBattery, nativeui.EffectFailed},
		{"failed locale clears payload", deviceinfo.ReadLocale, nativeui.EffectFailed},
		{"unsupported thermal", deviceinfo.ReadThermal, nativeui.EffectUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got nativeui.ServiceResult
			services.perform(nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: tc.op}}, func(outcome nativeui.ServiceResult) { got = outcome })
			mustErrIf(t, got.Status != tc.status || got.DeviceInfo != nil, "outcome = %+v, want status %s with nil DeviceInfo", got, tc.status)
		})
	}
}

func TestKeepAwakeScopingAndReleaseLifecycle(t *testing.T) {
	f := newDeviceAppFixture(t)
	c, calls := startKeepAwakeCtrl(t, f, nil)
	c.Frame(true)
	checkPairs := func(label string, pairs int) {
		t.Helper()
		want := slices.Repeat([]bool{true, false}, pairs)
		if !slices.Equal(*calls, want) {
			t.Fatalf("%s: calls=%v, want %v", label, *calls, want)
		}
	}
	c.OpenRow(0, 0)
	reloadsBefore := f.reloads
	c.Action(1, "awake")
	if !slices.Equal(*calls, []bool{true}) || f.reloads <= reloadsBefore {
		t.Fatalf("keep-awake did not survive in-place reload: calls=%v reloads=%d->%d", *calls, reloadsBefore, f.reloads)
	}
	c.Action(1, "awake")
	if !slices.Equal(*calls, []bool{true}) {
		t.Fatalf("repeated enable called host twice: %v", *calls)
	}
	c.Action(1, "sleep")
	c.Action(1, "sleep")
	checkPairs("explicit release", 1)
	c.Action(1, "awake")
	c.OpenRow(0, 1)
	checkPairs("replacing detail", 2)
	c.OpenRow(0, 0)
	c.Action(1, "awake")
	c.Action(1, "sheet")
	checkPairs("opening sheet", 3)
	c.Action(2, "awake")
	c.CloseSheet()
	checkPairs("closing sheet", 4)
	c.Frame(true)
	c.Action(0, "awake")
	c.Frame(false)
	checkPairs("narrowing window", 5)
	c.Action(1, "awake")
	c.OpenTab(1)
	checkPairs("switching tabs", 6)
	c.OpenTab(0)
	c.OpenRow(0, 0)
	c.Action(1, "awake")
	c.Back()
	checkPairs("Back", 7)
	c.OpenRow(0, 0)
	c.Action(1, "awake")
	mustErr(t, c.Shutdown())
	c.ReleaseKeepAwake()
	checkPairs("Shutdown", 8)
}

func TestKeepAwakeCancelledOnClosedOrBackgroundScreenAndHostFailure(t *testing.T) {
	f := newDeviceAppFixture(t)
	allow := false
	c, calls := startKeepAwakeCtrl(t, f, &allow)
	c.Action(0, "awake")
	if len(f.calls) != 1 || f.calls[0].Status != nativeui.EffectFailed || c.keepAwakeOwner != nil {
		t.Fatalf("failed enable state: calls=%+v owner=%v", f.calls, c.keepAwakeOwner)
	}
	callsBefore := len(*calls)
	var outcome nativeui.ServiceResult
	c.performKeepAwake(&session{closed: true}, keepawake.Request{Enabled: true}, func(res nativeui.ServiceResult) { outcome = res })
	if outcome.Status != nativeui.EffectCancelled || len(*calls) != callsBefore {
		t.Fatalf("stale keep-awake = %+v, calls=%d->%d", outcome, callsBefore, len(*calls))
	}
	allow = true
	c.Action(0, "awake")
	allow = false
	c.Action(0, "sleep")
	if f.calls[len(f.calls)-1].Status != nativeui.EffectFailed || c.keepAwakeOwner == nil {
		t.Fatalf("failed release should report failure and keep owner for retry: %+v", f.calls[len(f.calls)-1])
	}
	allow = true
	mustErr(t, c.Shutdown())
	if (*calls)[len(*calls)-1] != false || c.keepAwakeOwner != nil {
		t.Fatalf("Shutdown did not retry releasing keep-awake: %v", *calls)
	}
}

func TestKeepAwakeRetriesFailedReleaseWhileHidden(t *testing.T) {
	f := newDeviceAppFixture(t)
	var calls []bool
	hostAwake, failRelease := false, true
	surface := &serviceSurface{services: DesktopServices{KeepAwake: func(enabled bool) bool {
		calls = append(calls, enabled)
		if !enabled && failRelease {
			return false
		}
		hostAwake = enabled
		return true
	}}}
	c := NewController(testRenderer, f.toApp(nil), surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	c.Action(0, "awake")
	c.SetWindowVisible(false)
	if !hostAwake || !slices.Equal(calls, []bool{true, false}) || surface.pending() != 1 {
		t.Fatalf("failed hide release: awake=%v, calls=%v, pending timers=%d", hostAwake, calls, surface.pending())
	}
	failRelease = false
	surface.fire()
	c.SetWindowVisible(true)
	if hostAwake || !slices.Equal(calls, []bool{true, false, false}) || surface.pending() != 0 {
		t.Fatalf("retry and restore: awake=%v, calls=%v, pending timers=%d", hostAwake, calls, surface.pending())
	}
}

func TestKeepAwakeWideSheetNonNavigableAndWindowVisibility(t *testing.T) {
	t.Run("modal sheet over navigable wide pane releases keep-awake", func(t *testing.T) {
		c, calls := startKeepAwakeCtrl(t, newDeviceAppFixture(t), nil)
		c.Frame(true)
		c.Action(0, "awake")
		if !slices.Equal(*calls, []bool{true}) {
			t.Fatalf("expected enable on navigable root, got %v", *calls)
		}
		c.Action(0, "sheet")
		if !slices.Equal(*calls, []bool{true, false}) {
			t.Fatalf("modal sheet over navigable wide pane did not release keep-awake: %v", *calls)
		}
	})
	t.Run("pushing over non-navigable screen in wide window releases keep-awake", func(t *testing.T) {
		var rt *nativeui.Runtime
		var awakeCalls []bool
		uiApp, err := nativeui.New("/",
			nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Plain", Text: "Not navigable", Actions: []nativeui.Action{{ID: "awake", Label: "Keep awake"}, {ID: "next", Label: "Next"}}}, nil
				},
				Actions: map[string]nativeui.Handle{
					"awake": keepAwakeHandle(true),
					"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/next"}}, nil
					},
				},
				Services: map[string]nativeui.ServiceRespond{"awake": func(_ context.Context, _ nativeui.Request, o nativeui.ServiceResult) (nativeui.Result, error) {
					return nativeui.Result{Announcement: o.Message}, nil
				}},
			},
			nativeui.Route{Path: "/next", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Next", Text: "Covers root"}, nil
			}},
		)
		mustErr(t, err)
		app := App{
			Name: "Plain", ID: "dev.example.plain",
			Start: func(string) error {
				var err error
				rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
				return err
			},
			Stop:    func() error { return nil },
			Root:    func() string { return uiApp.Root() },
			Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
		}
		c := startServiceCtrl(t, testRenderer, app, &serviceSurface{services: DesktopServices{KeepAwake: func(enabled bool) bool {
			awakeCalls = append(awakeCalls, enabled)
			return true
		}}}, t.TempDir())
		c.Frame(true)
		c.Action(0, "awake")
		mustErrIf(t, !slices.Equal(awakeCalls, []bool{true}), "expected enable on plain root, got %v", awakeCalls)
		c.Action(0, "next")
		mustErrIf(t, !slices.Equal(awakeCalls, []bool{true, false}), "pushing over non-navigable screen in wide window did not release keep-awake: %v", awakeCalls)
	})
	t.Run("minimizing or hiding window releases keep-awake and restore does not re-acquire", func(t *testing.T) {
		f := newDeviceAppFixture(t)
		c, calls := startKeepAwakeCtrl(t, f, nil)
		c.Action(0, "awake")
		if !slices.Equal(*calls, []bool{true}) {
			t.Fatalf("expected enable, got %v", *calls)
		}
		c.SetWindowVisible(false)
		c.SetWindowVisible(false)
		if !slices.Equal(*calls, []bool{true, false}) {
			t.Fatalf("hiding window did not release keep-awake once: %v", *calls)
		}
		callsBefore := len(f.calls)
		c.Action(0, "awake")
		if len(f.calls) != callsBefore+1 || f.calls[len(f.calls)-1].Status != nativeui.EffectCancelled || len(*calls) != 2 {
			t.Fatalf("hidden window admitted keep-awake: outcome=%+v calls=%v", f.calls[len(f.calls)-1], *calls)
		}
		c.SetWindowVisible(true)
		if !slices.Equal(*calls, []bool{true, false}) {
			t.Fatalf("restoring window unexpectedly re-acquired keep-awake: %v", *calls)
		}
		c.Action(0, "awake")
		if !slices.Equal(*calls, []bool{true, false, true}) || f.calls[len(f.calls)-1].Status != nativeui.EffectCompleted {
			t.Fatalf("fresh action after restore failed: calls=%v outcome=%+v", *calls, f.calls[len(f.calls)-1])
		}
	})
}

func TestNetworkDiscoveryAndRequires(t *testing.T) {
	for _, available := range []bool{false, true} {
		name := "unavailable"
		if available {
			name = "available"
		}
		t.Run(name, func(t *testing.T) {
			app, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{
						Title:    "Network",
						Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityNetwork}},
						Text:     "Network check",
					}, nil
				},
			})
			mustErr(t, err)
			var runtime *nativeui.Runtime
			var hello *nativeui.Hello
			framed := App{
				Name: "Network",
				ID:   "dev.example.network",
				Start: func(string) error {
					var err error
					runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
					return err
				},
				Stop: func() error { return nil },
				Root: func() string { return "/" },
				Command: func(payload string) (string, error) {
					var command nativeui.Command
					mustErr(t, json.Unmarshal([]byte(payload), &command))
					if command.Kind == "hello" {
						hello = command.Hello
					}
					return runtime.CommandJSON(context.Background(), payload)
				},
			}
			var services DesktopServices
			if available {
				services.NetworkStatus = func(answer func(network.Result, error)) {
					answer(network.Result{Transport: "none"}, nil)
				}
			}
			surface := &serviceSurface{services: services}
			c := NewController(testRenderer, framed, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			mustErrIf(t, hello == nil, "missing hello")
			if available {
				if hello.Capabilities[nativeui.CapabilityNetwork] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilityNetwork], []string{network.Status}) ||
					!c.Started() {
					t.Fatalf("expected network capability and started screen, hello=%+v started=%v", hello, c.Started())
				}
			} else {
				if _, ok := hello.Capabilities[nativeui.CapabilityNetwork]; ok || len(hello.Operations[nativeui.CapabilityNetwork]) != 0 || c.Started() {
					t.Fatalf("expected unavailable network capability and refused screen, hello=%+v started=%v", hello, c.Started())
				}
			}
		})
	}
}

func TestNetworkStatusOutcomesAndDraftPreservation(t *testing.T) {
	for _, test := range []struct {
		name      string
		install   bool
		result    network.Result
		err       error
		want      nativeui.EffectStatus
		wantValue *network.Result
		message   string
	}{
		{
			name:      "connected wifi",
			install:   true,
			result:    network.Result{Connected: true, Transport: "wifi", Validated: true},
			want:      nativeui.EffectCompleted,
			wantValue: &network.Result{Connected: true, Transport: "wifi", Validated: true},
			message:   "Connected to a network.",
		},
		{
			name:      "metered cellular",
			install:   true,
			result:    network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true},
			want:      nativeui.EffectCompleted,
			wantValue: &network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true},
			message:   "Connected to a network.",
		},
		{
			name:      "disconnected",
			install:   true,
			result:    network.Result{Transport: "none"},
			want:      nativeui.EffectCompleted,
			wantValue: &network.Result{Transport: "none"},
			message:   "No network connection.",
		},
		{
			name:    "provider failure",
			install: true,
			result:  network.Result{Connected: true, Transport: "wifi"},
			err:     errors.New("timeout"),
			want:    nativeui.EffectFailed,
			message: "Could not read the network status.",
		},
		{
			name:    "invalid contract result",
			install: true,
			result:  network.Result{Connected: true, Transport: "none"},
			want:    nativeui.EffectFailed,
			message: "Could not read the network status.",
		},
		{
			name:    "validation unknown conflict",
			install: true,
			result:  network.Result{Connected: true, Transport: "wifi", Validated: true, ValidationUnknown: true},
			want:    nativeui.EffectFailed,
			message: "Could not read the network status.",
		},
		{name: "unavailable host", install: false, want: nativeui.EffectUnsupported, message: "Network status is unavailable in this window."},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.NewNetwork(t)
			app := App{Name: "Network", ID: "dev.example.network", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
			calls := 0
			var services DesktopServices
			if test.install {
				services.NetworkStatus = func(answer func(network.Result, error)) {
					calls++
					answer(test.result, test.err)
					answer(network.Result{Transport: "none"}, nil)
				}
			}
			surface := &serviceSurface{services: services}
			c := NewController(testRenderer, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			initial, _ := c.State(0)
			c.Edit(0, "body", "unsaved network notes")
			surface.fire()
			mustErrIf(t, calls != 0, "editing invoked network status")
			c.Action(0, "network")
			state, _ := c.State(0)
			wantCalls := 0
			if test.install {
				wantCalls = 1
			}
			if calls != wantCalls || len(f.Calls) != 1 || c.Busy() || state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved network notes" {
				t.Fatalf("calls %d, continuations %d, busy %v, editor %+v", calls, len(f.Calls), c.Busy(), state)
			}
			got := f.Calls[0].Outcome
			if got.Status != test.want || c.Frame(true).Status != test.message {
				t.Fatalf("outcome %+v, status %q", got, c.Frame(true).Status)
			}
			if test.wantValue == nil {
				mustErrIf(t, got.Network != nil, "unexpected network payload: %+v", got.Network)
			} else if got.Network == nil || *got.Network != *test.wantValue {
				t.Fatalf("network payload %+v, want %+v", got.Network, test.wantValue)
			}
		})
	}
}

func TestNetworkInvalidRequestNeverCallsHost(t *testing.T) {
	called := false
	services := DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) {
			called = true
			answer(network.Result{Transport: "none"}, nil)
		},
	}
	var got nativeui.ServiceResult
	services.perform(nativeui.ServiceRequest{ID: "network", Network: &network.Request{Operation: "subscribe"}}, func(outcome nativeui.ServiceResult) { got = outcome })
	mustErrIf(t, called || got.Status != nativeui.EffectFailed, "called=%v outcome=%+v", called, got)
}

func TestNetworkLateAnswerAfterCloseIsIgnored(t *testing.T) {
	f := framefixture.NewNetwork(t)
	app := App{Name: "Network", ID: "dev.example.network", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var pending func(network.Result, error)
	surface := &serviceSurface{services: DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) { pending = answer },
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	c.Action(0, "network")
	mustErrIf(t, pending == nil || !c.Busy(), "expected pending network snapshot")
	c.at(0).closed = true
	pending(network.Result{Connected: true, Transport: "ethernet", Validated: true}, nil)
	if len(f.Calls) != 0 || c.Busy() {
		t.Fatalf("late answer settled closed session: calls=%d busy=%v", len(f.Calls), c.Busy())
	}
}

func TestNetworkLostSettlementRecoversOnce(t *testing.T) {
	f := framefixture.NewNetwork(t)
	dropped := false
	app := App{
		Name:  "Network",
		ID:    "dev.example.network",
		Start: f.Start,
		Stop:  f.Stop,
		Root:  f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &command))
			encoded, err := f.Command(payload)
			if command.Kind == "service-result" && !dropped {
				dropped = true
				return "", errors.New("lost reply")
			}
			return encoded, err
		},
	}
	calls := 0
	want := network.Result{Connected: true, Transport: "vpn", Validated: true}
	surface := &serviceSurface{services: DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) {
			calls++
			answer(want, nil)
		},
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	c.Action(0, "network")
	if !dropped || calls != 1 || len(f.Calls) != 1 || c.Busy() || f.Calls[0].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[0].Outcome.Network == nil || *f.Calls[0].Outcome.Network != want || c.Frame(true).Status != "Connected to a network." {
		t.Fatalf("dropped=%v calls=%d continuations=%+v busy=%v status=%q", dropped, calls, f.Calls, c.Busy(), c.Frame(true).Status)
	}
}

type speechFixture struct {
	app      *nativeui.App
	runtime  *nativeui.Runtime
	outcomes []nativeui.ServiceResult
	drafts   []string
}

func newSpeechFixture(t *testing.T) *speechFixture {
	t.Helper()
	f := &speechFixture{}
	settle := func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		f.outcomes, f.drafts = append(f.outcomes, outcome), append(f.drafts, req.Values["body"])
		return nativeui.Result{}, nil
	}
	speak := func(text, lang string) nativeui.Handle {
		return func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			if text == "" {
				text = req.Values["body"]
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "speak", Speech: &speech.Request{Operation: speech.Speak, Text: text, Language: lang}}}, nil
		}
	}
	openSheet := func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
	}
	tabs := []nativeui.Tab{{ID: "items", Label: "Items", Route: "/"}, {ID: "other", Label: "Other", Route: "/other"}}
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Items", Tabs: tabs, ActiveTab: "items",
					Actions: []nativeui.Action{{ID: "speak", Label: "Speak list"}, {ID: "sheet", Label: "Open sheet"}},
					List:    &nativeui.List{Rows: []nativeui.Row{{ID: "1", Title: "Note 1", Destination: "/note/1"}, {ID: "2", Title: "Note 2", Destination: "/note/2"}}}}, nil
			},
			Actions:  map[string]nativeui.Handle{"speak": speak("Items list", "en-US"), "sheet": openSheet},
			Services: map[string]nativeui.ServiceRespond{"speak": settle},
		},
		nativeui.Route{
			Path: "/note/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Note " + req.Params["id"], Tabs: tabs, ActiveTab: "items",
					Actions: []nativeui.Action{{ID: "speak", Label: "Speak note", Primary: true}, {ID: "sheet", Label: "Open sheet"}},
					Form: &nativeui.Form{
						Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Body", Value: "saved " + req.Params["id"]}},
						Draft:  &nativeui.Draft{Key: "note-" + req.Params["id"]},
					}}, nil
			},
			Actions:  map[string]nativeui.Handle{"speak": speak("", "en-US"), "sheet": openSheet},
			Services: map[string]nativeui.ServiceRespond{"speak": settle},
		},
		nativeui.Route{
			Path: "/sheet",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Speech sheet", Actions: []nativeui.Action{{ID: "speak", Label: "Speak sheet", Primary: true}}, Text: "Modal sheet content"}, nil
			},
			Actions:  map[string]nativeui.Handle{"speak": speak("Sheet message", "")},
			Services: map[string]nativeui.ServiceRespond{"speak": settle},
		},
		nativeui.Route{Path: "/other", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Other", Tabs: tabs, ActiveTab: "other", Text: "Second tab"}, nil
		}},
	)
	mustErr(t, err)
	f.app = app
	return f
}

func (f *speechFixture) desktopApp() App {
	return App{
		Name: "Speech", ID: "dev.example.speech", Root: f.app.Root, Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) { return f.runtime.CommandJSON(context.Background(), payload) },
	}
}

func TestSpeechHelloDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, renderer   string
		speaker, wantTTS bool
	}{
		{"win32 with speaker", "win32", true, true}, {"win32 without speaker", "win32", false, false},
		{"gpu with speaker", "gpu", true, true}, {"gpu without speaker", "gpu", false, false},
		{"gtk with speaker", "gtk", true, false}, {"appkit with speaker", "appkit", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpeechFixture(t)
			app := f.desktopApp()
			var hello *nativeui.Hello
			orig := app.Command
			app.Command = func(payload string) (string, error) {
				var cmd nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &cmd))
				if cmd.Kind == "hello" {
					hello = cmd.Hello
				}
				return orig(payload)
			}
			renderer := testRenderer
			renderer.Name, renderer.Capabilities = tc.renderer, maps.Clone(testRenderer.Capabilities)
			surface := &serviceSurface{}
			if tc.speaker {
				surface.services.SpeakText = func(context.Context, speech.Request, func(nativeui.ServiceResult)) {}
			}
			c := NewController(renderer, app, surface, inline)
			c.Start(t.TempDir())
			defer c.Shutdown()
			mustErrIf(t, hello == nil, "missing hello command")
			if gotTTS := hello.Capabilities[nativeui.CapabilityTextToSpeech] == nativeui.SupportAvailable; gotTTS != tc.wantTTS {
				t.Fatalf("text-to-speech available = %t, want %t", gotTTS, tc.wantTTS)
			}
			if tc.wantTTS && !slices.Equal(hello.Operations[nativeui.CapabilityTextToSpeech], []string{string(speech.Speak)}) {
				t.Fatalf("text-to-speech operations = %v, want [speak]", hello.Operations[nativeui.CapabilityTextToSpeech])
			}
			mustErrIf(t, hello.Capabilities[nativeui.CapabilitySpeechRecognition] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilitySpeechRecognition]) != 0,
				"speech-recognition must never be advertised on desktop: %+v", hello)
		})
	}
}

func TestSpeechDispatchBusyGuardAndDraftPreservation(t *testing.T) {
	f := newSpeechFixture(t)
	var gotCtx context.Context
	var gotReq speech.Request
	var done func(nativeui.ServiceResult)
	calls := 0
	surface := &serviceSurface{services: DesktopServices{
		SpeakText: func(ctx context.Context, req speech.Request, answer func(nativeui.ServiceResult)) {
			calls++
			gotCtx, gotReq, done = ctx, req, answer
		},
	}}
	c := NewController(testRenderer, f.desktopApp(), surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()
	c.OpenRow(0, 0)
	c.Edit(1, "body", "unsaved draft to speak")
	initial, _ := c.State(1)
	c.Action(1, "speak")
	if calls != 1 || !c.SpeakingText() || !c.Busy() || gotCtx.Err() != nil || gotReq.Operation != speech.Speak || gotReq.Text != "unsaved draft to speak" || gotReq.Language != "en-US" {
		t.Fatalf("speech start: calls=%d speaking=%t busy=%t req=%+v", calls, c.SpeakingText(), c.Busy(), gotReq)
	}
	c.Action(1, "speak")
	mustErrIf(t, calls != 1, "busy guard allowed concurrent speech: calls=%d", calls)
	done(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished.", Transcript: "must be stripped"})
	state, _ := c.State(1)
	if c.SpeakingText() || c.Busy() || len(f.outcomes) != 1 || f.outcomes[0].Status != nativeui.EffectCompleted || f.outcomes[0].Transcript != "" {
		t.Fatalf("speech settle: speaking=%t busy=%t outcomes=%+v", c.SpeakingText(), c.Busy(), f.outcomes)
	}
	mustErrIf(t, state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved draft to speak" || f.drafts[0] != "unsaved draft to speak",
		"speech disturbed editor draft: %+v", state)
	c.Action(1, "speak")
	cancelCtx, lateDone := gotCtx, done
	c.CancelSpeech()
	if cancelCtx.Err() != context.Canceled || c.SpeakingText() || c.Busy() || len(f.outcomes) != 2 || f.outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("explicit cancel failed: err=%v outcomes=%+v", cancelCtx.Err(), f.outcomes)
	}
	lateDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	mustErrIf(t, len(f.outcomes) != 2, "late callback settled after cancel: %+v", f.outcomes)
}

func TestSpeechCancelsOnNavigationSheetCloseAndShutdown(t *testing.T) {
	f := newSpeechFixture(t)
	var gotCtx context.Context
	var done func(nativeui.ServiceResult)
	surface := &serviceSurface{services: DesktopServices{
		SpeakText: func(ctx context.Context, _ speech.Request, answer func(nativeui.ServiceResult)) {
			gotCtx, done = ctx, answer
		},
	}}
	c := NewController(testRenderer, f.desktopApp(), surface, inline)
	c.Start(t.TempDir())
	wantCancel := func(label string, ctx context.Context, want int) {
		t.Helper()
		if ctx.Err() != context.Canceled || c.SpeakingText() || len(f.outcomes) != want || f.outcomes[want-1].Status != nativeui.EffectCancelled {
			t.Fatalf("%s: err=%v speaking=%t outcomes=%+v", label, ctx.Err(), c.SpeakingText(), f.outcomes)
		}
	}
	c.OpenRow(0, 0)
	c.Action(1, "speak")
	ctx := gotCtx
	c.Back()
	wantCancel("Back", ctx, 1)
	if c.Depth() != 1 {
		t.Fatalf("Back depth=%d", c.Depth())
	}
	c.OpenRow(0, 0)
	c.Action(1, "speak")
	ctx = gotCtx
	c.OpenRow(0, 1)
	wantCancel("OpenRow", ctx, 2)
	if st, ok := c.State(1); !ok || st.Route != "/note/2" {
		t.Fatalf("OpenRow route: ok=%t state=%+v", ok, st)
	}
	c.Back()
	c.Action(0, "speak")
	ctx = gotCtx
	c.OpenTab(1)
	wantCancel("OpenTab", ctx, 3)
	if c.Frame(true).ActiveTab != 1 {
		t.Fatalf("OpenTab active=%d", c.Frame(true).ActiveTab)
	}
	c.OpenTab(0)
	c.Action(0, "sheet")
	c.Action(1, "speak")
	ctx = gotCtx
	c.OpenRow(0, 1)
	if ctx.Err() != nil || !c.SpeakingText() || len(f.outcomes) != 3 {
		t.Fatalf("OpenRow behind modal sheet disturbed sheet speech: err=%v speaking=%t outcomes=%+v", ctx.Err(), c.SpeakingText(), f.outcomes)
	}
	c.CloseSheet()
	wantCancel("CloseSheet", ctx, 4)
	mustErrIf(t, c.Frame(true).Sheet != nil, "CloseSheet left sheet open")
	c.OpenRow(0, 0)
	c.Edit(1, "body", "protected draft")
	c.Action(1, "speak")
	ctx, coveredDone := gotCtx, done
	c.status, c.sheetAt = "Sheet status", len(c.stack)
	c.stack = append(c.stack, &session{instance: "sheet-inst", screen: nativeui.Screen{Title: "Modal", Text: "Covering"}})
	coveredDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."})
	wantCancel("covered screen", ctx, 5)
	mustErrIf(t, c.status != "Sheet status" || c.sheetAt != 2, "stale settlement disturbed modal sheet: status=%q sheetAt=%d", c.status, c.sheetAt)
	if st, _ := c.State(1); st.Values["body"] != "protected draft" || !st.Dirty {
		t.Fatalf("stale settlement disturbed draft: %+v", st)
	}
	c.stack, c.sheetAt = c.stack[:2], -1
	surface.answer = "stay"
	c.Action(1, "speak")
	ctx = gotCtx
	closed := 0
	c.Close(func() { closed++ })
	wantCancel("Close", ctx, 6)
	if closed != 0 || len(surface.prompts) != 1 {
		t.Fatalf("Close did not ask draft decision: closed=%d prompts=%d", closed, len(surface.prompts))
	}
	c.Frame(true)
	c.Action(0, "speak")
	ctx = gotCtx
	c.status = "Detail status"
	c.Frame(false)
	wantCancel("narrow window", ctx, 7)
	mustErrIf(t, c.status != "Detail status", "stale narrow cancellation overwrote detail status: %q", c.status)
	c.Action(1, "speak")
	ctx = gotCtx
	c.status = "Foreground status"
	c.SetWindowVisible(false)
	wantCancel("hide window", ctx, 8)
	mustErrIf(t, c.status != "Foreground status", "stale hide cancellation overwrote status: %q", c.status)
	if st, _ := c.State(1); st.Values["body"] != "protected draft" || !st.Dirty {
		t.Fatalf("hiding window disturbed draft: %+v", st)
	}
	c.Action(1, "speak")
	if c.SpeakingText() || len(f.outcomes) != 9 || f.outcomes[8].Status != nativeui.EffectCancelled {
		t.Fatalf("speech started while window was hidden: speaking=%t outcomes=%+v", c.SpeakingText(), f.outcomes)
	}
	c.SetWindowVisible(true)
	c.Action(1, "speak")
	shutdownCtx, shutdownDone := gotCtx, done
	mustErr(t, c.Shutdown())
	shutdownDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if shutdownCtx.Err() != context.Canceled || c.SpeakingText() || c.Busy() || len(f.outcomes) != 9 {
		t.Fatalf("Shutdown did not cancel speech and discard late callback: err=%v outcomes=%+v", shutdownCtx.Err(), f.outcomes)
	}
}

func TestOCRAdvertiseGating(t *testing.T) {
	sample := func(context.Context, ocr.Request, func(ocr.Result, error)) {}
	for _, tc := range []struct {
		name       string
		renderer   string
		recognize  func(context.Context, ocr.Request, func(ocr.Result, error))
		wantAdvert bool
	}{
		{"win32 available", "win32", sample, true},
		{"win32 unavailable", "win32", nil, false},
		{"gpu available", "gpu", sample, true},
		{"gpu unavailable", "gpu", nil, false},
		{"gtk ignored", "gtk", sample, false},
		{"appkit ignored", "appkit", sample, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := &nativeui.Hello{Renderer: tc.renderer}
			DesktopServices{RecognizeText: tc.recognize}.advertise(hello)
			gotCap := hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable
			gotOp := slices.Equal(hello.Operations[nativeui.CapabilityOCR], []string{ocr.Recognize})
			mustErrIf(t, gotCap != tc.wantAdvert || gotOp != tc.wantAdvert, "advertise(%q): cap=%t op=%t, want %t (%+v)", tc.renderer, gotCap, gotOp, tc.wantAdvert, hello)
		})
	}
}

func TestWin32OCRDispatchCancellationAndOwnerLoss(t *testing.T) {
	var pngBytes bytes.Buffer
	mustErr(t, png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))))
	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Editor",
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}}, Draft: &nativeui.Draft{Key: "editor"}},
				Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}, {ID: "sheet", Label: "Open sheet"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
				doc := files.Document{Name: "private.png", MediaType: "image/png", Data: bytes.Clone(pngBytes.Bytes())}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			ocr.Recognize: func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				if req.Values["body"] != "unsaved draft" {
					t.Errorf("OCR continuation saw body=%q, want unsaved draft", req.Values["body"])
				}
				if outcome.OCR != nil {
					return nativeui.Result{Announcement: outcome.OCR.Text}, nil
				}
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/sheet",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Attachment",
				Text:    "Sample",
				Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
				doc := files.Document{Name: "sheet.png", MediaType: "image/png", Data: bytes.Clone(pngBytes.Bytes())}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			ocr.Recognize: func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{}, nil
			},
		},
	})
	mustErr(t, err)
	var rt *nativeui.Runtime
	var hello *nativeui.Hello
	app := App{
		Name: "Editor", ID: "dev.example.win32ocr", Root: appDef.Root, Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return rt.CommandJSON(t.Context(), payload)
		},
	}
	win32 := Renderer{Name: "win32", Label: "Windows", Capabilities: maps.Clone(testRenderer.Capabilities)}
	win32.Capabilities[nativeui.CapabilitySheets] = nativeui.SupportAvailable
	var worker context.Context
	var answer func(ocr.Result, error)
	var calls int
	surface := &serviceSurface{services: DesktopServices{
		RecognizeText: func(ctx context.Context, req ocr.Request, done func(ocr.Result, error)) {
			calls++
			worker, answer = ctx, done
			mustErrIf(t, !bytes.Equal(req.Image.Data, pngBytes.Bytes()), "recognizer received different image bytes")
		},
	}}
	c := NewController(win32, app, surface, inline)
	c.Start(t.TempDir())
	mustErrIf(t, hello == nil || hello.Renderer != "win32" || hello.Capabilities[nativeui.CapabilityOCR] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOCR], []string{ocr.Recognize}),
		"win32 hello did not advertise OCR: %+v", hello)
	c.Edit(0, "body", "unsaved draft")
	c.Action(0, ocr.Recognize)
	if calls != 1 || !c.RecognizingText() || worker.Err() != nil {
		t.Fatalf("OCR did not start: calls=%d recognizing=%t err=%v", calls, c.RecognizingText(), worker.Err())
	}
	late := answer
	c.CancelTextRecognition()
	mustErrIf(t, c.RecognizingText() || worker.Err() == nil || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled,
		"cancel did not settle cleanly: outcomes=%+v", outcomes)
	c.Action(0, ocr.Recognize)
	late(ocr.Result{Text: "stale"}, nil)
	mustErrIf(t, !c.RecognizingText() || len(outcomes) != 1, "late callback disturbed the newer OCR request")
	answer(ocr.Result{Text: "SAMPLE TEXT"}, nil)
	mustErrIf(t, c.RecognizingText() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCompleted || outcomes[1].OCR == nil || outcomes[1].OCR.Text != "SAMPLE TEXT",
		"OCR completion failed: outcomes=%+v", outcomes)
	c.Action(0, "sheet")
	if c.Frame(true).Sheet == nil {
		t.Fatalf("sheet did not open: status=%q alerts=%v", c.Frame(true).Status, surface.alerts)
	}
	c.Action(1, ocr.Recognize)
	mustErrIf(t, !c.RecognizingText() || calls != 3, "sheet OCR did not start: calls=%d", calls)
	sheetLate := answer
	c.CloseSheet()
	if worker.Err() == nil || c.RecognizingText() || c.Frame(true).Sheet != nil || len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("CloseSheet did not cancel sheet OCR and dismiss sheet: sheet=%v outcomes=%+v", c.Frame(true).Sheet, outcomes)
	}
	sheetLate(ocr.Result{Text: "late sheet"}, nil)
	mustErrIf(t, len(outcomes) != 3, "late sheet OCR completion reached continuation")
	c.Action(0, ocr.Recognize)
	mustErrIf(t, !c.RecognizingText() || calls != 4, "final OCR did not start: calls=%d", calls)
	mustErr(t, c.Shutdown())
	answer(ocr.Result{Text: "after shutdown"}, nil)
	mustErrIf(t, worker.Err() == nil || c.Busy() || c.RecognizingText() || len(outcomes) != 3, "Shutdown did not revoke OCR and discard late completion: outcomes=%+v", outcomes)
}
