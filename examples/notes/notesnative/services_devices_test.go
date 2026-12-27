package notesnative

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/sharein"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func servicesHello(t *testing.T) string {
	t.Helper()
	return hello(t, "uikit", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable,
		nativeui.CapabilityPhotos: nativeui.SupportAvailable, nativeui.CapabilitySharing: nativeui.SupportAvailable,
		nativeui.CapabilityClipboard: nativeui.SupportAvailable, nativeui.CapabilityNotifications: nativeui.SupportAvailable,
		nativeui.CapabilityAudio: nativeui.SupportAvailable, nativeui.CapabilityLive: nativeui.SupportAvailable,
	})
}

func liveVersion(t *testing.T, connection string) string {
	t.Helper()
	reply := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	mustErrIf(t, reply.Error != nil || reply.Screen.Live == nil || reply.Screen.Live.Version == "", "no Notes live version: %+v", reply)
	return reply.Screen.Live.Version
}

func serviceResult(t *testing.T, command nativeui.Command, identifier string, result nativeui.ServiceResult) nativeui.Reply {
	t.Helper()
	command.Kind, command.ServiceID, command.ServiceResult = "service-result", identifier, &result
	return filesActionResult(t, command)
}

func TestNotesDeviceServicesKeepMetadataAndDirtyTextIndependent(t *testing.T) {
	directory := startApp(t)
	connection := servicesHello(t)
	newNote := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	mustErrIf(t, newNote.Response != nil, "opening a note initiated a device service")
	saved := filesAction(t, nativeui.Command{Connection: connection, Instance: newNote.Instance, RequestID: "create", Action: "save", Values: map[string]string{
		"title": "Saved reminder", "body": "Saved body", "reminder_date": "2050-11-05", "reminder_time": "08:15",
	}})
	route := saved.Response.Saved.Route
	noteID := strings.TrimPrefix(route, "/notes/")
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	dirty := map[string]string{"title": "Unsaved title", "body": "Unsaved body", "reminder_date": "2050-11-06", "reminder_time": "09:45"}
	checkpoint := showcaseCommand(t, nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: editor.Instance, Revision: 1, Values: dirty})
	mustErrIf(t, checkpoint.Error != nil || !checkpoint.Editor.Dirty || !checkpoint.Editor.DraftStored, "checkpoint: %+v", checkpoint)
	version := liveVersion(t, connection)
	identifier := ""
	for index, test := range []struct {
		action  string
		status  nativeui.EffectStatus
		message string
	}{
		{"reminder-schedule", nativeui.EffectDenied, "Permission denied"},
		{"reminder-schedule", nativeui.EffectCancelled, "Cancelled"},
		{"reminder-schedule", nativeui.EffectUnsupported, "Notifications unavailable"},
		{"reminder-schedule", nativeui.EffectFailed, "Schedule rejected by device"},
		{"reminder-schedule", nativeui.EffectCompleted, "Scheduled on device"},
		{"reminder-cancel", nativeui.EffectUnsupported, "Cancellation unavailable"},
		{"reminder-cancel", nativeui.EffectCompleted, "Cancellation completed"},
		{"reminder-status", nativeui.EffectCompleted, "Scheduled reminder is pending"},
	} {
		command := nativeui.Command{Connection: connection, Instance: editor.Instance, Revision: 1, Values: dirty, RequestID: fmt.Sprintf("device-%d", index), Action: test.action}
		shown := filesAction(t, command)
		mustErrIf(t, shown.ServiceID == "" || shown.Response.Service == nil || shown.Response.Service.Notification == nil, "no typed notification request: %+v", shown)
		request := shown.Response.Service.Notification
		if identifier == "" {
			identifier = request.Identifier
		}
		mustErrIf(t, request.Identifier != identifier || !strings.HasPrefix(identifier, "notes.reminder."), "reminder identifier is not stable/scoped")
		mustErrIf(t, test.action == "reminder-schedule" && (request.Date != dirty["reminder_date"] || request.Time != dirty["reminder_time"] || request.Route != route),
			"lost local date/time or route: %+v", request)
		if index == 0 {
			forged := command
			forged.Kind, forged.RequestID, forged.ServiceID, forged.ServiceResult = "service-result", "forged-service", "foreign-service", &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
			if reply := showcaseCommand(t, forged); reply.Error == nil {
				t.Fatal("foreign service identity accepted")
			}
		}
		command.RequestID += "-result"
		outcome := nativeui.ServiceResult{Status: test.status, Message: test.message, Identifier: identifier}
		completed := serviceResult(t, command, shown.ServiceID, outcome)
		mustErrIf(t, completed.Response.Saved != nil || completed.Response.ClearDraft || !completed.Editor.Dirty || completed.Editor.Values["title"] != dirty["title"] || completed.Editor.Values["body"] != dirty["body"],
			"device result committed/lost draft: %+v", completed)
		if test.status != nativeui.EffectCompleted && !strings.Contains(completed.Response.Announcement, "No success was confirmed") {
			t.Fatalf("dishonest unsuccessful status: %+v", completed.Response)
		}
		serviceResult(t, command, shown.ServiceID, outcome)
	}
	for _, action := range []string{"share", "copy"} {
		command := nativeui.Command{Connection: connection, Instance: editor.Instance, Revision: 1, Values: dirty, RequestID: action, Action: action}
		shown := filesAction(t, command)
		mustErrIf(t, action == "share" && (shown.Response.Service.Share.Text != "Unsaved title\n\nUnsaved body" || len(shown.Response.Service.Share.Files) != 1 || string(shown.Response.Service.Share.Files[0].Data) != "Unsaved title\n\nUnsaved body"),
			"rich note share lost current text/document")
		mustErrIf(t, action == "copy" && shown.Response.Service.Clipboard.Text != "Unsaved title\n\nUnsaved body", "copy lost current draft")
		command.RequestID += "-result"
		finished := serviceResult(t, command, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted})
		mustErrIf(t, finished.Response.ClearDraft || !finished.Editor.Dirty, "sharing/copy saved the note")
	}
	mustErrIf(t, liveVersion(t, connection) != version, "device outcomes bumped repository version without a write")
	note, err := Get(noteID)
	mustErrIf(t, err != nil || note.Title != "Saved reminder" || note.Body != "Saved body" || note.ReminderDate != "2050-11-05" || note.ReminderTime != "08:15",
		"device flow changed saved note: %+v %v", note, err)
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = servicesHello(t)
	reopened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	mustErrIf(t, !reopened.Editor.Restored || reopened.Editor.Values["title"] != dirty["title"], "service flow did not preserve durable draft")
	status := filesAction(t, nativeui.Command{Connection: connection, Instance: reopened.Instance, RequestID: "status-after-restart", Action: "reminder-status"})
	mustErrIf(t, status.Response.Service.Notification.Identifier != identifier, "restart changed stable reminder identifier")
	serviceResult(t, nativeui.Command{Connection: connection, Instance: reopened.Instance, RequestID: "status-restarted-result"}, status.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectUnsupported})
	mustErrIf(t, liveVersion(t, connection) == version, "restart reused a previous process epoch")
}

