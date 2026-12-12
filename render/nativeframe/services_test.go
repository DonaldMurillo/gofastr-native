package nativeframe

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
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
		hello.Capabilities[nativeui.CapabilitySharing] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilitySharing]) != 0 {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	c.Action(0, "open")
	c.Action(0, "read")
	if c.Frame(true).Panes[0].Form.Status != "This window cannot read the clipboard." || len(f.Calls) != 1 {
		t.Fatal("a read was issued to a write-only host")
	}
	c.Action(0, "copy")
	if len(f.Calls) != 2 || f.Calls[0].Outcome.Status != nativeui.EffectUnsupported || f.Calls[1].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("outcomes and foreground ownership: %+v", f.Calls)
	}
}

func TestClipboardReadHostOutcomes(t *testing.T) {
	for _, test := range []struct {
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
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
			reads := 0
			surface := &serviceSurface{services: DesktopServices{
				ReadClipboard: func() nativeui.ServiceResult { reads++; return test.outcome },
				WriteClipboard: func(string) bool {
					t.Error("reading the clipboard invoked a write")
					return false
				},
			}}
			c := NewController(testRenderer, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			initial, _ := c.State(0)
			c.Edit(0, "body", "unsaved draft")
			surface.fire()
			if reads != 0 {
				t.Fatal("opening and editing the form read the clipboard")
			}
			c.Action(0, "read")
			state, _ := c.State(0)
			if reads != 1 || len(f.Calls) != 1 || c.Busy() || state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved draft" {
				t.Fatalf("read count %d, continuation count %d, editor %+v", reads, len(f.Calls), state)
			}
			got := f.Calls[0].Outcome
			var wantClipboard *sharing.ClipboardResult
			if test.want == nativeui.EffectCompleted {
				wantClipboard = test.outcome.Clipboard
			}
			if got.Status != test.want || got.Permission != test.outcome.Permission ||
				!reflect.DeepEqual(got.Clipboard, wantClipboard) || c.Frame(true).Status != test.message {
				t.Fatalf("outcome %s, status %q", got.Status, c.Frame(true).Status)
			}
		})
	}
}

func TestClipboardReadResultRecovery(t *testing.T) {
	for _, delivered := range []bool{true, false} {
		name := "result lost"
		if delivered {
			name = "acknowledgement lost"
		}
		t.Run(name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root}
			var results int
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err != nil {
					t.Fatal(err)
				}
				if command.Kind != "service-result" {
					return f.Command(payload)
				}
				results++
				if delivered {
					if _, err := f.Command(payload); err != nil {
						t.Fatal(err)
					}
				}
				return "", errors.New("lost service-result response")
			}
			const clipboard = "transient clipboard sample"
			reads := 0
			surface := &serviceSurface{services: DesktopServices{ReadClipboard: func() nativeui.ServiceResult {
				reads++
				return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: clipboard}, Message: "Read text from the clipboard."}
			}}}
			dir := t.TempDir()
			c := NewController(testRenderer, app, surface, inline)
			c.Start(dir)
			initial, _ := c.State(0)
			c.Edit(0, "body", "unsaved draft")
			c.Action(0, "read")
			state, _ := c.State(0)
			wantCalls, wantMessage := 0, serviceUnconfirmed
			frame := c.Frame(true)
			message := frame.Panes[0].Form.Status
			if delivered {
				wantCalls, wantMessage, message = 1, "Read text from the clipboard.", frame.Status
			}
			if reads != 1 || results != 1 || len(f.Calls) != wantCalls || c.Busy() || message != wantMessage {
				t.Fatalf("reads %d, result commands %d, continuation calls %d, status %q", reads, results, len(f.Calls), message)
			}
			if state.Instance != initial.Instance || state.Values["body"] != "unsaved draft" || !state.Dirty {
				t.Fatalf("editor changed during recovery: %+v", state)
			}
			if err := c.Shutdown(); err != nil {
				t.Fatal(err)
			}
			c = NewController(testRenderer, app, surface, inline)
			c.Start(dir)
			defer c.Shutdown()
			restored, _ := c.State(0)
			if restored.Values["body"] != "unsaved draft" || reads != 1 {
				t.Fatal("restoring the draft copied or reread clipboard text")
			}
		})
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
	services := DesktopServices{WriteClipboard: unreachable, OpenURL: unreachable,
		ShareText:  func(_, text string, _ func(nativeui.EffectStatus)) { t.Errorf("platform received %d bytes", len(text)) },
		ShareFiles: func(sharing.Request, func(nativeui.EffectStatus)) { t.Error("platform received an invalid file share") },
	}
	file := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("text")}
	tooMany := make([]files.Document, sharing.MaxFiles+1)
	for i := range tooMany {
		tooMany[i] = file
	}
	full := file
	full.Data = make([]byte, sharing.MaxBytes)
	invalidShares := [][]files.Document{tooMany, {full, file}}
	for _, name := range []string{".", "..", "../a.txt", "..\\a.txt", "bad\x00name"} {
		doc := file
		doc.Name = name
		invalidShares = append(invalidShares, []files.Document{doc})
	}
	badMedia := file
	badMedia.MediaType = "invalid"
	invalidShares = append(invalidShares, []files.Document{badMedia})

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
	for _, documents := range invalidShares {
		requests = append(requests, nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{Files: documents}})
	}
	for _, request := range requests {
		services.perform(request, func(outcome nativeui.ServiceResult) {
			if outcome.Status != nativeui.EffectFailed {
				t.Errorf("invalid service reported %+v", outcome)
			}
		})
	}
}

