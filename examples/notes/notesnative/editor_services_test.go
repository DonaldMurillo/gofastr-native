package notesnative

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestContactPickerAppendsToLatestDraftOnce(t *testing.T) {
	startApp(t)
	note, err := Save("", "Original", "Saved text")
	if err != nil {
		t.Fatal(err)
	}
	connection := hello(t, "uikit", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityContacts: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable,
	})
	open := nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID}
	editor := showcaseCommand(t, open)
	command := nativeui.Command{Connection: connection, Instance: editor.Instance, Action: "contacts-multiple", RequestID: "pick",
		Revision: 1, Values: map[string]string{"title": "Unsaved", "body": "First edit", "pinned": "true", "tag": "work"}}
	picker := filesAction(t, command)
	if picker.ServiceID == "" || !picker.Response.Service.Contacts.Multiple {
		t.Fatal("expected a multiple-contact picker")
	}
	command.Kind, command.ServiceID, command.RequestID = "service-result", picker.ServiceID, "picked"
	command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Contacts: &contacts.Selection{Contacts: []contacts.Contact{
		{ID: "one", GivenName: "Ada", FamilyName: "Lovelace", Phones: []contacts.Labeled{{Value: "+123"}, {Value: "+456"}}},
		{ID: "two", GivenName: "Grace", FamilyName: "Hopper"},
		{ID: "three", Phones: []contacts.Labeled{{Value: "+789"}}},
	}}}
	if reply := showcaseCommand(t, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind, command.Revision, command.Values["body"] = "complete", 2, "Edited again  \n"
	want := maps.Clone(editor.Editor.Values)
	maps.Copy(want, command.Values)
	want["body"] += "Ada Lovelace +123 +456\nGrace Hopper\n+789"
	for range 2 {
		reply := showcaseCommand(t, command)
		if reply.Error != nil || reply.Response.Saved != nil || reply.Response.ClearDraft ||
			reply.Response.Announcement != "Picked: Ada Lovelace +123 +456, Grace Hopper, +789" ||
			!reply.Editor.Dirty || !reply.Editor.DraftStored || reply.Editor.CanLeave ||
			!maps.Equal(reply.Editor.Baseline, editor.Editor.Baseline) || !maps.Equal(reply.Editor.Values, want) {
			t.Fatalf("contact completion: %+v, editor %+v", reply, reply.Editor)
		}
	}
	saved, err := Get(note.ID)
	if err != nil || saved.Title != "Original" || saved.Body != "Saved text" {
		t.Fatalf("picker changed the saved note: %+v, %v", saved, err)
	}
	reopened := showcaseCommand(t, open)
	if !reopened.Editor.Restored || !maps.Equal(reopened.Editor.Values, want) {
		t.Fatalf("contact draft did not reopen: %+v", reopened.Editor)
	}
}

func TestSingleContactInNewNote(t *testing.T) {
	startApp(t)
	connection := hello(t, "uikit", map[nativeui.Capability]nativeui.Support{nativeui.CapabilityContacts: nativeui.SupportAvailable})
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	command := nativeui.Command{Connection: connection, Instance: editor.Instance, Action: "contacts", RequestID: "pick", Values: map[string]string{"title": "Guests"}}
	picker := filesAction(t, command)
	command.RequestID = "picked"
	reply := serviceResult(t, command, picker.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted,
		Contacts: &contacts.Selection{Contacts: []contacts.Contact{{ID: "one", GivenName: "Ada"}}}})
	if !reply.Editor.Dirty || reply.Editor.Values["body"] != "Ada" || reply.Editor.Baseline["body"] != "" {
		t.Fatalf("first contact: %+v", reply.Editor)
	}
	command.RequestID, command.Values = "pick-again", reply.Editor.Values
	picker = filesAction(t, command)
	command.RequestID = "cancel"
	cancelled := serviceResult(t, command, picker.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCancelled})
	if !maps.Equal(cancelled.Editor.Values, reply.Editor.Values) || !cancelled.Editor.Dirty {
		t.Fatalf("cancel changed the draft: %+v", cancelled.Editor)
	}
}

func TestContactCompletionRetryAndDeletion(t *testing.T) {
	startApp(t)
	connection := hello(t, "webview", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityContacts: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable,
	})
	open := nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"}
	editor := showcaseCommand(t, open)
	command := nativeui.Command{Connection: connection, Instance: editor.Instance, Action: "contacts", RequestID: "pick",
		Revision: 2, Values: map[string]string{"title": "Guests", "body": "First edit"}}
	picker := filesAction(t, command)
	command.RequestID = "picked"
	first := serviceResult(t, command, picker.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted,
		Contacts: &contacts.Selection{Contacts: []contacts.Contact{{ID: "one", GivenName: "Ada"}}}})
	if !first.DraftAppended || first.Editor.Values["body"] != "First edit\nAda" {
		t.Fatalf("first completion: %+v", first.Editor)
	}
	command.Kind, command.Revision, command.UnappliedRevision = "complete", 3, &first.Revision
	command.Values["body"] = "Newer edit\n"
	var retry nativeui.Reply
	for range 2 {
		retry = showcaseCommand(t, command)
		if retry.Error != nil || !retry.DraftAppended || !retry.Editor.DraftStored || retry.Editor.Values["body"] != "Newer edit\nAda" {
			t.Fatalf("retry: %+v, editor %+v", retry, retry.Editor)
		}
	}
	// The retry also raced input. Both checkpoints precede Check completion.
	command.Kind, command.Revision, command.UnappliedRevision = "checkpoint", 4, &retry.Revision
	command.Values["body"] = "Newer edit 2"
	for range 2 {
		kept := showcaseCommand(t, command)
		if kept.Error != nil || !kept.Editor.DraftStored || kept.Editor.Values["body"] != "Newer edit 2\nAda" {
			t.Fatalf("checkpoint: %+v, editor %+v", kept, kept.Editor)
		}
	}
	late := command
	command.Kind = "complete"
	recovered := showcaseCommand(t, command)
	if recovered.Error != nil || !recovered.DraftAppended || recovered.Editor.Values["body"] != "Newer edit 2\nAda" {
		t.Fatalf("recovery: %+v, editor %+v", recovered, recovered.Editor)
	}
	if delayed := showcaseCommand(t, late); delayed.Error == nil || delayed.Error.Code != "stale" {
		t.Fatalf("accepted an outdated checkpoint after recovery: %+v", delayed)
	}
	// The same text is now deliberate. A normal completion read must respect it.
	command.Revision, command.UnappliedRevision = 5, nil
	for range 2 {
		deleted := showcaseCommand(t, command)
		if deleted.Error != nil || deleted.DraftAppended || deleted.Editor.Values["body"] != "Newer edit 2" {
			t.Fatalf("deletion: %+v, editor %+v", deleted, deleted.Editor)
		}
	}
	if restored := showcaseCommand(t, open); !restored.Editor.Restored || restored.Editor.Values["body"] != "Newer edit 2" {
		t.Fatalf("reopened draft: %+v", restored.Editor)
	}
}