func recordedWAV() files.Document { return fixtures.WAV(8000, 4) }

func TestNotesRecordingValidatesPersistsReopensPlaysAndSharesWithoutSavingDraft(t *testing.T) {
	directory := startApp(t)
	note, err := Save("", "Audio note", "Saved body")
	mustErr(t, err)
	connection := servicesHello(t)
	route := "/notes/" + note.ID
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	dirty := map[string]string{"title": "Dirty recording title", "body": "Do not save this body"}
	version := liveVersion(t, connection)
	for _, outcome := range []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectDenied, nativeui.EffectUnsupported} {
		command := nativeui.Command{Connection: connection, Instance: editor.Instance, Revision: 1, Values: dirty, Action: "record", RequestID: "record-" + string(outcome)}
		shown := filesAction(t, command)
		mustErrIf(t, shown.ServiceID == "" || shown.Response.Service.Audio.MaxSeconds != 60 || shown.Response.Service.Audio.MaxBytes != 512<<10, "recording is not bounded")
		command.RequestID += "-result"
		completed := serviceResult(t, command, shown.ServiceID, nativeui.ServiceResult{Status: outcome})
		mustErrIf(t, completed.Response.Navigation != nil || !completed.Editor.Dirty, "unsuccessful recording changed editor/navigation")
	}
	mustErrIf(t, liveVersion(t, connection) != version, "cancelled/denied recording bumped live data")
	empty := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route + "/files"})
	mustErrIf(t, empty.Error != nil || len(empty.Screen.List.Rows) != 0, "unsuccessful recording created an attachment")
	command := nativeui.Command{Connection: connection, Instance: editor.Instance, Revision: 1, Values: dirty, RequestID: "record-valid", Action: "record"}
	shown := filesAction(t, command)
	document := recordedWAV()
	for index, invalid := range []nativeui.ServiceResult{
		{Status: nativeui.EffectCompleted, File: &files.Document{Name: "fake.wav", MediaType: "audio/wav", Data: []byte("not audio")}, DurationMillis: 1},
		{Status: nativeui.EffectCompleted, File: &document, DurationMillis: 60001},
		{Status: nativeui.EffectCompleted, File: &files.Document{Name: "large.wav", MediaType: "audio/wav", Data: make([]byte, (512<<10)+1)}, DurationMillis: 1},
		{Status: nativeui.EffectCancelled, File: &document, DurationMillis: 1},
	} {
		reply := showcaseCommand(t, nativeui.Command{Kind: "service-result", Connection: connection, Instance: editor.Instance, Revision: 1, Values: dirty, RequestID: fmt.Sprintf("invalid-audio-%d", index), ServiceID: shown.ServiceID, ServiceResult: &invalid})
		mustErrIf(t, reply.Error == nil || reply.Error.Code != "validation", "invalid audio admitted: %+v", reply)
	}
	dirty["body"] = "Edited again while recording was pending"
	checkpoint := showcaseCommand(t, nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: editor.Instance, Revision: 2, Values: dirty})
	mustErrIf(t, checkpoint.Error != nil || !checkpoint.Editor.Dirty, "could not edit during recording: %+v", checkpoint)
	command.Revision = 2
	command.RequestID = "record-success"
	completed := serviceResult(t, command, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, File: &document, DurationMillis: 1})
	mustErrIf(t, completed.Response.Navigation == nil || completed.Response.Saved != nil || completed.Response.ClearDraft || !completed.Editor.Dirty || completed.Editor.Values["title"] != dirty["title"],
		"recording lost current draft: %+v", completed)
	attachmentRoute := completed.Response.Navigation.Route
	newVersion := liveVersion(t, connection)
	mustErrIf(t, newVersion == version, "successful recording did not bump live data")
	serviceResult(t, command, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, File: &document, DurationMillis: 1})
	mustErrIf(t, liveVersion(t, connection) != newVersion, "duplicate recording settlement wrote again")
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route + "/files"})
	mustErrIf(t, list.Error != nil || len(list.Screen.List.Rows) != 1, "recording missing or duplicated: %+v", list)
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = servicesHello(t)
	detail := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: attachmentRoute})
	mustErrIf(t, detail.Error != nil || len(screenMedia(t, detail.Screen).Attachments) != 1 || screenMedia(t, detail.Screen).Attachments[0].Audio == nil,
		"no persisted playback: %+v", detail)
	playback := screenMedia(t, detail.Screen).Attachments[0].Audio
	mustErrIf(t, playback.DurationMillis != 1 || !bytes.Equal(playback.File.Data, document.Data) || playback.File.MediaType != "audio/wav",
		"duration or audio bytes did not survive restart")
	share := filesAction(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "share-audio", Action: "share"})
	mustErrIf(t, len(share.Response.Service.Share.Files) != 1 || !bytes.Equal(share.Response.Service.Share.Files[0].Data, document.Data) || share.Response.Service.Share.Files[0].MediaType != "audio/wav",
		"audio sharing leaked private envelope instead of audio")
	serviceResult(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "shared-audio"}, share.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCancelled})
	reopened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	mustErrIf(t, !reopened.Editor.Restored || reopened.Editor.Values["body"] != dirty["body"] || reopened.Screen.Form.Fields[1].Value != "Saved body",
		"recording committed dirty text or lost durable draft")
	remove := filesAction(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "remove-audio", Action: "remove"})
	beforeRemove := liveVersion(t, connection)
	filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: detail.Instance, RequestID: "removed-audio", PresentationID: remove.PresentationID, Choice: "remove"})
	mustErrIf(t, liveVersion(t, connection) == beforeRemove, "successful attachment deletion did not bump live data")
}