func TestShareServiceHandoffAndRepeat(t *testing.T) {
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var answer func(nativeui.EffectStatus)
	var sent []string
	surface := &serviceSurface{services: DesktopServices{ShareText: func(title, text string, done func(nativeui.EffectStatus)) {
		if title != "Editor text" {
			t.Errorf("share title = %q", title)
		}
		sent = append(sent, text)
		answer = done
	}}}
	hello := &nativeui.Hello{}
	surface.services.advertise(hello)
	if hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareText}) ||
		hello.Capabilities[nativeui.CapabilityShare] == nativeui.SupportAvailable {
		t.Fatalf("sharing advertisement: %+v", hello)
	}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()
	initial, _ := c.State(0)
	if answer != nil {
		t.Fatal("opening the editor called the share host")
	}

	text := "first draft 🎵"
	for _, test := range []struct {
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
		if answer == nil || !c.Busy() || len(sent) != len(f.Calls)+1 {
			t.Fatal("share did not own the foreground while awaiting the host")
		}
		c.Action(0, "share")
		if len(sent) != len(f.Calls)+1 {
			t.Fatal("a second share ran while the first was pending")
		}
		admitted := text
		text += " edited"
		c.Edit(0, "body", text)
		before := len(f.Calls)
		if test.status == nativeui.EffectCompleted {
			c.Edit(0, "url", "")
		}
		answer(test.status)
		answer(nativeui.EffectFailed)
		if test.status == nativeui.EffectCompleted {
			if !c.Busy() || len(f.Calls) != before || c.Frame(true).Panes[0].Form.Fields[1].Error == "" {
				t.Fatal("the share outcome did not wait for a correctable editor error")
			}
			c.Edit(0, "url", "https://example.org/corrected")
			surface.fire()
		}
		if c.Busy() || len(sent) != len(f.Calls) || sent[len(sent)-1] != admitted {
			t.Fatalf("host calls %d, continuations %d, busy %v", len(sent), len(f.Calls), c.Busy())
		}
		call := f.Calls[len(f.Calls)-1]
		if call.Request.ServiceValues["body"] != admitted || call.Request.Values["body"] != text ||
			!reflect.DeepEqual(call.Outcome, nativeui.ServiceResult{Status: test.status, Message: test.message}) {
			t.Fatalf("unexpected share continuation: %+v", call)
		}
		state, _ := c.State(0)
		if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != text || c.Frame(true).Status != test.message {
			t.Fatalf("editor after sharing: %+v, status %q", state, c.Frame(true).Status)
		}
		answer = nil
	}
}

