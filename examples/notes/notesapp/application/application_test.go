package application_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp/application"
	"github.com/DonaldMurillo/gofastr-native/internal/privatefile"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	appui "github.com/DonaldMurillo/gofastr/core-ui/app"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/DonaldMurillo/gofastr/framework/uihost"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func start(t *testing.T, directory string) (*application.Application, *mobilehost.Host) {
	t.Helper()
	return startMode(t, directory, true)
}

func startMode(t *testing.T, directory string, serviceOnly bool) (*application.Application, *mobilehost.Host) {
	t.Helper()
	shared, err := application.Open(directory)
	mustErr(t, err)
	t.Cleanup(func() { _ = shared.App.Shutdown(context.Background()) })
	mustErrIf(t, len(shared.App.Mountables()) != 0, "host-neutral composition requires a presentation")
	if !serviceOnly {
		shared.App.Mount(uihost.New(appui.NewApp("authorization-test")))
	}
	host, err := mobilehost.New(shared.App, mobilehost.Config{Data: shared.Data, ServiceOnly: serviceOnly})
	mustErr(t, err)
	t.Cleanup(func() { stop(t, host) })
	mustErr(t, host.Start())
	return shared, host
}

func stop(t *testing.T, host *mobilehost.Host) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := host.Stop(ctx); err != nil {
		t.Error(err)
	}
}

func TestFirstLaunchAndRestartKeepOneInstallation(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	directory := filepath.Join(t.TempDir(), "first", "installation")
	shared, err := application.Open(directory)
	mustErr(t, err)
	var tableCount int
	if err := shared.Data.DB.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'notes'").Scan(&tableCount); err != nil || tableCount != 0 {
		t.Fatalf("composition ran migrations before Serve: tables=%d, %v", tableCount, err)
	}
	mustErr(t, shared.App.Shutdown(context.Background()))
	if err := shared.Data.DB.Ping(); err == nil {
		t.Fatal("abandoned composition left its database open")
	}
	shared, host := start(t, directory)
	userID, secret := shared.Data.User.GetID(), shared.Data.Secret
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	created, err := shared.Service.Save(ctx, "", "Fresh install", "No UIHost was required.")
	mustErr(t, err)
	mustErrIf(t, len(userID) != 32 || created.UpdatedAt.IsZero(), "installation or migrated timestamps missing: %q %+v", userID, created)
	for _, filename := range []string{localapp.DBFile, localapp.SecretFile, localapp.IdentityFile} {
		info, err := os.Stat(filepath.Join(directory, filename))
		mustErrIf(t, err != nil || privatefile.Check(filepath.Join(directory, filename)) != nil, "private installation file %s: %v, %v", filename, info, err)
	}
	info, err := os.Stat(directory)
	mustErrIf(t, err != nil || privatefile.Check(directory) != nil, "first-launch directory: %v, %v", info, err)
	stop(t, host)
	if err := shared.Data.DB.Ping(); err == nil {
		t.Fatal("shutdown did not close installation data")
	}
	restarted, _ := start(t, directory)
	mustErrIf(t, restarted.Data.User.GetID() != userID || restarted.Data.Secret != secret, "restart replaced installation identity or signing secret")
	ctx = handler.SetUser(context.Background(), restarted.Data.User)
	again, err := restarted.Service.Get(ctx, created.ID)
	mustErrIf(t, err != nil || again.Title != created.Title || again.Body != created.Body, "restart lost persisted data: %+v %v", again, err)
}

func TestLegacySchemaMigratesWithoutReplacingIdentity(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	directory := t.TempDir()
	legacy, err := localapp.Open(directory)
	mustErr(t, err)
	userID, secret := legacy.User.GetID(), legacy.Secret
	if _, err := legacy.DB.Exec("CREATE TABLE notes (id TEXT PRIMARY KEY, user_id TEXT, title TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.DB.Exec("INSERT INTO notes (id, user_id, title) VALUES (?, ?, ?)", "existing", userID, "Before upgrade"); err != nil {
		t.Fatal(err)
	}
	mustErr(t, legacy.Close())
	shared, host := start(t, directory)
	mustErrIf(t, shared.Data.User.GetID() != userID || shared.Data.Secret != secret, "migration changed installation identity")
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	before, err := shared.Service.Get(ctx, "existing")
	mustErrIf(t, err != nil || before.Title != "Before upgrade", "migration lost the existing note: %+v %v", before, err)
	mustErrIf(t, before.Details != (notes.Details{}), "legacy metadata defaults: %+v", before.Details)
	updated, err := shared.Service.Save(ctx, before.ID, before.Title, "Body added after migration")
	mustErrIf(t, err != nil || updated.UpdatedAt.IsZero(), "migrated columns are not writable: %+v %v", updated, err)
	metadata := notes.Details{Pinned: true, Tag: "ideas", ReminderDate: "2028-02-29", ReminderTime: "14:30"}
	if _, err := shared.Service.SaveDetails(ctx, before.ID, before.Title, updated.Body, metadata); err != nil {
		t.Fatalf("migrated metadata is not writable: %v", err)
	}
	stop(t, host)
	restarted, _ := start(t, directory)
	ctx = handler.SetUser(context.Background(), restarted.Data.User)
	again, err := restarted.Service.Get(ctx, before.ID)
	mustErrIf(t, err != nil || again.Body != updated.Body || again.Details != metadata, "migrated note did not persist: %+v %v", again, err)
}