func TestNotesRecordingStorageFailureDoesNotBumpLiveOrSaveText(t *testing.T) {
	directory := startApp(t)
	note, err := Save("", "Full storage", "Still saved")
	mustErr(t, err)
	mustErr(t, Stop())
	fixture, err := files.NewStore(filepath.Join(directory, "mobile-files"))
	mustErr(t, err)
	for index := range files.MaxStoredFiles {
		if _, err := fixture.Put(context.Background(), note.ID, files.Document{Name: fmt.Sprintf("existing-%d.txt", index), MediaType: "text/plain", Data: []byte("existing")}); err != nil {
			t.Fatal(err)
		}
	}
	mustErr(t, Start(directory))
	connection := servicesHello(t)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	version := liveVersion(t, connection)
	shown := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "record-full", Action: "record"})
	document := recordedWAV()
	failed := showcaseCommand(t, nativeui.Command{Kind: "service-result", Connection: connection, Instance: editor.Instance, RequestID: "record-full-result", ServiceID: shown.ServiceID, ServiceResult: &nativeui.ServiceResult{Status: nativeui.EffectCompleted, File: &document, DurationMillis: 1}})
	mustErrIf(t, failed.Error == nil || failed.Error.Code != "validation" || liveVersion(t, connection) != version, "failed storage treated as a successful live write: %+v", failed)
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID + "/files"})
	mustErrIf(t, list.Error != nil || len(list.Screen.List.Rows) != files.MaxStoredFiles, "storage failure changed the attachment count")
	unchanged, err := Get(note.ID)
	mustErrIf(t, err != nil || unchanged.Title != "Full storage" || unchanged.Body != "Still saved", "storage failure changed note text")
}

