package notesnative

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
)

func TestNoteControlsCollectionsAndTabsThroughBinding(t *testing.T) {
	directory := startApp(t)
	connection := filesHello(t)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	assertTabs(t, editor.Screen, "notes")
	fields := make(map[string]nativeui.Field)
	for _, field := range editor.Screen.Form.Fields {
		fields[field.Key] = field
	}
	mustErrIf(t, !fields["title"].Required || fields["pinned"].Kind != "toggle" || fields["tag"].Kind != "select" || fields["reminder_date"].Kind != "date" || fields["reminder_time"].Kind != "time",
		"editor controls: %+v", fields)
	for _, invalid := range []map[string]string{
		{"title": ""}, {"title": "Invalid toggle", "pinned": "1"}, {"title": "Disabled tag", "tag": "shared"},
		{"title": "Invalid date", "reminder_date": "2027-02-29"}, {"title": "Invalid time", "reminder_time": "25:00"},
	} {
		result := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: editor.Instance, RequestID: fmt.Sprintf("invalid-%d", len(invalid["title"])), Action: "save", Values: invalid})
		mustErrIf(t, result.Error == nil || result.Error.Code != "validation", "invalid control accepted: %+v, %+v", invalid, result)
	}
	values := map[string]string{"title": "A metadata note", "body": "The original body", "pinned": "true", "tag": "work", "reminder_date": "2028-02-29", "reminder_time": "08:15"}
	saved := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "save-metadata", Action: "save", Values: values})
	noteRoute := saved.Response.Saved.Route
	noteID := strings.TrimPrefix(noteRoute, "/notes/")
	for key, value := range values {
		if saved.Response.Saved.Values[key] != value {
			t.Fatalf("metadata baseline %s: %+v", key, saved.Response.Saved)
		}
	}
	for index := range 12 {
		if _, err := Save("", fmt.Sprintf("Page note %02d", index), "Another body"); err != nil {
			t.Fatal(err)
		}
	}
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?order=title"})
	mustErrIf(t, list.Error != nil || len(list.Screen.List.Rows) != 10 || list.Screen.List.Paging.Next != "2" || list.Screen.List.Selection.Key != "selected" || list.Screen.List.Selection.Maximum != 20,
		"first list page: %+v", list)
	for _, row := range list.Screen.List.Rows {
		mustErrIf(t, len(row.LeadingActions) != 1 || row.LeadingActions[0].ID != "pin" || !row.LeadingActions[0].FullSwipe || len(row.TrailingActions) != 2 || row.TrailingActions[1].ID != "trash" || row.TrailingActions[1].FullSwipe,
			"unsafe or missing row actions: %+v", row)
	}
	last := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?order=title&page=2"})
	mustErrIf(t, last.Error != nil || len(last.Screen.List.Rows) != 13 || last.Screen.List.Paging.Next != "", "accumulated list: %+v", last)
	for index, row := range list.Screen.List.Rows {
		mustErrIf(t, last.Screen.List.Rows[index].ID != row.ID, "load more replaced the first page")
	}
	foreign := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: list.Instance, RequestID: "forged-selection", Action: "tag", Values: map[string]string{"selected": `["foreign-id"]`}})
	mustErrIf(t, foreign.Error == nil || foreign.Error.Code != "validation", "forged selection accepted: %+v", foreign)
	selection, _ := json.Marshal([]string{noteID})
	shown := filesAction(t, nativeui.Command{Connection: connection, Instance: list.Instance, RequestID: "tag-selected", Action: "tag", Values: map[string]string{"selected": string(selection)}})
	mustErrIf(t, shown.PresentationID == "" || shown.Response.Presentation.Selection == nil, "tag task not presented: %+v", shown)
	filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: list.Instance, RequestID: "apply-tag", PresentationID: shown.PresentationID, Choice: "apply", Selected: []string{"ideas"}})
	filtered := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?tag=ideas"})
	mustErrIf(t, filtered.Error != nil || len(filtered.Screen.List.Rows) != 1 || filtered.Screen.List.Rows[0].ID != noteID, "tag operation did not refresh data: %+v", filtered)
	pin := filesAction(t, nativeui.Command{Connection: connection, Instance: filtered.Instance, RequestID: "row-pin", Action: "pin", Values: map[string]string{"row": noteID}})
	mustErrIf(t, pin.Response.Navigation != nil || pin.Response.Announcement == "", "row pin must return a refreshable no-navigation result: %+v", pin)
	archive := filesAction(t, nativeui.Command{Connection: connection, Instance: filtered.Instance, RequestID: "row-archive", Action: "archive", Values: map[string]string{"row": noteID}})
	mustErrIf(t, archive.Response.Navigation != nil || archive.Response.Presentation != nil, "safe row archive unexpectedly navigated: %+v", archive)
	archived := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?view=archived"})
	mustErrIf(t, archived.Error != nil || len(archived.Screen.List.Rows) != 1 || archived.Screen.List.Rows[0].ID != noteID, "archive did not change collection: %+v", archived)
	undo := filesAction(t, nativeui.Command{Connection: connection, Instance: archived.Instance, RequestID: "undo-archive", Action: "undo"})
	mustErrIf(t, undo.Response.Navigation != nil || !strings.Contains(undo.Response.Announcement, "Undo applied"), "undo effects: %+v", undo)
	for route, active := range map[string]string{"/notes": "notes", "/files": "files", "/settings": "settings", "/settings/about": "settings", "/about": "settings", "/behaviors": "settings", noteRoute + "/files": "notes"} {
		opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: route})
		mustErrIf(t, opened.Error != nil, "tab route %s: %+v", route, opened.Error)
		assertTabs(t, opened.Screen, active)
	}
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	again, err := Get(noteID)
	mustErrIf(t, err != nil || again.Pinned || again.Archived || again.Tag != "ideas" || again.ReminderDate != "2028-02-29" || again.ReminderTime != "08:15",
		"binding metadata did not persist: %+v, %v", again, err)
}