func TestContactPickerDraftLimit(t *testing.T) {
	startApp(t)
	body := strings.Repeat("x", 550000)
	note, err := Save("", "Large draft", body)
	if err != nil {
		t.Fatal(err)
	}
	connection := hello(t, "webview", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityContacts: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable,
	})
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	command := nativeui.Command{Connection: connection, Instance: editor.Instance, Action: "contacts", RequestID: "pick", Values: editor.Editor.Values}
	picker := filesAction(t, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "picked", picker.ServiceID
	command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted,
		Contacts: &contacts.Selection{Contacts: []contacts.Contact{{ID: "one", GivenName: "Ada"}}}}
	if result := showcaseCommand(t, command); result.Error != nil {
		t.Fatal(result.Error)
	}
	command.Kind = "complete"
	reply := showcaseCommand(t, command)
	if reply.Error == nil || reply.Error.Code != "draft" || reply.Response == nil || reply.Response.Announcement != "" ||
		!reply.DraftAppended || reply.Editor.DraftStored || !reply.Editor.Dirty || reply.Editor.CanLeave ||
		reply.Editor.Baseline["body"] != body || reply.Editor.Values["body"] != body+"\nAda" {
		t.Fatalf("expected a storage error with the appended draft in memory, got %v", reply.Error)
	}
	command.Kind, command.Revision, command.Values["body"] = "checkpoint", 1, "Shorter text"
	if edited := showcaseCommand(t, command); edited.Error != nil || !edited.Editor.DraftStored || edited.Editor.Values["body"] != "Shorter text" {
		t.Fatalf("could not edit and store a shorter draft: %v", edited.Error)
	}
}

func TestCalendarEditorNegotiation(t *testing.T) {
	startApp(t)
	note, err := Save("", "Calendar", "Saved text")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name       string
		support    nativeui.Support
		operations []string
		want       bool
	}{
		{"omitted", "", nil, false},
		{"unavailable", nativeui.SupportUnavailable, nil, false},
		{"capability only", nativeui.SupportAvailable, nil, true},
		{"no editor", nativeui.SupportAvailable, []string{"read"}, false},
		{"editor", nativeui.SupportAvailable, []string{"edit"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			handshake := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: maps.Clone(baseCapabilities)}
			if test.support != "" {
				handshake.Capabilities[nativeui.CapabilityCalendar] = test.support
			}
			if test.operations != nil {
				handshake.Operations = map[nativeui.Capability][]string{nativeui.CapabilityCalendar: test.operations}
			}
			connected := showcaseCommand(t, nativeui.Command{Kind: "hello", Hello: handshake})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			for _, route := range []string{"/notes/new", "/notes/" + note.ID} {
				editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connected.Connection, Route: route})
				if editor.Error != nil || slices.ContainsFunc(editor.Screen.Actions, func(a nativeui.Action) bool { return a.ID == "calendar" }) != test.want {
					t.Fatalf("unexpected calendar visibility on %s: %+v", route, editor)
				}
				command := nativeui.Command{Kind: "action", Connection: connected.Connection, Instance: editor.Instance, RequestID: "event", Action: "calendar", Values: map[string]string{"title": "Calendar"}}
				if !test.want {
					if reply := showcaseCommand(t, command); reply.Error == nil || reply.Response != nil {
						t.Fatalf("hidden calendar action admitted: %+v", reply)
					}
					continue
				}
				shown := filesAction(t, command)
				if shown.ServiceID == "" || shown.Response.Service.Calendar.Operation != calendar.Edit {
					t.Fatalf("calendar editor unavailable: %+v", shown)
				}
				command.RequestID = "closed"
				serviceResult(t, command, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCancelled})
			}
		})
	}
}

func TestLegacyCalendarDispatchWithoutHandshake(t *testing.T) {
	startApp(t)
	encoded, err := Dispatch("/notes/new", "calendar", `{"title":"Calendar"}`)
	var response nativeui.Response
	if err != nil || json.Unmarshal([]byte(encoded), &response) != nil || response.Service == nil ||
		response.Service.Calendar == nil || response.Service.Calendar.Operation != calendar.Edit {
		t.Fatalf("legacy calendar dispatch: %s, %v", encoded, err)
	}
}