func TestNotesShareCopyBoundsDoNotCommitDraft(t *testing.T) {
	startApp(t)
	connection := servicesHello(t)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	version := liveVersion(t, connection)
	for _, action := range []string{"share", "copy"} {
		reply := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: editor.Instance, RequestID: "large-" + action, Action: action, Revision: 1, Values: map[string]string{"title": "Large draft", "body": strings.Repeat("x", 64<<10)}})
		mustErrIf(t, reply.Error == nil || reply.Error.Code != "validation" || reply.ServiceID != "" || !reply.Editor.Dirty,
			"oversized share/copy reached OS or committed draft: %+v", reply)
	}
	mustErrIf(t, liveVersion(t, connection) != version, "failed share/copy changed repository data")
}

func TestContactPickerAppendsToLatestDraftOnce(t *testing.T) {
	startApp(t)
	note, err := Save("", "Original", "Saved text")
	mustErr(t, err)
	connection := hello(t, "uikit", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityContacts: nativeui.SupportAvailable, nativeui.CapabilityDrafts: nativeui.SupportAvailable,
	})
	open := nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID}
	editor := showcaseCommand(t, open)
	command := nativeui.Command{Connection: connection, Instance: editor.Instance, Action: "contacts-multiple", RequestID: "pick",
		Revision: 1, Values: map[string]string{"title": "Unsaved", "body": "First edit", "pinned": "true", "tag": "work"}}
	picker := filesAction(t, command)
	mustErrIf(t, picker.ServiceID == "" || !picker.Response.Service.Contacts.Multiple, "expected a multiple-contact picker")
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
		mustErrIf(t, reply.Error != nil || reply.Response.Saved != nil || reply.Response.ClearDraft ||
			reply.Response.Announcement != "Picked: Ada Lovelace +123 +456, Grace Hopper, +789" || !reply.Editor.Dirty || !reply.Editor.DraftStored || reply.Editor.CanLeave ||
			!maps.Equal(reply.Editor.Baseline, editor.Editor.Baseline) || !maps.Equal(reply.Editor.Values, want),
			"contact completion: %+v, editor %+v", reply, reply.Editor)
	}
	saved, err := Get(note.ID)
	mustErrIf(t, err != nil || saved.Title != "Original" || saved.Body != "Saved text", "picker changed the saved note: %+v, %v", saved, err)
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
	mustErrIf(t, !first.DraftAppended || first.Editor.Values["body"] != "First edit\nAda", "first completion: %+v", first.Editor)
	command.Kind, command.Revision, command.UnappliedRevision = "complete", 3, &first.Revision
	command.Values["body"] = "Newer edit\n"
	var retry nativeui.Reply
	for range 2 {
		retry = showcaseCommand(t, command)
		mustErrIf(t, retry.Error != nil || !retry.DraftAppended || !retry.Editor.DraftStored || retry.Editor.Values["body"] != "Newer edit\nAda",
			"retry: %+v, editor %+v", retry, retry.Editor)
	}
	command.Kind, command.Revision, command.UnappliedRevision = "checkpoint", 4, &retry.Revision
	command.Values["body"] = "Newer edit 2"
	for range 2 {
		kept := showcaseCommand(t, command)
		mustErrIf(t, kept.Error != nil || !kept.Editor.DraftStored || kept.Editor.Values["body"] != "Newer edit 2\nAda", "checkpoint: %+v, editor %+v", kept, kept.Editor)
	}
	late := command
	command.Kind = "complete"
	recovered := showcaseCommand(t, command)
	mustErrIf(t, recovered.Error != nil || !recovered.DraftAppended || recovered.Editor.Values["body"] != "Newer edit 2\nAda",
		"recovery: %+v, editor %+v", recovered, recovered.Editor)
	if delayed := showcaseCommand(t, late); delayed.Error == nil || delayed.Error.Code != "stale" {
		t.Fatalf("accepted an outdated checkpoint after recovery: %+v", delayed)
	}
	command.Revision, command.UnappliedRevision = 5, nil
	for range 2 {
		deleted := showcaseCommand(t, command)
		mustErrIf(t, deleted.Error != nil || deleted.DraftAppended || deleted.Editor.Values["body"] != "Newer edit 2", "deletion: %+v, editor %+v", deleted, deleted.Editor)
	}
	if restored := showcaseCommand(t, open); !restored.Editor.Restored || restored.Editor.Values["body"] != "Newer edit 2" {
		t.Fatalf("reopened draft: %+v", restored.Editor)
	}
}