func TestNoteCollectionQueryChangesResetPagingAndSelection(t *testing.T) {
	startApp(t)
	for index := range 13 {
		if _, err := Save("", fmt.Sprintf("Query note %02d", index), "Still a note"); err != nil {
			t.Fatal(err)
		}
	}
	connection := filesHello(t)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?page=2"})
	mustErrIf(t, opened.Error != nil || len(opened.Screen.List.Rows) != 13, "open accumulated query: %+v", opened)
	values := opened.Screen.Values
	selected, _ := json.Marshal([]string{opened.Screen.List.Rows[0].ID})
	values["selected"], values["view"] = string(selected), "trash"
	changed := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes", Values: values})
	mustErrIf(t, changed.Error != nil || changed.Screen.Values["page"] != "1" || changed.Screen.Values["selected"] != "[]" || len(changed.Screen.List.Selection.Selected) != 0,
		"query retained stale paging/selection: %+v", changed)
	stale := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance, RequestID: "stale-query", Action: "trash", Values: values})
	mustErrIf(t, stale.Error == nil || stale.Error.Code != "validation", "query changed while dispatching selected IDs: %+v", stale)
	if items, err := List(""); err != nil || items.Count() != 13 {
		t.Fatalf("stale selection mutated notes: %+v, %v", items, err)
	}
}

