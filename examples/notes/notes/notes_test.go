package notes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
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

type partialRepository struct {
	recordingRepository
	items  map[string]Note
	writes int
}

func (repository *partialRepository) Owner(context.Context) (string, error) { return "owner", nil }

func (repository *partialRepository) Get(_ context.Context, id string) (Note, error) {
	item, ok := repository.items[id]
	if !ok {
		return Note{}, ErrNotFound
	}
	return item, nil
}

func (repository *partialRepository) SaveMetadata(_ context.Context, id string, details Details) (Note, error) {
	repository.writes++
	if repository.writes == 2 {
		return Note{}, errors.New("storage unavailable")
	}
	item := repository.items[id]
	item.Details = details
	repository.items[id] = item
	return item, nil
}

func TestPartialBulkWriteReportsProgressAndUndoPreservesNewText(t *testing.T) {
	repository := &partialRepository{items: map[string]Note{"one": {ID: "one", Title: "One", Body: "Original"}, "two": {ID: "two", Title: "Two"}}}
	service := New(repository)
	result, err := service.Change(context.Background(), []string{"one", "two"}, Change{Kind: "archive"})
	mustErrIf(t, err == nil || result.Count != 1 || result.Undo == "" || !repository.items["one"].Archived || repository.items["two"].Archived, "partial result: %+v %v", result, err)
	first := repository.items["one"]
	first.Body = "Edited after bulk action"
	repository.items["one"] = first
	undone, err := service.Undo(context.Background(), result.Undo)
	mustErrIf(t, err != nil || undone.Count != 1 || repository.items["one"].Archived || repository.items["one"].Body != "Edited after bulk action",
		"undo lost partial progress or newer text")
}

type metadataRepository struct {
	recordingRepository
	writes int
	failAt int
}

func (repository *metadataRepository) Owner(context.Context) (string, error) { return "owner", nil }

func (repository *metadataRepository) SaveMetadata(_ context.Context, _ string, details Details) (Note, error) {
	repository.writes++
	if repository.writes == repository.failAt {
		return Note{}, errors.New("storage unavailable")
	}
	repository.note.Details = details
	return repository.note, nil
}

func TestUndoIsBoundedExpiresAndRejectsMetadataConflicts(t *testing.T) {
	repository := &metadataRepository{recordingRepository: recordingRepository{note: Note{ID: "note", Title: "Original", Body: "Keep text"}}}
	service := New(repository)
	ctx := context.Background()
	first, err := service.Change(ctx, []string{"note"}, Change{Kind: "pin"})
	mustErr(t, err)
	for range MaximumUndo {
		if _, err := service.Change(ctx, []string{"note"}, Change{Kind: "pin"}); err != nil {
			t.Fatal(err)
		}
	}
	mustErrIf(t, len(service.undo) != MaximumUndo, "unbounded undo receipts: %d", len(service.undo))
	if _, err := service.Undo(ctx, first.Undo); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatal("evicted undo was replayed")
	}
	latest := service.LatestUndo(ctx)
	entry := service.undo[latest]
	entry.expires = time.Now().Add(-time.Second)
	service.undo[latest] = entry
	if _, err := service.Undo(ctx, latest); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatal("expired undo was replayed")
	}
	changed, err := service.Change(ctx, []string{"note"}, Change{Kind: "archive"})
	mustErr(t, err)
	repository.note.Tag = "work"
	if _, err := service.Undo(ctx, changed.Undo); !errors.Is(err, ErrUndoUnavailable) {
		t.Fatal("undo overwrote newer metadata")
	}
	mustErrIf(t, repository.note.Tag != "work" || repository.note.Body != "Keep text", "undo conflict changed note data")
}

func TestFailedMetadataWriteDoesNotMintUndoOrReportSuccess(t *testing.T) {
	repository := &metadataRepository{recordingRepository: recordingRepository{note: Note{ID: "note", Title: "Original"}}, failAt: 1}
	service := New(repository)
	result, err := service.Change(context.Background(), []string{"note"}, Change{Kind: "trash"})
	mustErrIf(t, err == nil || result.Count != 0 || result.Undo != "" || len(service.undo) != 0 || repository.note.Trashed, "failed write treated as success: %+v, %v", result, err)
}