func TestContactPickerDraftLimit(t *testing.T) {
	startApp(t)
	body := strings.Repeat("x", 550000)
	note, err := Save("", "Large draft", body)
	mustErr(t, err)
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
	mustErrIf(t, reply.Error == nil || reply.Error.Code != "draft" || reply.Response == nil || reply.Response.Announcement != "" ||
		!reply.DraftAppended || reply.Editor.DraftStored || !reply.Editor.Dirty || reply.Editor.CanLeave ||
		reply.Editor.Baseline["body"] != body || reply.Editor.Values["body"] != body+"\nAda",
		"expected a storage error with the appended draft in memory, got %v", reply.Error)
	command.Kind, command.Revision, command.Values["body"] = "checkpoint", 1, "Shorter text"
	if edited := showcaseCommand(t, command); edited.Error != nil || !edited.Editor.DraftStored || edited.Editor.Values["body"] != "Shorter text" {
		t.Fatalf("could not edit and store a shorter draft: %v", edited.Error)
	}
}

func TestCalendarEditorNegotiation(t *testing.T) {
	startApp(t)
	note, err := Save("", "Calendar", "Saved text")
	mustErr(t, err)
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
				mustErrIf(t, editor.Error != nil || slices.ContainsFunc(editor.Screen.Actions, func(a nativeui.Action) bool { return a.ID == "calendar" }) != test.want,
					"unexpected calendar visibility on %s: %+v", route, editor)
				command := nativeui.Command{Kind: "action", Connection: connected.Connection, Instance: editor.Instance, RequestID: "event", Action: "calendar", Values: map[string]string{"title": "Calendar"}}
				if !test.want {
					if reply := showcaseCommand(t, command); reply.Error == nil || reply.Response != nil {
						t.Fatalf("hidden calendar action admitted: %+v", reply)
					}
					continue
				}
				shown := filesAction(t, command)
				mustErrIf(t, shown.ServiceID == "" || shown.Response.Service.Calendar.Operation != calendar.Edit, "calendar editor unavailable: %+v", shown)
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
	mustErrIf(t, err != nil || json.Unmarshal([]byte(encoded), &response) != nil || response.Service == nil ||
		response.Service.Calendar == nil || response.Service.Calendar.Operation != calendar.Edit,
		"legacy calendar dispatch: %s, %v", encoded, err)
}