func TestSoftTrashConfirmationKeepsAttachmentsAndCanRestore(t *testing.T) {
	startApp(t)
	note, err := Save("", "Keep my file", "Soft deletion")
	mustErr(t, err)
	connection := filesHello(t)
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID})
	shown := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "attach", Action: "attach"})
	attached := filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: editor.Instance, RequestID: "attached", FileID: shown.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "keep.txt", MediaType: "text/plain", Data: []byte("Still here after trash")}}})
	attachmentRoute := attached.Response.Navigation.Route
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	command := nativeui.Command{Connection: connection, Instance: list.Instance, RequestID: "trash-cancel", Action: "trash", Values: map[string]string{"row": note.ID}}
	shown = filesAction(t, command)
	mustErrIf(t, shown.Response.Presentation == nil || shown.Response.Presentation.Kind != nativeui.PresentationConfirmation || shown.Response.Presentation.Choices[0].Role != "destructive",
		"trash did not require Go confirmation: %+v", shown)
	filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: list.Instance, RequestID: "cancel-trash", PresentationID: shown.PresentationID, Choice: "cancel"})
	if note, err := Get(note.ID); err != nil || note.Trashed {
		t.Fatalf("cancelled trash changed note: %+v, %v", note, err)
	}
	command.RequestID = "trash-confirm"
	shown = filesAction(t, command)
	filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: list.Instance, RequestID: "confirm-trash", PresentationID: shown.PresentationID, Choice: "apply"})
	active, err := List("")
	mustErrIf(t, err != nil || active.Count() != 0, "trash leaked into active notes: %+v, %v", active, err)
	attachment := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: attachmentRoute})
	mustErrIf(t, attachment.Error != nil || screenMedia(t, attachment.Screen).Preview == nil || !strings.Contains(screenMedia(t, attachment.Screen).Preview.Text, "Still here after trash"),
		"soft trash erased attachment: %+v", attachment)
	trash := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?view=trash"})
	mustErrIf(t, trash.Error != nil || len(trash.Screen.List.Rows) != 1, "trash collection: %+v", trash)
	filesAction(t, nativeui.Command{Connection: connection, Instance: trash.Instance, RequestID: "restore", Action: "restore", Values: map[string]string{"row": note.ID}})
	active, _ = List("")
	mustErrIf(t, active.Count() != 1, "restore did not return note to active collection")
}

func assertTabs(t *testing.T, screen *nativeui.Screen, active string) {
	t.Helper()
	mustErrIf(t, screen == nil || screen.ActiveTab != active || len(screen.Tabs) != 3, "tab shell: %+v", screen)
	for index, expected := range []struct{ id, route string }{{"notes", "/notes"}, {"files", "/files"}, {"settings", "/settings"}} {
		if screen.Tabs[index].ID != expected.id || screen.Tabs[index].Route != expected.route {
			t.Fatalf("unstable tab metadata: %+v", screen.Tabs)
		}
	}
}

func TestNotesRepositoryPagesBeyondTwoHundredWithStableTiesAndScopedSelection(t *testing.T) {
	startApp(t)
	var expected []string
	for range 215 {
		note, err := Save("", "Equal title", "Bodies are not fetched into collection screens")
		mustErr(t, err)
		expected = append(expected, note.ID)
	}
	operation, err := beginCommand()
	mustErr(t, err)
	foreignContext := handler.SetUser(context.Background(), localapp.ForID("foreign-paging-owner"))
	foreign, err := operation.service.Save(foreignContext, "", "Equal title", "Must never become visible")
	operation.finish()
	mustErr(t, err)
	sort.Strings(expected)
	connection := servicesHello(t)
	first := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?order=title"})
	mustErrIf(t, first.Error != nil || first.Screen.Live == nil, "first page: %+v", first)
	selected, _ := json.Marshal([]string{first.Screen.List.Rows[0].ID})
	values := first.Screen.Values
	values["selected"], values["page"] = string(selected), first.Screen.List.Paging.Next
	second := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes", Values: values})
	mustErrIf(t, second.Error != nil || len(second.Screen.List.Selection.Selected) != 1 || second.Screen.List.Selection.Selected[0] != first.Screen.List.Rows[0].ID,
		"load more discarded still-visible selection")
	seen := make(map[string]bool)
	opened := first
	lastWindow := ""
	for step := 0; ; step++ {
		mustErrIf(t, opened.Error != nil || len(opened.Screen.List.Rows) > 100 || step > 30, "paging unbounded or failed at step %d: %+v", step, opened)
		windowFirst := opened.Screen.List.Rows[0].ID
		mustErrIf(t, lastWindow != windowFirst && len(seen) > 0 && seen[windowFirst], "keyset cursor repeated an earlier window")
		lastWindow = windowFirst
		for index, row := range opened.Screen.List.Rows {
			mustErrIf(t, row.ID == foreign.ID || row.Subtitle == "Must never become visible", "repository paging escaped owner scope")
			mustErrIf(t, index > 0 && opened.Screen.List.Rows[index-1].ID >= row.ID, "equal titles have no stable ID tie-break")
			seen[row.ID] = true
		}
		next := opened.Screen.List.Paging.Next
		if next == "" {
			break
		}
		opened = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?order=title&page=" + url.QueryEscape(next)})
	}
	mustErrIf(t, len(seen) != len(expected), "Load more reached %d of %d notes", len(seen), len(expected))
	for _, identifier := range expected {
		mustErrIf(t, !seen[identifier], "unreachable record beyond 200: %s", identifier)
	}
	for _, identifier := range []string{expected[0], foreign.ID} {
		selection, _ := json.Marshal([]string{identifier})
		reply := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance, RequestID: "hidden-" + identifier, Action: "pin", Values: map[string]string{"selected": string(selection)}})
		mustErrIf(t, reply.Error == nil || reply.Error.Code != "validation", "off-window/foreign selection authorized")
	}
	last := opened.Screen.List.Rows[len(opened.Screen.List.Rows)-1]
	filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "deep-row-pin", Action: "pin", Values: map[string]string{"row": last.ID}})
	pinned := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes?order=title"})
	mustErrIf(t, pinned.Screen.List.Rows[0].ID != last.ID, "deep visible selection did not persist pin ordering")
	foreignRoute := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + foreign.ID})
	mustErrIf(t, foreignRoute.Error == nil || foreignRoute.Error.Code != "not_found", "foreign note can admit device actions")
	seen = make(map[string]bool)
	recentRoute := "/notes"
	opened = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: recentRoute})
	for step := 0; ; step++ {
		mustErrIf(t, opened.Error != nil || len(opened.Screen.List.Rows) > 100 || step > 30, "recent keyset page at %d: %+v", step, opened)
		for _, row := range opened.Screen.List.Rows {
			seen[row.ID] = true
		}
		if opened.Screen.List.Paging.Next == "" {
			break
		}
		recentRoute = "/notes?page=" + url.QueryEscape(opened.Screen.List.Paging.Next)
		opened = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: recentRoute})
	}
	mustErrIf(t, len(seen) != 215, "recent ordering reached only %d notes", len(seen))
}