func TestServiceAndHTTPShareAuthorizationAndValidation(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	shared, host := startMode(t, t.TempDir(), false)
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	created, err := shared.Service.Save(ctx, "", "Scoped service", "Native and HTTP share one repository.")
	mustErr(t, err)
	otherID := strings.Repeat("f", 32)
	if otherID == shared.Data.User.GetID() {
		otherID = strings.Repeat("e", 32)
	}
	other := handler.SetUser(context.Background(), localapp.ForID(otherID))
	if _, err := shared.Service.Get(other, created.ID); !errors.Is(err, notes.ErrNotFound) {
		t.Fatalf("foreign owner read = %v", err)
	}
	if _, err := shared.Service.Save(other, created.ID, "Stolen", "No"); err == nil {
		t.Fatal("foreign owner updated a note")
	}
	if rows, err := shared.Service.List(other, ""); err != nil || len(rows) != 0 {
		t.Fatalf("foreign owner list = %+v %v", rows, err)
	}
	if _, err := shared.Service.List(context.Background(), ""); err == nil {
		t.Fatal("anonymous service list was authorized")
	}
	if _, err := shared.Service.Save(context.Background(), "", "Anonymous", "No"); err == nil {
		t.Fatal("anonymous service write was authorized")
	}
	if _, err := shared.Service.Save(ctx, created.ID, " ", "Do not commit"); err == nil {
		t.Fatal("invalid service write was accepted")
	}
	response, err := host.Do(context.Background(), &mobilehost.Request{URL: mobilehost.DefaultOrigin + "/api/notes/" + created.ID})
	mustErrIf(t, err != nil || response.Status != http.StatusOK || !strings.Contains(string(response.Body), created.Title), "service write missing from HTTP: %+v %v", response, err)
	response, err = host.Do(context.Background(), &mobilehost.Request{
		Method: http.MethodPost, URL: mobilehost.DefaultOrigin + "/api/notes",
		Header: http.Header{"Content-Type": {"application/json"}, "Origin": {mobilehost.DefaultOrigin}, "Sec-Fetch-Site": {"same-origin"}},
		Body:   []byte(`{"title":"From HTTP","body":"Same installation","user_id":"` + otherID + `"}`),
	})
	mustErrIf(t, err != nil || response.Status != http.StatusCreated, "HTTP write = %+v %v", response, err)
	items, err := shared.Service.List(ctx, "From HTTP")
	mustErrIf(t, err != nil || len(items) != 1 || items[0].Body != "Same installation", "HTTP write missing from service: %+v %v", items, err)
	if rows, err := shared.Service.List(other, "From HTTP"); err != nil || len(rows) != 0 {
		t.Fatalf("HTTP caller forged ownership: %+v %v", rows, err)
	}
}

func TestServiceOnlyLeavesWebRoutesUnused(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	shared, _ := start(t, t.TempDir())
	for _, route := range []string{"/", "/notes", "/notes/new", "/__gofastr-mobile/bridge.js"} {
		response := httptest.NewRecorder()
		shared.App.Router().ServeHTTP(response, httptest.NewRequest(http.MethodGet, route, nil))
		mustErrIf(t, response.Code != http.StatusNotFound, "service-only startup installed unused web route %s: %d", route, response.Code)
	}
}