func TestChangeHubEpochFailureCancellationAndOwnerBound(t *testing.T) {
	repository := &metadataRepository{recordingRepository: recordingRepository{note: Note{ID: "note", Title: "Title"}}}
	service := New(repository)
	ctx := context.Background()
	initial, err := service.Version(ctx)
	mustErr(t, err)
	repository.err = errors.New("write rejected")
	if _, err := service.Save(ctx, "note", "Title", "Body"); err == nil {
		t.Fatal("fixture write did not fail")
	}
	unchanged, _ := service.Version(ctx)
	mustErrIf(t, unchanged != initial, "failed write bumped version")
	repository.err = nil
	if _, err := service.Save(ctx, "note", "Title", "Body"); err != nil {
		t.Fatal(err)
	}
	updated, err := service.Watch(ctx, initial)
	mustErrIf(t, err != nil || updated == initial, "confirmed write not observable: %q %v", updated, err)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := service.Watch(cancelled, updated); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	deadline, stop := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer stop()
	if _, err := service.Watch(deadline, updated); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller deadline lost: %v", err)
	}
	restarted, _ := New(repository).Version(ctx)
	mustErrIf(t, restarted == initial || restarted == updated, "process-local epoch was reused")
	var hub changeHub
	for index := range 256 {
		hub.state(fmt.Sprintf("owner-%d", index))
	}
	mustErrIf(t, len(hub.owners) != 128, "unbounded owner hub: %d", len(hub.owners))
}

func TestSearchSnippetFindsLateUnicodeMatch(t *testing.T) {
	body := strings.Repeat("unrelated words ", 40) + "😀 CAFÉ and the matching passage " + strings.Repeat("trailing ", 40)
	snippet := SearchSnippet(body, "café")
	mustErrIf(t, !strings.Contains(snippet, "CAFÉ") || !strings.HasPrefix(snippet, "…") || len([]rune(snippet)) > 162, "snippet: %q", snippet)
	matches := Matches("😀 CAFÉ café", "café")
	mustErrIf(t, len(matches) != 2 || matches[0].Start != 2 || matches[0].End != 6, "Unicode ranges: %+v", matches)
	mustErrIf(t, len(Matches("anything", "")) != 0, "empty query matched text")
	late := SearchSnippet(strings.Repeat("before ", 45)+"needle passage", "needle")
	mustErrIf(t, !strings.HasPrefix(late, "…before"), "snippet starts mid-word: %q", late)
	if matches := Matches(late, "needle"); len(matches) != 1 || matches[0].Start > 20 {
		t.Fatalf("late match pushed out of the visible preview: %q", late)
	}
	mustErrIf(t, SearchRank(Note{Title: "Calendar"}, "calendar") >= SearchRank(Note{Title: "Other", Body: "calendar"}, "calendar"), "title did not rank before body")
}

type recordingRepository struct {
	called bool
	note   Note
	err    error
}

func (repository *recordingRepository) List(context.Context, string) ([]Note, error) {
	return nil, repository.err
}

func (repository *recordingRepository) Get(context.Context, string) (Note, error) {
	return repository.note, repository.err
}

func (repository *recordingRepository) Save(_ context.Context, id, title, body string) (Note, error) {
	repository.called = true
	repository.note = Note{ID: id, Title: title, Body: body}
	return repository.note, repository.err
}

func TestSharedSaveValidation(t *testing.T) {
	for _, test := range []struct{ name, title, body string }{
		{"empty", "  ", "draft"}, {"long title", strings.Repeat("界", 201), "draft"},
		{"long body", "Title", strings.Repeat("x", (1<<20)+1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &recordingRepository{}
			_, err := New(repository).Save(context.Background(), "", test.title, test.body)
			var validation *ValidationError
			if !errors.As(err, &validation) || repository.called {
				t.Fatalf("validation = %v, repository called = %v", err, repository.called)
			}
		})
	}
	repository := &recordingRepository{}
	note, err := New(repository).Save(context.Background(), "existing", "  A thought  ", "\nKeep the whitespace.\n")
	mustErrIf(t, err != nil || note.Title != "A thought" || note.Body != "\nKeep the whitespace.\n" || note.ID != "existing", "shared save = %+v, %v", note, err)
	repository.err = errors.New("disk full")
	if _, err := New(repository).Save(context.Background(), "", "New", "Text"); !errors.Is(err, repository.err) {
		t.Fatal("repository failure was reported as a successful save")
	}
}