func TestNotesLiveCommandsObserveOnlyConfirmedOwnerWritesAndCancelOnClose(t *testing.T) {
	startApp(t)
	connection := servicesHello(t)
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	version := list.Screen.Live.Version
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/new"})
	invalid := showcaseCommand(t, nativeui.Command{Kind: "action", Connection: connection, Instance: editor.Instance, RequestID: "invalid-save", Action: "save", Values: map[string]string{"title": ""}})
	mustErrIf(t, invalid.Error == nil || liveVersion(t, connection) != version, "failed note write bumped version")
	operation, err := beginCommand()
	mustErr(t, err)
	_, err = operation.service.Save(handler.SetUser(context.Background(), localapp.ForID("other-live-owner")), "", "Private", "No owner notification")
	operation.finish()
	mustErrIf(t, err != nil || liveVersion(t, connection) != version, "foreign write changed current owner's version")
	list = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	finished := make(chan string, 1)
	startWatch := func(instance, observed string) {
		payload, _ := json.Marshal(nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "watch", Connection: connection, Instance: instance, DataVersion: observed})
		go func() {
			result, failure := Command(string(payload))
			if failure != nil {
				finished <- failure.Error()
			} else {
				finished <- result
			}
		}()
	}
	await := func() nativeui.Reply {
		t.Helper()
		select {
		case encoded := <-finished:
			var reply nativeui.Reply
			if err := json.Unmarshal([]byte(encoded), &reply); err != nil {
				t.Fatal(err)
			}
			return reply
		case <-time.After(3 * time.Second):
			t.Fatal("live read held the session lock or ignored cancellation")
		}
		return nativeui.Reply{}
	}
	startWatch(list.Instance, version)
	saved := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "create-live", Action: "save", Values: map[string]string{"title": "Observed note", "body": "Live body"}})
	observed := await()
	mustErrIf(t, observed.Error != nil || !observed.Changed || observed.DataVersion == version, "write did not release live watch: %+v", observed)
	current := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	noteID := strings.TrimPrefix(saved.Response.Saved.Route, "/notes/")
	filesAction(t, nativeui.Command{Connection: connection, Instance: current.Instance, RequestID: "metadata-live", Action: "pin", Values: map[string]string{"row": noteID}})
	metadata := showcaseCommand(t, nativeui.Command{Kind: "watch", Connection: connection, Instance: current.Instance, DataVersion: observed.DataVersion})
	mustErrIf(t, metadata.Error != nil || !metadata.Changed, "metadata write did not bump live version: %+v", metadata)
	cancellable := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	startWatch(cancellable.Instance, cancellable.Screen.Live.Version)
	closed := showcaseCommand(t, nativeui.Command{Kind: "close", Connection: connection, Instance: cancellable.Instance})
	if closed.Error != nil {
		t.Fatal(closed.Error)
	}
	cancelled := await()
	mustErrIf(t, cancelled.Error == nil || cancelled.Changed, "obsolete live watch returned an update: %+v", cancelled)
	current = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	stale := showcaseCommand(t, nativeui.Command{Kind: "watch", Connection: connection, Instance: current.Instance, DataVersion: current.Screen.Live.Version, Values: map[string]string{"search": "changed without refreshing"}})
	mustErrIf(t, stale.Error == nil || stale.Error.Code != "stale", "live read accepted an unobserved query: %+v", stale)
}

