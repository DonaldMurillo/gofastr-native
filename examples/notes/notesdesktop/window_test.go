package notesdesktop

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp/application"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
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

func TestDesktopNotesValidatesAndRecoversNewerEdits(t *testing.T) {
	dir := t.TempDir()
	shared, err := application.Open(dir)
	mustErr(t, err)
	old := owner.GetExtractor()
	localapp.Install()
	t.Cleanup(func() { owner.SetExtractor(old) })
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan error, 1)
	go func() { finished <- shared.App.Run(ctx, framework.ServicesHost()) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-finished:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(6 * time.Second):
			t.Error("GoFastr did not stop")
		}
	})
	select {
	case <-shared.App.ServicesReady():
	case <-time.After(5 * time.Second):
		t.Fatal("GoFastr did not start")
	}
	ctx = handler.SetUser(ctx, shared.Data.User)
	drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
	mustErr(t, err)
	w, err := New(ctx, shared.Service, drafts)
	mustErr(t, err)
	complete := func() {
		t.Helper()
		select {
		case <-w.Updates():
			w.View()
		case <-time.After(6 * time.Second):
			t.Fatal("save did not return")
		}
	}
	w.change("body", "first line\nsecond line")
	w.save()
	complete()
	mustErrIf(t, w.state.FieldErrors["title"] == "" || w.note.ID != "", "a missing title did not stop the save")
	w.change("title", "Design notes")
	w.change("pinned", "true")
	w.save()
	w.change("body", "typed during the save")
	complete()
	if w.note.ID == "" || !w.note.Pinned || w.note.Body != "first line\nsecond line" || w.state.Current["body"] != "typed during the save" || !w.state.Dirty {
		t.Fatalf("save or draft state was lost: %#v", w.state)
	}
	mustErr(t, w.Close())
	next, err := New(ctx, shared.Service, drafts)
	mustErr(t, err)
	next.choose(w.note)
	mustErrIf(t, next.state.Current["body"] != "typed during the save" || next.status != "Draft restored", "the saved note's newer draft did not reopen")
	next.discardDraft()
	mustErrIf(t, next.state.Dirty || next.state.Current["body"] != "first line\nsecond line" || next.status != "Draft discarded", "discard did not reload the saved text")
	if _, found, err := drafts.Load(ctx, draftKey(w.note.ID)); err != nil || found {
		t.Fatalf("discard left a stored draft: found=%t, err=%v", found, err)
	}
	next.change("body", "draft in this window")
	mustErr(t, next.flush(ctx))
	key := draftKey(w.note.ID)
	baseline := notes.EditorValues(w.note)
	other, err := behavior.NewEditor("other-window", key, baseline)
	mustErr(t, err)
	baseline["body"] = "draft saved elsewhere"
	replacement := other.Checkpoint(baseline)
	mustErr(t, drafts.Put(ctx, key, replacement))
	next.discardDraft()
	mustErrIf(t, !next.state.Dirty || next.state.Current["body"] != "draft in this window", "a conflicting stored draft caused the current editor to lose its changes")
	if err := next.Close(); !errors.Is(err, behavior.ErrDraftConflict) {
		t.Fatalf("a stale editor could overwrite the newer draft on close: %v", err)
	}
	persisted, found, err := drafts.Load(ctx, key)
	mustErrIf(t, err != nil || !found || !replacement.DraftRevision().Matches(persisted), "discard removed a newer stored draft: found=%t, err=%v", found, err)
}