func TestMetadataCollectionsAndScopedUndoPersistThroughApplication(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	directory := t.TempDir()
	shared, host := start(t, directory)
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	details := notes.Details{Pinned: true, Tag: "work", ReminderDate: "2028-02-29", ReminderTime: "09:45"}
	created, err := shared.Service.SaveDetails(ctx, "", "Persistent metadata", "Original body", details)
	mustErrIf(t, err != nil || created.Details != details, "metadata create: %+v, %v", created, err)
	legacy, err := shared.Service.Save(ctx, created.ID, "Legacy text update", "Preserve metadata")
	mustErrIf(t, err != nil || legacy.Details != details, "legacy Save reset metadata: %+v, %v", legacy, err)
	for _, invalid := range []notes.Details{
		{Tag: "shared"}, {Tag: "unknown"}, {ReminderDate: "2027-02-29"},
		{ReminderDate: "2028-2-09"}, {ReminderTime: "9:45"}, {ReminderTime: "24:00"},
		{ReminderDate: "0000-01-01"},
	} {
		if _, err := shared.Service.SaveDetails(ctx, created.ID, "Must not save", "", invalid); err == nil {
			t.Fatalf("accepted invalid metadata: %+v", invalid)
		}
	}
	foreignContext := handler.SetUser(context.Background(), localapp.ForID("other-owner"))
	foreign, err := shared.Service.Save(foreignContext, "", "Foreign note", "Private")
	mustErr(t, err)
	if _, err := shared.Service.SaveDetails(foreignContext, created.ID, "Stolen", "", details); !errors.Is(err, notes.ErrNotFound) {
		t.Fatalf("foreign metadata save: %v", err)
	}
	if _, err := shared.Service.Change(ctx, []string{created.ID, foreign.ID}, notes.Change{Kind: "trash"}); !errors.Is(err, notes.ErrNotFound) {
		t.Fatalf("foreign selected ID accepted: %v", err)
	}
	unchanged, _ := shared.Service.Get(ctx, created.ID)
	mustErrIf(t, unchanged.Trashed, "owner preflight failure partially trashed the authorized note")
	changed, err := shared.Service.Change(ctx, []string{created.ID}, notes.Change{Kind: "archive"})
	mustErrIf(t, err != nil || changed.Count != 1 || changed.Undo == "" || strings.Contains(changed.Undo, created.ID), "archive receipt: %+v, %v", changed, err)
	if active, err := shared.Service.List(ctx, ""); err != nil || len(active) != 0 {
		t.Fatalf("archive leaked into legacy list: %+v, %v", active, err)
	}
	archived, err := shared.Service.Collection(ctx, notes.Query{View: "archived", Tag: "work"})
	mustErrIf(t, err != nil || archived.Total != 1 || archived.Notes[0].ID != created.ID, "archived collection: %+v, %v", archived, err)
	if _, err := shared.Service.Undo(foreignContext, changed.Undo); !errors.Is(err, notes.ErrUndoUnavailable) {
		t.Fatalf("foreign undo: %v", err)
	}
	if _, err := application.Service(shared.App).Undo(ctx, changed.Undo); !errors.Is(err, notes.ErrUndoUnavailable) {
		t.Fatalf("another service accepted this process-local receipt: %v", err)
	}
	if _, err := shared.Service.Save(ctx, created.ID, "Updated after archive", "Keep this text on undo"); err != nil {
		t.Fatal(err)
	}
	if undone, err := shared.Service.Undo(ctx, changed.Undo); err != nil || undone.Count != 1 {
		t.Fatalf("authorized undo: %+v, %v", undone, err)
	}
	if _, err := shared.Service.Undo(ctx, changed.Undo); !errors.Is(err, notes.ErrUndoUnavailable) {
		t.Fatalf("receipt replay: %v", err)
	}
	undoNote, _ := shared.Service.Get(ctx, created.ID)
	mustErrIf(t, undoNote.Body != "Keep this text on undo" || undoNote.Details != details, "undo overwrote text or metadata: %+v", undoNote)
	trashed, err := shared.Service.Change(ctx, []string{created.ID}, notes.Change{Kind: "trash"})
	mustErr(t, err)
	stop(t, host)
	restarted, _ := start(t, directory)
	ctx = handler.SetUser(context.Background(), restarted.Data.User)
	again, err := restarted.Service.Get(ctx, created.ID)
	mustErrIf(t, err != nil || !again.Trashed || again.Tag != "work" || !again.Pinned || again.ReminderDate != details.ReminderDate || again.ReminderTime != details.ReminderTime,
		"metadata did not persist: %+v, %v", again, err)
	trash, err := restarted.Service.Collection(ctx, notes.Query{View: "trash"})
	mustErrIf(t, err != nil || trash.Total != 1 || trash.Notes[0].ID != created.ID, "trash did not persist: %+v, %v", trash, err)
	if _, err := restarted.Service.Undo(ctx, trashed.Undo); !errors.Is(err, notes.ErrUndoUnavailable) {
		t.Fatalf("restart revived undo receipt: %v", err)
	}
	if _, err := restarted.Service.Change(ctx, []string{created.ID}, notes.Change{Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	visible, _ := restarted.Service.List(ctx, "")
	mustErrIf(t, len(visible) != 1 || visible[0].Body != undoNote.Body, "restored note: %+v", visible)
}

func TestApplicationCollectionsAccumulateStableIDsAndRejectInvalidSelection(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	shared, _ := start(t, t.TempDir())
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	var ids []string
	for index := range 23 {
		created, err := shared.Service.Save(ctx, "", fmt.Sprintf("Note %02d", index), "Body")
		mustErr(t, err)
		ids = append(ids, created.ID)
	}
	first, err := shared.Service.Collection(ctx, notes.Query{Order: "title"})
	mustErrIf(t, err != nil || len(first.Notes) != 10 || first.Next != "2" || first.Total != 10, "first page: %+v, %v", first, err)
	second, _ := shared.Service.Collection(ctx, notes.Query{Order: "title", Page: 2})
	last, _ := shared.Service.Collection(ctx, notes.Query{Order: "title", Page: 3})
	mustErrIf(t, len(second.Notes) != 20 || second.Next != "3" || len(last.Notes) != 23 || last.Next != "", "accumulation: second=%+v last=%+v", second, last)
	for index, item := range first.Notes {
		mustErrIf(t, item.ID != second.Notes[index].ID || item.ID != ids[index], "paging replaced stable IDs or preceding rows")
	}
	for _, selection := range [][]string{nil, {ids[0], ids[0]}, {"missing"}, ids[:21]} {
		if _, err := shared.Service.Change(ctx, selection, notes.Change{Kind: "tag", Tag: "ideas"}); err == nil {
			t.Fatalf("invalid selection accepted: %+v", selection)
		}
	}
	if _, err := shared.Service.Change(ctx, ids[:2], notes.Change{Kind: "tag", Tag: "ideas"}); err != nil {
		t.Fatal(err)
	}
	filtered, err := shared.Service.Collection(ctx, notes.Query{Tag: "ideas", Search: "Note"})
	mustErrIf(t, err != nil || filtered.Total != 2, "filtered collection: %+v, %v", filtered, err)
}

func TestRelevancePagingKeepsEveryMatchingID(t *testing.T) {
	shared, _ := start(t, t.TempDir())
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	for index := range 125 {
		_, err := shared.Service.Save(ctx, "", fmt.Sprintf("Other %03d", index), "The literal needle is in this body.")
		mustErr(t, err)
	}
	exact, err := shared.Service.Save(ctx, "", "Needle", strings.Repeat("before ", 40)+"needle passage")
	mustErr(t, err)
	query := notes.Query{Search: "needle", Order: "relevance", Page: 1}
	seen := map[string]bool{}
	windows := 0
	lastBoundary := ""
	for {
		result, err := shared.Service.Collection(ctx, query)
		mustErr(t, err)
		mustErrIf(t, len(seen) == 0 && result.Notes[0].ID != exact.ID, "exact title did not rank first")
		for _, note := range result.Notes {
			seen[note.ID] = true
		}
		if result.Next == "" {
			break
		}
		mustErr(t, query.SetPage(result.Next))
		if query.After != nil && query.After.ID != lastBoundary {
			windows++
			lastBoundary = query.After.ID
		}
		mustErrIf(t, windows > 2, "relevance pagination looped")
	}
	mustErrIf(t, len(seen) != 126 || windows != 1, "lost matches across windows: %d, %d", len(seen), windows)
}

func TestConcurrentEditorSavePreservesTheFirstCommit(t *testing.T) {
	shared, _ := start(t, t.TempDir())
	ctx := handler.SetUser(context.Background(), shared.Data.User)
	note, err := shared.Service.Save(ctx, "", "Original", "Original text")
	mustErr(t, err)
	baseline := notes.EditorValues(note)
	var wait sync.WaitGroup
	results := make(chan error, 2)
	for _, body := range []string{"Edit A", "Edit B"} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := shared.Service.SaveDetailsIfUnchanged(ctx, note.ID, note.Title, body, note.Details, baseline)
			results <- err
		}()
	}
	wait.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, notes.ErrChanged) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	mustErrIf(t, success != 1 || conflicts != 1, "concurrent edits: saved=%d conflicts=%d", success, conflicts)
}