func TestNotesSharingTextAndPhotoUsesTypedDocuments(t *testing.T) {
	startApp(t)
	note, err := Save("", "Share attachments", "Do not mutate")
	mustErr(t, err)
	connection := servicesHello(t)
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes/" + note.ID + "/files"})
	var photo bytes.Buffer
	mustErr(t, png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	for index, document := range []files.Document{{Name: "plain.txt", MediaType: "text/plain", Data: []byte("private text")}, {Name: "photo.png", MediaType: "image/png", Data: photo.Bytes()}} {
		before := liveVersion(t, connection)
		pick := filesAction(t, nativeui.Command{Connection: connection, Instance: list.Instance, RequestID: fmt.Sprintf("attach-%d", index), Action: "attach"})
		attached := filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: list.Instance, RequestID: fmt.Sprintf("attached-%d", index), FileID: pick.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &document}})
		mustErrIf(t, liveVersion(t, connection) == before, "successful attachment write did not bump live data")
		detail := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: attached.Response.Navigation.Route})
		shown := filesAction(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "share", Action: "share"})
		shared := shown.Response.Service.Share.Files
		mustErrIf(t, len(shared) != 1 || shared[0].MediaType != document.MediaType || string(shared[0].Data) != string(document.Data), "file/photo share changed bytes or media type")
		serviceResult(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "shared"}, shown.ServiceID, nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	}
}