func devicesHello(t *testing.T) string {
	t.Helper()
	return hello(t, "android", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable,
		nativeui.CapabilityLive: nativeui.SupportAvailable, nativeui.CapabilityIncomingShares: nativeui.SupportAvailable,
		nativeui.CapabilitySecureStorage: nativeui.SupportAvailable, nativeui.CapabilityWidgets: nativeui.SupportAvailable,
		nativeui.CapabilityPrivacy: nativeui.SupportAvailable,
	})
}

func TestNotesSharesSaveOnceAcrossAckFailureAndRestart(t *testing.T) {
	directory := startApp(t)
	connection := devicesHello(t)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/inbox"})
	shown := filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "read", Action: "read"})
	item := &sharein.Item{Identifier: strings.Repeat("a", 32), Title: "Shared title", Text: "Shared text", Files: []files.Document{{Name: "brief.txt", MediaType: "text/plain", Data: []byte("Exact shared bytes")}}}
	review := serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "received"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, IncomingShare: item})
	path := review.Response.Navigation.Route
	opened = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: path})
	values := map[string]string{"title": "Reviewed title", "body": "Reviewed text"}
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "save", Action: "save", Values: values, Revision: 1})
	mustErrIf(t, shown.Response.Service.IncomingShare.Operation != sharein.Acknowledge || shown.Editor.Dirty, "save did not commit before acknowledgement")
	serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "ack-failed", Revision: 1, Values: values}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectFailed})
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = devicesHello(t)
	opened = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: path})
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "save-again", Action: "save", Values: values, Revision: 1})
	serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "acked", Revision: 1, Values: values}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	items, err := List("")
	mustErrIf(t, err != nil || items.Count() != 1 || items.Item(0).Title != "Reviewed title", "import duplicated or lost review changes: %v", err)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + items.Item(0).ID})
	media := screenMedia(t, editor.Screen)
	mustErrIf(t, len(media.Attachments) != 1, "attachment was lost or duplicated")
	missing := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: path})
	mustErrIf(t, missing.Error == nil, "acknowledged share remains reviewable")
	if _, err := Save(items.Item(0).ID, "Edited after import", "Keep this edit"); err != nil {
		t.Fatal(err)
	}
	inbox := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/inbox"})
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: inbox.Instance, RequestID: "read-retained", Action: "read"})
	serviceResult(t, nativeui.Command{Connection: connection, Instance: inbox.Instance, RequestID: "retained"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, IncomingShare: item})
	opened = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: path})
	filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "retained-save", Action: "save", Values: values, Revision: 1})
	items, err = List("")
	mustErrIf(t, err != nil || items.Count() != 1 || items.Item(0).Body != "Keep this edit", "source receipt overwrote an existing note")
}