func TestShareWithAttachmentIsUnsupported(t *testing.T) {
	services := DesktopServices{ShareText: func(_, _ string, _ func(nativeui.EffectStatus)) {
		t.Fatal("a share containing an attachment reached the host")
	}}
	request := nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{Text: "text", Files: []files.Document{
		{Name: "example.txt", MediaType: "text/plain", Data: []byte("file")},
	}}}
	services.perform(request, func(outcome nativeui.ServiceResult) {
		if outcome.Status != nativeui.EffectUnsupported || outcome.Message != "This window cannot share attachments." {
			t.Fatalf("share with attachments reported %+v", outcome)
		}
	})
}

func TestShareFilesContinuesWithCurrentDraft(t *testing.T) {
	f := framefixture.NewFileSharing(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var sent []sharing.Request
	var answer func(nativeui.EffectStatus)
	surface := &serviceSurface{services: DesktopServices{ShareFiles: func(request sharing.Request, done func(nativeui.EffectStatus)) {
		sent = append(sent, request)
		answer = done
	}}}
	hello := &nativeui.Hello{}
	surface.services.advertise(hello)
	if hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareFiles}) {
		t.Fatalf("file-only sharing advertisement: %+v", hello)
	}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()
	initial, _ := c.State(0)
	for _, status := range []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectFailed, nativeui.EffectCompleted} {
		c.Edit(0, "body", "admitted draft")
		c.Action(0, "share")
		c.Action(0, "share")
		if !c.Busy() || answer == nil || len(sent) != len(f.Calls)+1 {
			t.Fatal("the controller did not hold the admitted share")
		}
		payload := sent[len(sent)-1]
		if len(payload.Files) != 1 || payload.Files[0].Name != "draft.txt" || string(payload.Files[0].Data) != "admitted draft" {
			t.Fatalf("unexpected admitted payload: %+v", payload)
		}
		c.Edit(0, "body", "current draft")
		answer(status)
		answer(nativeui.EffectCompleted)
		answer = nil
		if len(sent) != len(f.Calls) || c.Busy() {
			t.Fatal("the continuation did not settle exactly once")
		}
		call := f.Calls[len(f.Calls)-1]
		if call.Request.ServiceValues["body"] != "admitted draft" || call.Request.Values["body"] != "current draft" || call.Outcome.Status != status {
			t.Fatalf("unexpected continuation: %+v", call)
		}
		state, _ := c.State(0)
		if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "current draft" {
			t.Fatalf("editor after sharing files: %+v", state)
		}
	}
	if status := c.Frame(true).Status; status != "Files handed to the share chooser. Delivery is unconfirmed." {
		t.Fatalf("file handoff status: %q", status)
	}
}