func TestFilesThroughNativeBinding(t *testing.T) {
	directory := startApp(t)
	connection := filesHello(t)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/files"})
	command := nativeui.Command{Connection: connection, Instance: opened.Instance, Action: "import", RequestID: "import-cancel"}
	shown := filesAction(t, command)
	mustErrIf(t, shown.FileID == "" || shown.Response.Files.Pick.MaxBytes != files.MaxBytes, "no bounded file task: %+v", shown)
	forged := nativeui.Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: "forged", FileID: "forged", FileResult: &nativeui.FileResult{Status: nativeui.EffectCancelled}}
	if reply := showcaseCommand(t, forged); reply.Error == nil {
		t.Fatal("forged picker accepted")
	}
	forged.FileID, forged.RequestID = shown.FileID, "cancel"
	filesActionResult(t, forged)
	list := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	mustErrIf(t, len(list.Screen.List.Rows) != 0, "cancellation imported a note")
	command.RequestID = "import-valid"
	shown = filesAction(t, command)
	response := nativeui.Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: "import-response", FileID: shown.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "idea.md", MediaType: "text/markdown", Data: []byte("# Imported idea\n\nThe whole body.")}}}
	imported := filesActionResult(t, response)
	mustErrIf(t, imported.Response.Navigation == nil || !strings.HasPrefix(imported.Response.Navigation.Route, "/notes/"), "no imported editor: %+v", imported)
	noteRoute := imported.Response.Navigation.Route
	filesActionResult(t, response)
	list = showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/notes"})
	if len(list.Screen.List.Rows) != 1 || list.Screen.List.Rows[0].Title != "Imported idea" {
		t.Fatalf("duplicate or malformed import: %+v", list.Screen)
	}
	editor := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute})
	export := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "export", Action: "export", Values: map[string]string{"title": "Changed locally", "body": "Not saved"}, Revision: 1})
	mustErrIf(t, string(export.Response.Files.Export.Data) != "Changed locally\n\nNot saved" || export.Editor == nil || !export.Editor.Dirty, "export lost local edits: %+v", export)
	filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: editor.Instance, RequestID: "exported", FileID: export.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted}, Values: map[string]string{"title": "Changed locally", "body": "Not saved"}, Revision: 1})
	navigation := filesAction(t, nativeui.Command{Connection: connection, Instance: editor.Instance, RequestID: "attachments-dirty", Action: "attachments", Values: map[string]string{"title": "Changed locally", "body": "Not saved"}, Revision: 1})
	mustErrIf(t, navigation.Response.Navigation == nil || navigation.Response.Navigation.Route != noteRoute+"/files" || !navigation.Editor.Dirty || !navigation.Editor.DraftStored,
		"attachments must open without saving or losing the current draft: %+v", navigation)
	attachments := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: navigation.Response.Navigation.Route})
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: attachments.Instance, RequestID: "attach", Action: "attach"})
	attached := filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: attachments.Instance, RequestID: "attached", FileID: shown.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "brief.txt", MediaType: "text/plain", Data: []byte("Private attachment")}}})
	attachmentRoute := attached.Response.Navigation.Route
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = filesHello(t)
	attachment := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: attachmentRoute})
	mustErrIf(t, attachment.Error != nil || screenMedia(t, attachment.Screen).Preview == nil || screenMedia(t, attachment.Screen).Preview.File.Name != "brief.txt" || screenMedia(t, attachment.Screen).Preview.Text != "Private attachment",
		"attachment lost on restart: %+v", attachment)
	restored := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute})
	mustErrIf(t, restored.Error != nil || len(screenMedia(t, restored.Screen).Attachments) != 1 || screenMedia(t, restored.Screen).Attachments[0].Name != "brief.txt" || screenMedia(t, restored.Screen).Attachments[0].Destination != attachmentRoute || restored.Editor.Values["body"] != "Not saved",
		"file card or unsaved note missing after restart: screen=%+v editor=%+v", restored.Screen, restored.Editor)
	export = filesAction(t, nativeui.Command{Connection: connection, Instance: attachment.Instance, RequestID: "attachment-export", Action: "export"})
	mustErrIf(t, string(export.Response.Files.Export.Data) != "Private attachment", "attachment bytes changed")
	filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: attachment.Instance, RequestID: "attachment-exported", FileID: export.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCancelled}})
	remove := filesAction(t, nativeui.Command{Connection: connection, Instance: attachment.Instance, RequestID: "remove", Action: "remove"})
	mustErrIf(t, remove.PresentationID == "", "removal did not require confirmation")
	removed := filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: attachment.Instance, RequestID: "removed", PresentationID: remove.PresentationID, Choice: "remove"})
	mustErrIf(t, removed.Response.Navigation == nil, "removal did not finish")
	missing := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: attachmentRoute})
	mustErrIf(t, missing.Error == nil || missing.Error.Code != "not_found", "removed attachment still exists: %+v", missing)
	refreshed := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute})
	mustErrIf(t, refreshed.Error != nil || len(screenMedia(t, refreshed.Screen).Attachments) != 0, "removed attachment still has a file card: %+v", refreshed)
}