func TestProtectedNotesBindSaveToAuthenticatedBytesAndLockWithoutDrafts(t *testing.T) {
	directory := startApp(t)
	connection := devicesHello(t)
	collection := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/protected"})
	created := filesAction(t, nativeui.Command{Connection: connection, Instance: collection.Instance, RequestID: "new", Action: "new"})
	route := created.Response.Navigation.Route
	id := strings.Split(route, "/")[2]
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	mustErrIf(t, opened.Error != nil || opened.Screen.Protection == nil || opened.Screen.Form.Draft != nil, "protected editor permits durable drafts or lacks privacy")
	values := map[string]string{"title": "Private marker title 7d827", "body": "Private marker body f20c8"}
	command := nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "save-cancel", Action: "save", Values: values, Revision: 1}
	shown := filesAction(t, command)
	mustErrIf(t, shown.Response.Service.SecureStorage.Protection != securestore.Biometric, "protected note allowed unprotected storage")
	cancelled := serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "cancelled", Values: values, Revision: 1}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCancelled})
	mustErrIf(t, cancelled.Response.Saved != nil || !cancelled.Editor.Dirty, "cancelled secure write marked a note saved")
	command.RequestID = "save-success"
	shown = filesAction(t, command)
	stored := bytes.Clone(shown.Response.Service.SecureStorage.Value)
	newer := map[string]string{"title": values["title"], "body": values["body"] + " newer unsaved text"}
	saved := serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "stored", Values: newer, Revision: 2}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, SecureStorage: &securestore.Result{}})
	mustErrIf(t, saved.Editor == nil || !saved.Editor.Dirty || saved.Editor.Baseline["body"] != values["body"] || saved.Editor.Values["body"] != newer["body"] || saved.Response.Navigation != nil,
		"secure save adopted bytes that were never authenticated, or lost newer edits")
	lock := showcaseCommand(t, nativeui.Command{Kind: "lock", Connection: connection})
	if lock.Error != nil {
		t.Fatal(lock.Error)
	}
	old := showcaseCommand(t, nativeui.Command{Kind: "checkpoint", Connection: connection, Instance: opened.Instance, Values: newer, Revision: 3})
	mustErrIf(t, old.Error == nil, "locked instance accepts plaintext checkpoints")
	old = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
	mustErrIf(t, old.Error == nil, "old foreground grant survived locking")
	locked := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/protected/" + id})
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: locked.Instance, RequestID: "unlock", Action: "unlock"})
	denied := serviceResult(t, nativeui.Command{Connection: connection, Instance: locked.Instance, RequestID: "denied"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectDenied})
	mustErrIf(t, denied.Response.Navigation != nil, "failed biometrics opened a protected note")
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: locked.Instance, RequestID: "unlock-again", Action: "unlock"})
	granted := serviceResult(t, nativeui.Command{Connection: connection, Instance: locked.Instance, RequestID: "granted"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, SecureStorage: &securestore.Result{Found: true, Value: stored}})
	unlocked := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: granted.Response.Navigation.Route})
	mustErrIf(t, unlocked.Editor.Values["body"] != values["body"], "protected read changed encrypted content")
	ordinary, err := List("")
	mustErrIf(t, err != nil || ordinary.Count() != 0, "protected text entered the ordinary notes database")
	_ = filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		mustErr(t, err)
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		mustErr(t, err)
		for _, marker := range []string{values["title"], values["body"], newer["body"]} {
			if bytes.Contains(data, []byte(marker)) {
				t.Fatalf("protected plaintext persisted in %s", filepath.Base(path))
			}
		}
		return nil
	})
	encoded, _ := json.Marshal(lock)
	mustErrIf(t, bytes.Contains(encoded, []byte(values["body"])), "lock response disclosed protected content")
}