func TestShareDropsAnswerWhenRuntimeHolderCloses(t *testing.T) {
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var answer func(nativeui.EffectStatus)
	surface := &serviceSurface{services: DesktopServices{
		ShareText:      func(_, _ string, done func(nativeui.EffectStatus)) { answer = done },
		WriteClipboard: func(string) bool { return true },
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()
	c.Action(0, "share")
	if answer == nil {
		t.Fatal("the share was not dispatched")
	}
	c.closeFrom(0)
	answer(nativeui.EffectCancelled)
	if c.Busy() || c.servicePending || len(f.Calls) != 0 {
		t.Fatal("a late share answer kept the foreground or ran a closed continuation")
	}
	c.open(app.Root(), nil, func(s *session) { c.stack = []*session{s} }, func(message string) { t.Fatal(message) })
	c.Action(0, "copy")
	if len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCompleted {
		t.Fatal("the closed share holder blocked a new foreground action")
	}
}

func TestAsyncClipboardAndOpenURLServices(t *testing.T) {
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var readDone, openDone func(nativeui.ServiceResult)
	var openedURL string
	surface := &serviceSurface{services: DesktopServices{
		ReadClipboardAsync: func(_ context.Context, done func(nativeui.ServiceResult)) { readDone = done },
		WriteClipboard:     func(string) bool { return true },
		OpenURLAsync: func(_ context.Context, target string, done func(nativeui.ServiceResult)) {
			openedURL = target
			openDone = done
		},
	}}
	hello := &nativeui.Hello{}
	surface.services.advertise(hello)
	if hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) {
		t.Fatalf("async advertisement: %+v", hello)
	}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()

	c.Edit(0, "body", "unsaved draft")
	c.Action(0, "read")
	if readDone == nil || !c.Busy() {
		t.Fatal("async clipboard read did not hold foreground")
	}
	readDone(nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Message:   "Read text from the clipboard.",
		Clipboard: &sharing.ClipboardResult{Text: "async clip"},
	})
	// Second settlement is ignored.
	readDone(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "late"})
	if c.Busy() || len(f.Calls) != 1 || f.Calls[0].Outcome.Clipboard == nil || f.Calls[0].Outcome.Clipboard.Text != "async clip" {
		t.Fatalf("async clipboard read settlement: busy=%v calls=%+v", c.Busy(), f.Calls)
	}

	c.Action(0, "open")
	if openDone == nil || openedURL != "https://example.org/help" || !c.Busy() {
		t.Fatalf("async open URL did not hold foreground: url=%q", openedURL)
	}
	openDone(nativeui.ServiceResult{Status: nativeui.EffectCancelled})
	openDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if c.Busy() || len(f.Calls) != 2 || f.Calls[1].Outcome.Status != nativeui.EffectCancelled ||
		c.Frame(true).Status != "Opening the link was cancelled." {
		t.Fatalf("async open URL settlement: busy=%v calls=%+v status=%q", c.Busy(), f.Calls, c.Frame(true).Status)
	}
	state, _ := c.State(0)
	if !state.Dirty || state.Values["body"] != "unsaved draft" {
		t.Fatalf("draft changed during async services: %+v", state)
	}

	// Late callback after holder closes is dropped and releases foreground.
	readDone = nil
	c.Action(0, "read")
	if readDone == nil {
		t.Fatal("second async read did not start")
	}
	c.closeFrom(0)
	readDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "late"}})
	if c.Busy() || c.servicePending || len(f.Calls) != 2 {
		t.Fatalf("late async read after close mutated state: busy=%v pending=%v calls=%d", c.Busy(), c.servicePending, len(f.Calls))
	}
}

func TestAsyncClipboardAndOpenURLCancelOnShutdown(t *testing.T) {
	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := App{
		Name:  "Editor",
		ID:    "dev.example.editor",
		Start: f.Start,
		Stop:  f.Stop,
		Root:  f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	var readCtx context.Context
	var readAnswer func(nativeui.ServiceResult)
	surface := &serviceSurface{services: DesktopServices{
		ReadClipboardAsync: func(ctx context.Context, answer func(nativeui.ServiceResult)) {
			readCtx, readAnswer = ctx, answer
		},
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
	if hello == nil ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) {
		t.Fatalf("unexpected async service hello: %+v", hello)
	}
	c.Action(0, "copy")
	c.Edit(0, "url", "https://example.org/docs")
	c.Action(0, "open")
	if len(f.Calls) != 2 {
		t.Fatalf("expected copy and open to settle, got %d calls", len(f.Calls))
	}
	c.Action(0, "read")
	if readCtx == nil || readAnswer == nil || readCtx.Err() != nil {
		t.Fatal("async read did not start with a live context")
	}
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(readCtx.Err(), context.Canceled) {
		t.Fatalf("Controller.Shutdown did not cancel async service context: %v", readCtx.Err())
	}
	readAnswer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "late"}})
	if len(f.Calls) != 2 {
		t.Fatalf("late async callback after Shutdown ran continuation: %+v", f.Calls)
	}
}