func TestFileValidationAndForegroundOwnership(t *testing.T) {
	startApp(t)
	connection := filesHello(t)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/files"})
	shown := filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "pick", Action: "import"})
	leave := showcaseCommand(t, nativeui.Command{Kind: "leave", Connection: connection, Instance: opened.Instance})
	mustErrIf(t, leave.Error == nil || leave.Error.Code != "pending", "left pending file task")
	other := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/behaviors/alert"})
	blocked := nativeui.Command{Connection: connection, Instance: other.Instance, RequestID: "competing", Action: "show"}
	blocked.Kind = "action"
	showcaseCommand(t, blocked)
	blocked.Kind = "complete"
	if reply := showcaseCommand(t, blocked); reply.Error == nil || reply.Error.Code != "pending" {
		t.Fatal("file task allowed competing alert")
	}
	for index, document := range []files.Document{
		{Name: "no.exe", MediaType: "text/plain"}, {Name: "../bad.txt", MediaType: "text/plain"}, {Name: "huge.txt", MediaType: "text/plain", Data: make([]byte, files.MaxBytes+1)},
	} {
		reply := showcaseCommand(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: fmt.Sprint(index), FileID: shown.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &document}})
		mustErrIf(t, reply.Error == nil || reply.Error.Code != "validation", "invalid input accepted: %+v", reply)
	}
	command := nativeui.Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: "binary", FileID: shown.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "binary.txt", MediaType: "text/plain", Data: []byte{0xff, 0x00}}}}
	if reply := showcaseCommand(t, command); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("invalid UTF-8 imported: %+v", reply)
	}
	command.Kind = "complete"
	showcaseCommand(t, command)
	blocked.RequestID = "after-file"
	if reply := filesAction(t, blocked); reply.PresentationID == "" {
		t.Fatal("file validation did not release foreground slot")
	}
}

func filesHello(t *testing.T) string {
	t.Helper()
	return hello(t, "uikit", map[nativeui.Capability]nativeui.Support{nativeui.CapabilityFiles: nativeui.SupportAvailable})
}

func filesAction(t *testing.T, command nativeui.Command) nativeui.Reply {
	t.Helper()
	command.Kind = "action"
	return filesActionResult(t, command)
}

func filesActionResult(t *testing.T, command nativeui.Command) nativeui.Reply {
	t.Helper()
	if reply := showcaseCommand(t, command); reply.Error != nil {
		t.Fatalf("%s: %+v", command.Kind, reply.Error)
	}
	command.Kind = "complete"
	reply := showcaseCommand(t, command)
	mustErrIf(t, reply.Error != nil, "settle: %+v", reply.Error)
	return reply
}