func TestWidgetRequiresExplicitSelectionAndTracksSavedNote(t *testing.T) {
	startApp(t)
	note, err := Save("", "Widget title", "Saved widget text")
	mustErr(t, err)
	connection := devicesHello(t)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	command := nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "choose", Action: "widget"}
	confirm := filesAction(t, command)
	mustErrIf(t, confirm.PresentationID == "" || confirm.ServiceID != "", "widget published without explicit confirmation")
	shown := filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: opened.Instance, RequestID: "publish", PresentationID: confirm.PresentationID, Choice: "publish"})
	mustErrIf(t, shown.Response.Service.Widget.Snapshot.Text != "Saved widget text", "widget did not use the saved note")
	serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "published"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Widget: &widgets.State{Published: true}})
	values := map[string]string{"title": "Updated widget title", "body": "Updated saved widget text"}
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "save", Action: "save", Values: values, Revision: 1})
	mustErrIf(t, shown.Response.Service == nil || shown.Response.Service.Widget.Snapshot.Text != values["body"] || shown.Response.Navigation != nil,
		"chosen widget was not refreshed after save")
	serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "saved-widget", Values: values, Revision: 1}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Widget: &widgets.State{Published: true}})
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: list.Instance, RequestID: "archive", Action: "archive", Values: map[string]string{"row": note.ID}})
	mustErrIf(t, shown.Response.Service == nil || shown.Response.Service.Widget.Operation != widgets.Clear, "archiving the published note retained its widget")
	serviceResult(t, nativeui.Command{Connection: connection, Instance: list.Instance, RequestID: "clear-failed", Values: map[string]string{"row": note.ID}}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectFailed})
	stillActive, err := Get(note.ID)
	mustErrIf(t, err != nil || stillActive.Archived, "note was archived before its widget was cleared")
	settings := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/settings/widget"})
	mustErrIf(t, !strings.Contains(settings.Screen.Text, "not confirmed"), "failed widget cleanup was hidden")
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: settings.Instance, RequestID: "clear", Action: "clear"})
	serviceResult(t, nativeui.Command{Connection: connection, Instance: settings.Instance, RequestID: "cleared"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Widget: &widgets.State{Published: false}})
	list = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	filesAction(t, nativeui.Command{Connection: connection, Instance: list.Instance, RequestID: "archive-after-clear", Action: "archive", Values: map[string]string{"row": note.ID}})
	archived, err := Get(note.ID)
	mustErrIf(t, err != nil || !archived.Archived, "archive did not finish after widget cleanup")
}

func TestPushSettings(t *testing.T) {
	startApp(t)
	if _, err := Render("/settings/push", ""); err != nil {
		t.Fatal(err)
	}
	connection := hello(t, "uikit", map[nativeui.Capability]nativeui.Support{nativeui.CapabilityPush: nativeui.SupportAvailable})
	for _, outcome := range []nativeui.ServiceResult{
		{Status: nativeui.EffectCompleted, Push: &push.State{Permission: "authorized", Registered: true, Token: "aabb", Provider: push.ProviderAPNs}},
		{Status: nativeui.EffectCompleted, Push: &push.State{Permission: "notDetermined"}},
		{Status: nativeui.EffectCompleted, Push: &push.State{Permission: "authorized", Registered: true}},
		{Status: nativeui.EffectDenied},
		{Status: nativeui.EffectFailed},
		{Status: nativeui.EffectFailed, Message: "APNs registration timed out."},
	} {
		opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/settings/push"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		shown := filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "register", Action: "push-register"})
		mustErrIf(t, shown.Response.Service.Push.Operation != push.Register, "wrong push operation")
		result := serviceResult(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "registered"}, shown.ServiceID, outcome)
		destination := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: result.Response.Navigation.Route})
		if destination.Error != nil {
			t.Fatal(destination.Error)
		}
		rows := destination.Screen.List.Rows
		mustErrIf(t, rows[0].ID != "push-permission" || rows[1].ID != "push-token", "unstable result IDs")
		mustErrIf(t, outcome.Push != nil && outcome.Push.Token != "" && rows[1].Subtitle != outcome.Push.Token, "token not displayed")
		mustErrIf(t, rows[3].ID != "push-result" || !strings.HasPrefix(rows[3].Subtitle, string(outcome.Status)) || !strings.Contains(rows[3].Subtitle, outcome.Message),
			"outcome status or message not displayed separately")
		mustErrIf(t, outcome.Push != nil && outcome.Push.Token == "" && !strings.Contains(rows[1].Subtitle, "None received"), "missing token presented as registration")
		mustErrIf(t, outcome.Push != nil && outcome.Push.Registered && !strings.Contains(rows[0].Subtitle, "OS remote registration: on"), "OS registration flag not labelled")
		mustErrIf(t, outcome.Push == nil && rows[0].Subtitle != "Not observed", "outcome status presented as permission")
	}
}