func TestMacGPUAsyncClipboardAndOpenURLServices(t *testing.T) {
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root}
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
	var (
		readCtx    context.Context
		readDone   func(nativeui.ServiceResult)
		writeText  string
		writeDone  func(nativeui.ServiceResult)
		openTarget string
		openDone   func(nativeui.ServiceResult)
	)
	surface := &serviceSurface{services: DesktopServices{
		ReadClipboardAsync: func(ctx context.Context, answer func(nativeui.ServiceResult)) {
			readCtx, readDone = ctx, answer
		},
		WriteClipboardAsync: func(_ context.Context, text string, answer func(nativeui.ServiceResult)) {
			writeText, writeDone = text, answer
		},
		OpenURLAsync: func(_ context.Context, url string, answer func(nativeui.ServiceResult)) {
			openTarget, openDone = url, answer
		},
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()

	if hello == nil ||
		hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) ||
		hello.Capabilities[nativeui.CapabilitySharing] == nativeui.SupportAvailable ||
		hello.Capabilities[nativeui.CapabilityPrint] == nativeui.SupportAvailable ||
		hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable {
		t.Fatalf("unexpected async hello: %+v", hello)
	}

	c.Edit(0, "body", "unsaved async draft")
	c.Action(0, "copy")
	if !c.Busy() || writeDone == nil || writeText != "unsaved async draft" {
		t.Fatalf("write was not dispatched asynchronously: busy=%v text=%q", c.Busy(), writeText)
	}
	// Extra clipboard content on a write outcome must be stripped, and duplicate
	// answers must be ignored.
	writeDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Copied to the clipboard.", Clipboard: &sharing.ClipboardResult{Text: "leak"}})
	writeDone(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "duplicate"})
	writeDone = nil
	if c.Busy() || len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[0].Outcome.Clipboard != nil {
		t.Fatalf("unexpected write settlement: busy=%v calls=%+v", c.Busy(), f.Calls)
	}

	c.Action(0, "read")
	if !c.Busy() || readDone == nil || readCtx == nil || readCtx.Err() != nil {
		t.Fatal("read was not dispatched asynchronously")
	}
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
	state, _ := c.State(0)
	if !state.Dirty || state.Values["body"] != "unsaved async draft" || state.Values["url"] != "https://example.org/docs?q=1" {
		t.Fatalf("draft did not survive async services: %+v", state)
	}

	// Closing the owning session must cancel the active async service context.
	c.Action(0, "read")
	if readCtx == nil || readDone == nil || readCtx.Err() != nil {
		t.Fatal("second read was not active")
	}
	c.closeFrom(0)
	if readCtx.Err() == nil {
		t.Fatal("closing the owning session did not cancel the async service context")
	}
	readDone(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "cancelled"})
	if c.Busy() || c.servicePending || len(f.Calls) != 3 {
		t.Fatalf("late cancelled answer corrupted controller state: busy=%v pending=%v calls=%d", c.Busy(), c.servicePending, len(f.Calls))
	}

	// Controller.Shutdown must cancel any active async service context even without closing the session first.
	var openCtx context.Context
	shutdownSurface := &serviceSurface{services: DesktopServices{
		OpenURLAsync: func(ctx context.Context, _ string, _ func(nativeui.ServiceResult)) {
			openCtx = ctx
		},
	}}
	c2 := NewController(testRenderer, app, shutdownSurface, inline)
	c2.Start(t.TempDir())
	c2.Edit(0, "url", "https://example.org/shutdown")
	c2.Action(0, "open")
	if openCtx == nil || openCtx.Err() != nil {
		t.Fatal("open-url async service was not active before shutdown")
	}
	if err := c2.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if openCtx.Err() == nil {
		t.Fatal("Controller.Shutdown did not cancel the active async service context")
	}
}