func TestPhotosAttachThroughNativeBinding(t *testing.T) {
	directory := startApp(t)
	connection := photosHello(t)
	opened := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: "/files"})
	shown := filesAction(t, nativeui.Command{Connection: connection, Instance: opened.Instance, RequestID: "import", Action: "import"})
	imported := filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: opened.Instance, RequestID: "imported", FileID: shown.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "note.md", MediaType: "text/markdown", Data: []byte("Photo note\n\nKeep this body.")}}})
	noteRoute := imported.Response.Navigation.Route
	attachmentList := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute + "/files"})
	mustErrIf(t, attachmentList.Error != nil || len(attachmentList.Screen.Actions) != 4, "one Notes attachment screen did not expose its sources: %+v", attachmentList)
	camera := nativeui.Command{Kind: "action", Connection: connection, Instance: attachmentList.Instance, RequestID: "camera", Action: "camera"}
	showcaseCommand(t, camera)
	camera.Kind = "complete"
	if unavailable := showcaseCommand(t, camera); unavailable.Error == nil || unavailable.Error.Code != "unsupported" || unavailable.FileID != "" {
		t.Fatalf("unavailable camera pretended to capture: %+v", unavailable)
	}
	for _, outcome := range []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectDenied, nativeui.EffectFailed} {
		shown = filesAction(t, nativeui.Command{Connection: connection, Instance: attachmentList.Instance, RequestID: "photo-" + string(outcome), Action: "photo"})
		var policy photos.Request
		operation := shown.Response.Files.Extension
		mustErrIf(t, operation == nil || operation.Name != "gofastr.photos/v1" || json.Unmarshal([]byte(operation.Payload), &policy) != nil || policy.Source != photos.Library || policy.MaxDimension != photos.MaxDimension,
			"photo request lost source or bounds")
		filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: attachmentList.Instance, RequestID: "result-" + string(outcome), FileID: shown.FileID,
			FileResult: &nativeui.FileResult{Status: outcome}})
	}
	before := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute + "/files"})
	mustErrIf(t, len(before.Screen.List.Rows) != 0, "cancellation or denial stored an attachment")
	shown = filesAction(t, nativeui.Command{Connection: connection, Instance: attachmentList.Instance, RequestID: "photo-valid", Action: "photo"})
	var encoded bytes.Buffer
	mustErr(t, jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 32, 24)), nil))
	document := &files.Document{Name: "photo.jpg", MediaType: "image/jpeg", Data: encoded.Bytes()}
	result := nativeui.Command{Kind: "file-result", Connection: connection, Instance: attachmentList.Instance, RequestID: "photo-result", FileID: shown.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: document}}
	attached := filesActionResult(t, result)
	filesActionResult(t, result)
	mustErrIf(t, attached.Response.Navigation == nil || !strings.HasPrefix(attached.Response.Navigation.Route, noteRoute+"/files/"),
		"photo did not use the existing private attachment workflow")
	mustErr(t, Stop())
	mustErr(t, Start(directory))
	connection = photosHello(t)
	listed := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute + "/files"})
	mustErrIf(t, listed.Error != nil || len(listed.Screen.List.Rows) != 1, "photo was duplicated or lost across restart: %+v", listed)
	detail := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: attached.Response.Navigation.Route})
	mustErrIf(t, detail.Error != nil || len(screenMedia(t, detail.Screen).Images) != 1, "the photo detail must actually display the photo: %+v", detail.Error)
	export := filesAction(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "export-photo", Action: "export"})
	mustErrIf(t, !bytes.Equal(export.Response.Files.Export.Data, document.Data) || export.Response.Files.Export.MediaType != "image/jpeg", "stored photo bytes changed")
	filesActionResult(t, nativeui.Command{Kind: "file-result", Connection: connection, Instance: detail.Instance, RequestID: "cancel-export", FileID: export.FileID, FileResult: &nativeui.FileResult{Status: nativeui.EffectCancelled}})
	note := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute})
	mustErrIf(t, note.Screen.Form.Fields[1].Value != "Keep this body.", "photo attachment changed the note body")
	mustErrIf(t, len(screenMedia(t, note.Screen).Images) != 1 || screenMedia(t, note.Screen).Images[0].Destination != attached.Response.Navigation.Route || screenMedia(t, note.Screen).Images[0].Alt == "",
		"the saved note must contain a labelled, tappable photo preview")
	preview := screenMedia(t, note.Screen).Images[0]
	config, err := jpeg.DecodeConfig(bytes.NewReader(preview.Data))
	mustErrIf(t, err != nil || config.Width != preview.Width || config.Height != preview.Height || config.Width > 512 || config.Height > 512,
		"the editor preview must be a real, bounded JPEG")
	remove := filesAction(t, nativeui.Command{Connection: connection, Instance: detail.Instance, RequestID: "remove-photo", Action: "remove"})
	filesActionResult(t, nativeui.Command{Kind: "respond", Connection: connection, Instance: detail.Instance, RequestID: "removed-photo", PresentationID: remove.PresentationID, Choice: "remove"})
	cleared := showcaseCommand(t, nativeui.Command{Kind: "open", Connection: connection, Route: noteRoute})
	mustErrIf(t, cleared.Error != nil || len(screenMedia(t, cleared.Screen).Images) != 0 || cleared.Screen.Form.Fields[1].Value != "Keep this body.",
		"removing a photo must remove only its preview, not the note text")
}

func photosHello(t *testing.T) string {
	t.Helper()
	return hello(t, "uikit", map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityFiles: nativeui.SupportAvailable, nativeui.CapabilityPhotos: nativeui.SupportAvailable,
		nativeui.CapabilityCamera: nativeui.SupportUnavailable,
	})
}

func screenMedia(t *testing.T, screen *nativeui.Screen) nativeui.Media {
	t.Helper()
	mustErrIf(t, screen == nil, "missing media screen")
	mustErrIf(t, len(screen.Images) != 0 || len(screen.Attachments) != 0 || screen.FilePreview != nil, "Notes bypassed its compiled media rendering extension")
	var media nativeui.Media
	if len(screen.Components) == 0 {
		return media
	}
	mustErrIf(t, len(screen.Components) != 1 || screen.Components[0].Name != "gofastr.media/v1", "unexpected Notes rendering components")
	mustErr(t, extension.DecodeComponent(screen.Components[0].Payload, &media))
	return media
}
