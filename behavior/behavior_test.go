package behavior_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/privatefile"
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

func TestCollectionQueryResetAndAccumulatedPaging(t *testing.T) {
	state := behavior.CollectionState{Query: behavior.Values{"search": "Go", "tag": "work"}, Page: "2", Selected: []string{"a"}}
	unchanged := state.WithQuery(behavior.Values{"tag": "work", "search": "Go"})
	mustErrIf(t, !reflect.DeepEqual(state, unchanged), "unchanged query lost context: %+v", unchanged)
	next, err := unchanged.LoadMore("3")
	mustErrIf(t, err != nil || next.Page != "3" || !maps.Equal(next.Query, state.Query) || !reflect.DeepEqual(next.Selected, state.Selected), "load more: %+v %v", next, err)
	next.Query["search"], next.Selected[0] = "mutated", "foreign"
	mustErrIf(t, state.Query["search"] != "Go" || state.Selected[0] != "a", "state aliases caller-owned values")
	query := behavior.Values{"search": "Rust", "tag": "work"}
	reset := state.WithQuery(query)
	query["search"] = "outside"
	mustErrIf(t, reset.Page != "" || len(reset.Selected) != 0 || reset.Query["search"] != "Rust" || state.Page != "2", "filter change did not reset page and selection: %+v", reset)
	for _, token := range []string{"", "2", "../3", "3\n", "3?limit=200", "3/4"} {
		if _, err := state.LoadMore(token); err == nil {
			t.Errorf("accepted page token %q", token)
		}
	}
}

func TestCollectionSelectionHasBoundedStableEnabledIdentity(t *testing.T) {
	available := map[string]bool{"a": true, "b": true, "disabled": false}
	for _, encoded := range []string{"null", "{}", `"a"`, `[42]`, `[null]`, `["a","a"]`, `["foreign"]`, `["disabled"]`, `["a"] []`, `["a","b"]`} {
		if _, err := behavior.DecodeSelection(encoded, available, 1); err == nil {
			t.Errorf("accepted selection %s", encoded)
		}
	}
	selected, err := behavior.DecodeSelection(` ["b", "a"] `, available, 0)
	mustErrIf(t, err != nil || !reflect.DeepEqual(selected, []string{"b", "a"}), "stable identities reordered: %v %v", selected, err)
	if maximum, err := behavior.SelectionMaximum(0); err != nil || maximum != 200 {
		t.Fatalf("default limit: %d %v", maximum, err)
	}
	for _, maximum := range []int{-1, 201} {
		if err := behavior.ValidateSelection(nil, available, maximum); err == nil {
			t.Errorf("accepted maximum %d", maximum)
		}
	}
	for _, token := range []string{"", ".", "..", "white space", "<script>", "a/b", "a\x00", "é"} {
		mustErrLogIf(t, behavior.SafeToken(token), "unsafe identity %q", token)
	}
	mustErrIf(t, !behavior.SafeToken("note_42:uuid-1.2"), "rejected a safe stable identity")
	selected = nil
	for index := 0; index < 201; index++ {
		identifier := fmt.Sprint(index)
		available[identifier] = true
		selected = append(selected, identifier)
	}
	mustErr(t, behavior.ValidateSelection(selected[:200], available, 0))
	if err := behavior.ValidateSelection(selected, available, 0); err == nil {
		t.Fatal("default maximum admitted over 200 records")
	}
}

type failingDraftStore struct {
	err error
}

func (store failingDraftStore) Load(context.Context, string) (behavior.Snapshot, bool, error) {
	return behavior.Snapshot{}, false, store.err
}

func (store failingDraftStore) Put(context.Context, string, behavior.Snapshot) error {
	return store.err
}

func (store failingDraftStore) ClearIfRevision(context.Context, string, behavior.DraftRevision) (bool, error) {
	return false, store.err
}

func TestDraftRevisionIncludesSessionAndSaveAttempt(t *testing.T) {
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "draft"}
	checkpoint := editor.Checkpoint(current)
	mustErrIf(t, !checkpoint.DraftRevision().Matches(checkpoint), "checkpoint does not match its own revision")
	begin := editor.Begin(current)
	mustErrIf(t, checkpoint.DraftRevision().Matches(begin.Snapshot) || checkpoint.Revision != begin.Snapshot.Revision,
		"new save attempt must change draft identity without inventing a field edit")
	finish := editor.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), current)
	mustErrIf(t, finish.ClearDraft == nil || !finish.ClearDraft.Matches(begin.Snapshot) || !finish.ClearDraft.Matches(finish.Snapshot),
		"successful save cleanup does not cover submitted/completed snapshots")
	next := editor.Begin(current)
	mustErrIf(t, finish.ClearDraft.Matches(next.Snapshot), "old cleanup covers a newer pending save at the same field revision")
	reopened := newEditor(t, nil).Checkpoint(current)
	mustErrIf(t, checkpoint.DraftRevision().Matches(reopened) || checkpoint.DraftToken == reopened.DraftToken,
		"reopening reused a draft token, even with an accidentally reused instance ID")
	mustErrIf(t, (behavior.DraftRevision{}).Matches(behavior.Snapshot{}), "zero revision matched an unidentified draft")
}

func TestDraftStoreFailureCannotAcknowledgeKeepDraftOrUndoCommittedSave(t *testing.T) {
	var store behavior.DraftStore = failingDraftStore{err: errors.New("disk full")}
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "draft"}
	leave := editor.Leave(current)
	if err := store.Put(context.Background(), "key", leave.Snapshot); err == nil {
		t.Fatal("checkpoint unexpectedly succeeded")
	}
	if snapshot := editor.Snapshot(); !snapshot.Dirty || !reflect.DeepEqual(snapshot, leave.Snapshot) {
		t.Fatalf("failed checkpoint changed policy: %+v", snapshot)
	}
	begin := editor.Begin(current)
	finish := editor.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), current)
	if cleared, err := store.ClearIfRevision(context.Background(), "key", *finish.ClearDraft); cleared || err == nil {
		t.Fatalf("cleanup unexpectedly succeeded: %v, %v", cleared, err)
	}
	if snapshot := editor.Snapshot(); snapshot.Outcome != behavior.SaveSucceeded || snapshot.Dirty {
		t.Fatalf("cleanup failure undid committed save: %+v", snapshot)
	}
}

func newEditor(t *testing.T, baseline behavior.Values) *behavior.Editor {
	t.Helper()
	editor, err := behavior.NewEditor("screen-1", "/items/new", baseline)
	mustErr(t, err)
	return editor
}

func saveResult(submission *behavior.Submission, outcome behavior.Outcome) behavior.Result {
	return behavior.Result{InstanceID: submission.InstanceID, Token: submission.Token, Revision: submission.Revision, Outcome: outcome}
}

func TestEditorCheckpointsAreCompleteDetachedSnapshots(t *testing.T) {
	if _, err := behavior.NewEditor("", "", nil); err == nil {
		t.Fatal("empty instance ID was accepted")
	}
	baseline := behavior.Values{"title": "original", "body": "body"}
	editor := newEditor(t, baseline)
	baseline["title"] = "outside mutation"
	initial := editor.Snapshot()
	mustErrIf(t, initial.InstanceID != "screen-1" || initial.Route != "/items/new" || initial.Revision != 0 || initial.Dirty || initial.Pending, "initial snapshot = %+v", initial)
	initial.Baseline["title"] = "returned mutation"
	initial.Current["title"] = "returned mutation"
	if snapshot := editor.Checkpoint(behavior.Values{"title": "original", "body": "body"}); snapshot.Revision != 0 {
		t.Fatalf("identical checkpoint advanced revision: %+v", snapshot)
	}
	current := behavior.Values{"title": "changed"}
	snapshot := editor.Checkpoint(current)
	current["title"] = "outside mutation"
	mustErrIf(t, snapshot.Revision != 1 || !snapshot.Dirty || len(snapshot.Current) != 1 || snapshot.Current["title"] != "changed", "complete checkpoint = %+v", snapshot)
	mustErrIf(t, editor.Snapshot().Current["title"] != "changed", "input map aliases editor state")
	reverted := editor.Checkpoint(behavior.Values{"title": "original", "body": "body"})
	mustErrIf(t, reverted.Revision != 2 || reverted.Dirty, "reverted checkpoint = %+v", reverted)
}

func TestBeginFreezesSubmissionAndRejectsDuplicate(t *testing.T) {
	editor := newEditor(t, nil)
	first := editor.Begin(behavior.Values{"title": "submitted"})
	mustErrIf(t, !first.Admitted || first.Submission.Token != 1 || first.Submission.Revision != 1 || !first.Snapshot.Pending, "first admission = %+v", first)
	first.Submission.Values["title"] = "outside mutation"
	first.Snapshot.Submitted.Values["title"] = "snapshot mutation"
	first.Snapshot.Current["title"] = "current mutation"
	duplicate := editor.Begin(behavior.Values{"title": "newer"})
	mustErrIf(t, duplicate.Admitted || duplicate.Submission != nil || duplicate.Reason != behavior.ReasonPending, "duplicate admission = %+v", duplicate)
	if duplicate.Snapshot.Revision != 2 || duplicate.Snapshot.Submitted.Values["title"] != "submitted" || duplicate.Snapshot.Submitted.Revision != 1 {
		t.Fatalf("duplicate changed submission: %+v", duplicate.Snapshot)
	}
}

func TestSuccessDuringTypingPreservesDraftAndAdoptsSavedRoute(t *testing.T) {
	editor := newEditor(t, nil)
	begin := editor.Begin(behavior.Values{"title": "submitted", "body": "first"})
	result := saveResult(begin.Submission, behavior.SaveSucceeded)
	result.SavedRoute = "/items/42/edit"
	current := behavior.Values{"title": "newer", "body": "first"}
	finish := editor.Complete(result, current)
	mustErrIf(t, !finish.Applied || finish.MayLeave || !finish.Snapshot.Dirty || finish.Snapshot.Pending, "completion = %+v", finish)
	if finish.Snapshot.Baseline["title"] != "submitted" || finish.Snapshot.Current["title"] != "newer" || finish.Snapshot.Revision != 2 {
		t.Fatalf("save overwrote newer buffer: %+v", finish.Snapshot)
	}
	mustErrIf(t, finish.SavedRoute != result.SavedRoute || finish.Snapshot.Route != result.SavedRoute, "saved route was not adopted: %+v", finish)
	mustErrIf(t, finish.ClearDraft == nil || finish.ClearDraft.Revision != begin.Submission.Revision || finish.ClearDraft.Matches(finish.Snapshot),
		"cleanup covers newer draft: %+v", finish.ClearDraft)
	if leave := editor.Leave(current); leave.Disposition != behavior.LeaveConfirm {
		t.Fatalf("dirty successful editor may leave without confirmation: %+v", leave)
	}
	next := editor.Begin(current)
	mustErrIf(t, !next.Admitted || next.Submission.Route != result.SavedRoute || next.Submission.Token != 2, "next save would repeat create: %+v", next)
}

func TestSuccessUsesServerValuesWithoutOverwritingNewerEdits(t *testing.T) {
	for _, test := range []struct {
		name         string
		current      behavior.Values
		wantTitle    string
		wantMayLeave bool
	}{
		{name: "unchanged", current: behavior.Values{"title": " padded "}, wantTitle: "padded", wantMayLeave: true},
		{name: "typing", current: behavior.Values{"title": "newer"}, wantTitle: "newer"},
	} {
		t.Run(test.name, func(t *testing.T) {
			editor := newEditor(t, nil)
			begin := editor.Begin(behavior.Values{"title": " padded "})
			result := saveResult(begin.Submission, behavior.SaveSucceeded)
			result.Values = behavior.Values{"title": "padded"}
			finish := editor.Complete(result, test.current)
			result.Values["title"] = "outside mutation"
			mustErrIf(t, !finish.Applied || finish.MayLeave != test.wantMayLeave || finish.Snapshot.Current["title"] != test.wantTitle || finish.Snapshot.Baseline["title"] != "padded",
				"server-confirmed completion = %+v", finish)
			mustErrIf(t, editor.Snapshot().Baseline["title"] != "padded", "server values alias editor baseline")
		})
	}
}

func TestSuccessWithoutNewerEditsMayLeave(t *testing.T) {
	editor := newEditor(t, behavior.Values{"title": "original"})
	current := behavior.Values{"title": "saved"}
	begin := editor.Begin(current)
	finish := editor.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), current)
	mustErrIf(t, !finish.Applied || !finish.MayLeave || finish.Snapshot.Dirty || finish.Snapshot.Outcome != behavior.SaveSucceeded, "successful completion = %+v", finish)
	mustErrIf(t, !maps.Equal(finish.Snapshot.Baseline, current) || !finish.ClearDraft.Matches(finish.Snapshot), "successful save baseline/cleanup = %+v", finish)
	mustErrIf(t, editor.Leave(current).Disposition != behavior.LeaveAllow, "clean editor cannot leave")
}

func TestCanonicalEmptySuccessCleansOnlyItsAcknowledgedRevision(t *testing.T) {
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "submitted"}
	begin := editor.Begin(current)
	result := saveResult(begin.Submission, behavior.SaveSucceeded)
	result.Values = behavior.Values{}
	finish := editor.Complete(result, current)
	mustErrIf(t, !finish.Applied || !finish.MayLeave || finish.Snapshot.Dirty || len(finish.Snapshot.Current) != 0 || len(finish.Snapshot.Baseline) != 0,
		"empty canonical snapshot = %+v", finish)
	mustErrIf(t, finish.ClearDraft == nil || !finish.ClearDraft.Matches(finish.Snapshot), "canonical completion cannot clean its acknowledged snapshot: %+v", finish.ClearDraft)
	newer := editor.Checkpoint(behavior.Values{"title": "newer"})
	mustErrIf(t, finish.ClearDraft.Matches(newer), "canonical completion cleanup covers later edits")
}

func TestResettingValuesCannotResetUnknownOutcome(t *testing.T) {
	editor := newEditor(t, nil)
	begin := editor.Begin(behavior.Values{"title": "submitted"})
	editor.Complete(saveResult(begin.Submission, behavior.SaveUnknown), begin.Submission.Values)
	baseline := editor.Snapshot().Baseline
	reset := editor.Checkpoint(baseline)
	mustErrIf(t, reset.Dirty || reset.Outcome != behavior.SaveUnknown, "reset values = %+v", reset)
	mustErrIf(t, editor.Begin(baseline).Admitted || editor.Leave(baseline).Disposition != behavior.LeaveBlock, "discarding text silently authorized an uncertain mutation retry/leave")
}

func TestFailureRetainsValuesAndErrorsUntilTheirFieldChanges(t *testing.T) {
	editor := newEditor(t, behavior.Values{"title": "original", "body": "original"})
	current := behavior.Values{"title": "bad", "body": "bad"}
	begin := editor.Begin(current)
	result := saveResult(begin.Submission, behavior.SaveFailed)
	result.FieldErrors = behavior.FieldErrors{"title": "required", "body": "too long"}
	result.Message = "Validation failed"
	result.SavedRoute = "/must-not-adopt"
	finish := editor.Complete(result, current)
	mustErrIf(t, !finish.Applied || finish.MayLeave || finish.ClearDraft != nil || finish.Snapshot.Outcome != behavior.SaveFailed || !finish.Snapshot.Dirty,
		"failed completion = %+v", finish)
	if finish.Snapshot.Message != result.Message || !maps.Equal(finish.Snapshot.FieldErrors, result.FieldErrors) || finish.Snapshot.Route != "/items/new" {
		t.Fatalf("failure details = %+v", finish.Snapshot)
	}
	result.FieldErrors["title"] = "outside mutation"
	finish.Snapshot.FieldErrors["body"] = "returned mutation"
	current["title"] = "fixed"
	checkpoint := editor.Checkpoint(current)
	if _, exists := checkpoint.FieldErrors["title"]; exists || checkpoint.FieldErrors["body"] != "too long" {
		t.Fatalf("editing one field erased another field error: %+v", checkpoint)
	}
	retry := editor.Begin(current)
	mustErrIf(t, !retry.Admitted || retry.Submission.Token != begin.Submission.Token+1 || retry.Snapshot.FieldErrors["body"] != "too long", "known failure retry = %+v", retry)
}

func TestLateValidationErrorsDoNotAttachToChangedFields(t *testing.T) {
	editor := newEditor(t, nil)
	begin := editor.Begin(behavior.Values{"title": "bad", "body": "bad", "optional": ""})
	result := saveResult(begin.Submission, behavior.SaveFailed)
	result.FieldErrors = behavior.FieldErrors{"title": "required", "body": "too long", "optional": "bad", "missing": "bad"}
	finish := editor.Complete(result, behavior.Values{"title": "fixed", "body": "bad", "missing": ""})
	if !reflect.DeepEqual(finish.Snapshot.FieldErrors, behavior.FieldErrors{"body": "too long"}) {
		t.Fatalf("stale field errors = %+v", finish.Snapshot.FieldErrors)
	}
	if finish.Snapshot.Current["title"] != "fixed" || finish.Snapshot.Baseline["title"] != "" {
		t.Fatalf("validation replaced current/baseline: %+v", finish.Snapshot)
	}
}

func TestUnknownBlocksRetryAndLeaveUntilAuthoritativeResolution(t *testing.T) {
	for _, outcome := range []behavior.Outcome{behavior.SaveSucceeded, behavior.SaveFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			editor := newEditor(t, nil)
			begin := editor.Begin(behavior.Values{"title": "submitted"})
			unknown := saveResult(begin.Submission, behavior.SaveUnknown)
			unknown.Message = "The response was lost"
			unknown.SavedRoute = "/unverified"
			finish := editor.Complete(unknown, behavior.Values{"title": "newer"})
			mustErrIf(t, !finish.Applied || finish.MayLeave || finish.ClearDraft != nil || finish.Snapshot.Pending || finish.Snapshot.Outcome != behavior.SaveUnknown,
				"unknown completion = %+v", finish)
			if finish.Snapshot.Route != "/items/new" || len(finish.Snapshot.Baseline) != 0 || finish.Snapshot.Current["title"] != "newer" {
				t.Fatalf("unknown changed committed state: %+v", finish.Snapshot)
			}
			current := behavior.Values{"title": "still newer"}
			if retry := editor.Begin(current); retry.Admitted || retry.Reason != behavior.ReasonUnknown || retry.Submission != nil {
				t.Fatalf("unknown allowed unsafe retry: %+v", retry)
			}
			if leave := editor.Leave(current); leave.Disposition != behavior.LeaveBlock || leave.Reason != behavior.ReasonUnknown {
				t.Fatalf("unknown allowed automatic leave: %+v", leave)
			}
			if replay := editor.Complete(unknown, current); replay.Applied || replay.Reason != behavior.ReasonStale {
				t.Fatalf("duplicate unknown was accepted: %+v", replay)
			}
			resolved := editor.Complete(saveResult(begin.Submission, outcome), current)
			mustErrIf(t, !resolved.Applied || resolved.Snapshot.Outcome != outcome || resolved.MayLeave, "authoritative resolution = %+v", resolved)
			mustErrIf(t, !editor.Begin(current).Admitted, "authoritatively resolved outcome still blocks submission")
		})
	}
}

func TestStaleAndInvalidCompletionsCannotMutateState(t *testing.T) {
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "submitted"}
	begin := editor.Begin(current)
	for _, test := range []struct {
		name   string
		change func(*behavior.Result)
		reason behavior.Reason
	}{
		{name: "instance", change: func(result *behavior.Result) { result.InstanceID = "replacement-screen" }, reason: behavior.ReasonStale},
		{name: "token", change: func(result *behavior.Result) { result.Token++ }, reason: behavior.ReasonStale},
		{name: "revision", change: func(result *behavior.Result) { result.Revision++ }, reason: behavior.ReasonStale},
		{name: "outcome", change: func(result *behavior.Result) { result.Outcome = "cancelled" }, reason: behavior.ReasonInvalidOutcome},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := editor.Snapshot()
			result := saveResult(begin.Submission, behavior.SaveSucceeded)
			test.change(&result)
			finish := editor.Complete(result, behavior.Values{"title": "stale buffer"})
			mustErrIf(t, finish.Applied || finish.MayLeave || finish.ClearDraft != nil || finish.Reason != test.reason || !reflect.DeepEqual(before, editor.Snapshot()),
				"rejected result changed state: %+v", finish)
		})
	}
	editor.Complete(saveResult(begin.Submission, behavior.SaveFailed), current)
	before := editor.Snapshot()
	if replay := editor.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), nil); replay.Applied || !reflect.DeepEqual(before, editor.Snapshot()) {
		t.Fatalf("terminal result replay was accepted: %+v", replay)
	}
	newer := editor.Begin(behavior.Values{"title": "retry"})
	before = editor.Snapshot()
	if stale := editor.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), nil); stale.Applied || !reflect.DeepEqual(before, editor.Snapshot()) {
		t.Fatalf("old request overwrote new request: %+v", stale)
	}
	mustErrIf(t, !editor.Complete(saveResult(newer.Submission, behavior.SaveSucceeded), newer.Submission.Values).Applied, "current request was rejected")
	replacement, err := behavior.NewEditor("screen-2", "/items/new", nil)
	mustErr(t, err)
	replacement.Begin(current)
	mustErrIf(t, replacement.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), current).Applied, "same-route replacement accepted previous instance completion")
	unsubmitted := newEditor(t, nil)
	mustErrIf(t, unsubmitted.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), current).Applied, "unsubmitted editor accepted completion")
}

func TestLeaveCheckpointsBufferAndBlocksPendingSave(t *testing.T) {
	editor := newEditor(t, behavior.Values{"title": "original"})
	if decision := editor.Leave(behavior.Values{"title": "original"}); decision.Disposition != behavior.LeaveAllow {
		t.Fatalf("clean leave = %+v", decision)
	}
	current := behavior.Values{"title": "newer"}
	if decision := editor.Leave(current); decision.Disposition != behavior.LeaveConfirm || decision.Reason != behavior.ReasonDirty || decision.Snapshot.Revision != 1 {
		t.Fatalf("dirty leave = %+v", decision)
	}
	editor.Begin(current)
	current["title"] = "typing"
	if decision := editor.Leave(current); decision.Disposition != behavior.LeaveBlock || decision.Reason != behavior.ReasonPending || decision.Snapshot.Current["title"] != "typing" {
		t.Fatalf("pending leave = %+v", decision)
	}
}

func TestRestoreKeepsFreshIdentityRouteAndEntityBaseline(t *testing.T) {
	old := newEditor(t, behavior.Values{"title": "old baseline"})
	old.Begin(behavior.Values{"title": "recovered draft"})
	for _, pending := range []bool{true, false} {
		snapshot := old.Snapshot()
		if !pending {
			snapshot.Pending = false
			snapshot.Outcome = behavior.SaveUnknown
		}
		fresh, err := behavior.NewEditor("fresh-screen", "/items/42/edit", behavior.Values{"title": "fresh entity"})
		mustErr(t, err)
		mustErr(t, fresh.Restore(snapshot))
		restored := fresh.Snapshot()
		mustErrIf(t, restored.InstanceID != "fresh-screen" || restored.Route != "/items/42/edit" || restored.Baseline["title"] != "fresh entity" || restored.Current["title"] != "recovered draft",
			"restore overwrote fresh editor identity/baseline: %+v", restored)
		mustErrIf(t, restored.Pending || restored.Submitted != nil || restored.Outcome != behavior.SaveUnknown || restored.DraftToken == snapshot.DraftToken,
			"restore revived old mutation identity: %+v", restored)
		mustErrIf(t, fresh.Begin(restored.Current).Admitted || fresh.Leave(restored.Current).Disposition != behavior.LeaveBlock, "restored uncertain save allowed retry/automatic leave")
		mustErrIf(t, fresh.Complete(saveResult(snapshot.Submitted, behavior.SaveSucceeded), restored.Current).Applied, "restored screen accepted original screen completion")
		if err := fresh.Restore(snapshot); err == nil {
			t.Fatal("restore reset an already restored editor")
		}
	}
	known := newEditor(t, nil).Checkpoint(behavior.Values{"title": "known draft"})
	fresh := newEditor(t, behavior.Values{"title": "saved entity"})
	if err := fresh.Restore(known); err != nil || !fresh.Begin(known.Current).Admitted {
		t.Fatalf("known draft cannot be resumed: %v", err)
	}
	if err := newEditor(t, nil).Restore(behavior.Snapshot{}); err == nil {
		t.Fatal("invalid restore was accepted")
	}
}

func TestConcurrentBeginAdmitsOnlyOneMutation(t *testing.T) {
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "submitted"}
	decisions := make(chan behavior.BeginDecision, 32)
	var workers sync.WaitGroup
	for range cap(decisions) {
		workers.Go(func() { decisions <- editor.Begin(current) })
	}
	workers.Wait()
	close(decisions)
	var admitted []*behavior.Submission
	for decision := range decisions {
		if decision.Admitted {
			admitted = append(admitted, decision.Submission)
		} else if decision.Reason != behavior.ReasonPending {
			t.Fatalf("concurrent denial = %+v", decision)
		}
	}
	mustErrIf(t, len(admitted) != 1, "admitted %d concurrent mutations", len(admitted))
	for range 16 {
		workers.Go(func() {
			editor.Checkpoint(current)
			editor.Snapshot()
			editor.Leave(current)
			editor.Complete(saveResult(admitted[0], behavior.SaveSucceeded), current)
		})
	}
	workers.Wait()
	if snapshot := editor.Snapshot(); snapshot.Pending || snapshot.Outcome != behavior.SaveSucceeded || snapshot.Dirty {
		t.Fatalf("concurrent final state = %+v", snapshot)
	}
}

func TestDecisionsAndSnapshotsRoundTripJSON(t *testing.T) {
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "saved"}
	begin := editor.Begin(current)
	assertJSONRoundTrip(t, begin)
	assertJSONRoundTrip(t, begin.Snapshot)
	finish := editor.Complete(saveResult(begin.Submission, behavior.SaveSucceeded), current)
	assertJSONRoundTrip(t, finish)
	assertJSONRoundTrip(t, editor.Leave(current))
	result := behavior.Result{Values: behavior.Values{}}
	encoded, err := json.Marshal(result)
	mustErr(t, err)
	var decoded behavior.Result
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Values == nil {
		t.Fatalf("empty confirmed snapshot became absent: %s, %v", encoded, err)
	}
}

func assertJSONRoundTrip[Value any](t *testing.T, value Value) {
	t.Helper()
	encoded, err := json.Marshal(value)
	mustErr(t, err)
	var decoded Value
	mustErr(t, json.Unmarshal(encoded, &decoded))
	mustErrIf(t, !reflect.DeepEqual(value, decoded), "JSON roundtrip mismatch: %s", encoded)
}

func newFileStore(t *testing.T) (*behavior.FileDraftStore, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "drafts")
	store, err := behavior.NewFileDraftStore(root)
	mustErr(t, err)
	return store, root
}

func draftPath(root, key string) string {
	digest := sha256.Sum256([]byte(key))
	return filepath.Join(root, hex.EncodeToString(digest[:])+".json")
}

func TestFileDraftStorePersistsOwnerOnlyHashedAtomicFiles(t *testing.T) {
	ctx := context.Background()
	store, root := newFileStore(t)
	var seam behavior.DraftStore = store
	key := "../../installation/account/item/private-draft"
	snapshot := newEditor(t, nil).Checkpoint(behavior.Values{"title": "saved draft 🌎", "body": "first\nsecond"})
	mustErr(t, seam.Put(ctx, key, snapshot))
	for path, permissions := range map[string]os.FileMode{root: 0o700, draftPath(root, key): 0o600} {
		info, err := os.Stat(path)
		mustErrIf(t, err != nil || privatefile.Check(path) != nil || runtime.GOOS != "windows" && info.Mode().Perm() != permissions, "permissions for %s = %v, %v", path, info, err)
	}
	files, err := os.ReadDir(root)
	mustErrIf(t, err != nil || len(files) != 1 || files[0].Name() != filepath.Base(draftPath(root, key)), "unexpected files/leftover temporary writes: %v, %v", files, err)
	snapshot.Current["title"] = "input mutation"
	reopened, err := behavior.NewFileDraftStore(root)
	mustErr(t, err)
	recovered, exists, err := reopened.Load(ctx, key)
	mustErrIf(t, err != nil || !exists || recovered.Current["title"] != "saved draft 🌎", "reopened draft = %+v, %v, %v", recovered, exists, err)
	recovered.Current["title"] = "read mutation"
	again, _, err := reopened.Load(ctx, key)
	mustErrIf(t, err != nil || again.Current["title"] != "saved draft 🌎", "read aliases stored draft: %+v, %v", again, err)
	if _, exists, err := seam.Load(ctx, "not-written"); exists || err != nil {
		t.Fatalf("missing draft = %v, %v", exists, err)
	}
}

func TestFileDraftConditionalClearProtectsReopenedScreensAtSameSemanticKey(t *testing.T) {
	ctx := context.Background()
	store, root := newFileStore(t)
	key := "installation/account/item-42"
	old := newEditor(t, nil).Checkpoint(behavior.Values{"title": "old screen"})
	mustErr(t, store.Put(ctx, key, old))
	reopened, err := behavior.NewFileDraftStore(root)
	mustErr(t, err)
	newScreen, err := behavior.NewEditor("screen-2", "/items/42/edit", nil)
	mustErr(t, err)
	newer := newScreen.Checkpoint(behavior.Values{"title": "new screen, same local revision"})
	mustErrIf(t, newer.Revision != old.Revision, "test must exercise colliding screen-local revisions")
	mustErr(t, reopened.Put(ctx, key, newer))
	if cleared, err := store.ClearIfRevision(ctx, key, old.DraftRevision()); cleared || err != nil {
		t.Fatalf("old screen cleared reopened draft: %v, %v", cleared, err)
	}
	if cleared, err := store.ClearIfRevision(ctx, "other-key", newer.DraftRevision()); cleared || err != nil {
		t.Fatalf("unrelated key cleanup = %v, %v", cleared, err)
	}
	recovered, exists, err := store.Load(ctx, key)
	mustErrIf(t, err != nil || !exists || !reflect.DeepEqual(recovered, newer), "newer draft was lost: %+v, %v, %v", recovered, exists, err)
	if cleared, err := store.ClearIfRevision(ctx, key, newer.DraftRevision()); !cleared || err != nil {
		t.Fatalf("matching clear = %v, %v", cleared, err)
	}
	if cleared, err := store.ClearIfRevision(ctx, key, newer.DraftRevision()); cleared || err != nil {
		t.Fatalf("replayed clear = %v, %v", cleared, err)
	}
}

func TestFileDraftConditionalWriteAcceptsOneEditorOfTheSameRevision(t *testing.T) {
	ctx := t.Context()
	store, root := newFileStore(t)
	other, err := behavior.NewFileDraftStore(root)
	mustErr(t, err)
	old := newEditor(t, nil).Checkpoint(behavior.Values{"title": "original"})
	mustErr(t, store.PutIfRevision(ctx, "key", old, nil))
	if err := other.PutIfRevision(ctx, "key", old, nil); !errors.Is(err, behavior.ErrDraftConflict) {
		t.Fatalf("write to an occupied key with no expected revision: %v", err)
	}
	expected := old.DraftRevision()
	type write struct {
		snapshot behavior.Snapshot
		err      error
	}
	results := make(chan write, 2)
	names := [2]string{"first", "second"}
	for i, writer := range []*behavior.FileDraftStore{store, other} {
		name := names[i]
		editor, err := behavior.NewEditor(name, old.Route, old.Current)
		mustErr(t, err)
		snapshot := editor.Checkpoint(behavior.Values{"title": name})
		go func() { results <- write{snapshot, writer.PutIfRevision(ctx, "key", snapshot, &expected)} }()
	}
	var winner behavior.DraftRevision
	successes := 0
	for range 2 {
		result := <-results
		switch {
		case result.err == nil:
			winner = result.snapshot.DraftRevision()
			successes++
		case !errors.Is(result.err, behavior.ErrDraftConflict):
			t.Fatal(result.err)
		}
	}
	recovered, exists, err := store.Load(ctx, "key")
	if err != nil || !exists || successes != 1 || !winner.Matches(recovered) {
		t.Fatalf("conditional write winners = %d, final revision = %+v, exists = %t, err = %v", successes, recovered.DraftRevision(), exists, err)
	}
}

func TestFileDraftConcurrentOldClearCannotDeleteNewCheckpoint(t *testing.T) {
	ctx := context.Background()
	store, root := newFileStore(t)
	other, err := behavior.NewFileDraftStore(root)
	mustErr(t, err)
	editor := newEditor(t, nil)
	old := editor.Checkpoint(behavior.Values{"title": "old"})
	mustErr(t, store.Put(ctx, "key", old))
	newer := editor.Checkpoint(behavior.Values{"title": "newer"})
	results := make(chan error, 24)
	var workers sync.WaitGroup
	workers.Go(func() { results <- other.Put(ctx, "key", newer) })
	for range cap(results) - 1 {
		workers.Go(func() {
			_, err := store.ClearIfRevision(ctx, "key", old.DraftRevision())
			results <- err
		})
	}
	workers.Wait()
	close(results)
	for err := range results {
		mustErr(t, err)
	}
	latest, exists, err := store.Load(ctx, "key")
	mustErrIf(t, err != nil || !exists || !reflect.DeepEqual(latest, newer), "old clear raced away new draft: %+v, %v, %v", latest, exists, err)
	if err := store.Put(ctx, "key", old); !errors.Is(err, behavior.ErrDraftConflict) {
		t.Fatalf("same-session revision regression = %v", err)
	}
}

func TestFileDraftCleanupCannotDeleteNewerPendingSaveAtSameFieldRevision(t *testing.T) {
	ctx := context.Background()
	store, _ := newFileStore(t)
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "same fields"}
	first := editor.Begin(current)
	finish := editor.Complete(saveResult(first.Submission, behavior.SaveSucceeded), current)
	mustErr(t, store.Put(ctx, "key", finish.Snapshot))
	second := editor.Begin(current)
	mustErr(t, store.Put(ctx, "key", second.Snapshot))
	if cleared, err := store.ClearIfRevision(ctx, "key", *finish.ClearDraft); cleared || err != nil {
		t.Fatalf("old success cleared a new pending action: %v, %v", cleared, err)
	}
	if err := store.Put(ctx, "key", finish.Snapshot); !errors.Is(err, behavior.ErrDraftConflict) {
		t.Fatalf("late earlier save checkpoint overwrote pending state: %v", err)
	}
}

func TestFileDraftBoundsAndCancellationKeepExistingCheckpoint(t *testing.T) {
	ctx := context.Background()
	store, root := newFileStore(t)
	snapshot := newEditor(t, nil).Checkpoint(behavior.Values{"title": "safe"})
	mustErr(t, store.Put(ctx, "key", snapshot))
	for _, key := range []string{"", strings.Repeat("x", behavior.MaxDraftKeyBytes+1), string([]byte{0xff})} {
		if err := store.Put(ctx, key, snapshot); err == nil {
			t.Fatal("invalid key was accepted")
		}
	}
	for _, values := range []behavior.Values{
		{"title": strings.Repeat("x", behavior.MaxDraftBytes+1)},
		{"title": strings.Repeat("\x00", behavior.MaxDraftBytes/2)},
		tooManyFields(),
	} {
		oversized := snapshot
		oversized.Current = values
		if err := store.Put(ctx, "key", oversized); !errors.Is(err, behavior.ErrDraftTooLarge) {
			t.Fatalf("oversized input error = %v", err)
		}
	}
	invalid := snapshot
	invalid.Current = behavior.Values{"title": string([]byte{0xff})}
	if err := store.Put(ctx, "key", invalid); err == nil {
		t.Fatal("invalid UTF-8 would silently change field contents")
	}
	if err := store.Put(ctx, "key", behavior.Snapshot{}); err == nil {
		t.Fatal("unidentified draft was accepted")
	}
	if cleared, err := store.ClearIfRevision(ctx, "key", behavior.DraftRevision{}); cleared || err == nil {
		t.Fatal("cleanup without a full revision was accepted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := store.Load(cancelled, "key"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read = %v", err)
	}
	if err := store.Put(cancelled, "key", snapshot); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write = %v", err)
	}
	if cleared, err := store.ClearIfRevision(cancelled, "key", snapshot.DraftRevision()); cleared || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled clear = %v, %v", cleared, err)
	}
	latest, exists, err := store.Load(ctx, "key")
	mustErrIf(t, err != nil || !exists || !reflect.DeepEqual(latest, snapshot), "rejected operation changed persisted draft: %+v, %v, %v", latest, exists, err)
	files, err := os.ReadDir(root)
	mustErrIf(t, err != nil || len(files) != 1, "rejected write left temporary files: %v, %v", files, err)
}

func tooManyFields() behavior.Values {
	values := make(behavior.Values, behavior.MaxDraftFields+1)
	for index := range behavior.MaxDraftFields + 1 {
		values[string(rune(index))] = "value"
	}
	return values
}

func TestFileDraftRejectsCorruptOversizedAndUnsafeFiles(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{name: "invalid JSON", edit: func([]byte) []byte { return []byte("{") }},
		{name: "trailing JSON", edit: func(encoded []byte) []byte { return append(encoded, []byte(" {}")...) }},
		{name: "unknown format", edit: func(encoded []byte) []byte {
			return []byte(strings.Replace(string(encoded), `"format":1`, `"format":2`, 1))
		}},
		{name: "JSON-owned path", edit: func(encoded []byte) []byte { return append([]byte(`{"path":"../../victim",`), encoded[1:]...) }},
		{name: "oversized file", edit: func([]byte) []byte { return []byte(strings.Repeat("x", behavior.MaxDraftBytes+1)) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, root := newFileStore(t)
			snapshot := newEditor(t, nil).Snapshot()
			mustErr(t, store.Put(ctx, "key", snapshot))
			path := draftPath(root, "key")
			encoded, err := os.ReadFile(path)
			mustErr(t, err)
			mustErr(t, os.WriteFile(path, test.edit(encoded), 0o600))
			if _, _, err := store.Load(ctx, "key"); err == nil {
				t.Fatal("invalid file was read")
			}
			if err := store.Put(ctx, "key", snapshot); err == nil {
				t.Fatal("invalid file was blindly overwritten")
			}
			if cleared, err := store.ClearIfRevision(ctx, "key", snapshot.DraftRevision()); cleared || err == nil {
				t.Fatal("invalid file was blindly removed")
			}
		})
	}
	store, root := newFileStore(t)
	victim := filepath.Join(t.TempDir(), "victim")
	mustErr(t, os.WriteFile(victim, []byte("untouched"), 0o600))
	mustErr(t, os.Symlink(victim, draftPath(root, "key")))
	if _, _, err := store.Load(ctx, "key"); err == nil {
		t.Fatal("draft symlink was followed")
	}
	if err := store.Put(ctx, "key", newEditor(t, nil).Snapshot()); err == nil {
		t.Fatal("symlink was blindly replaced")
	}
	encoded, err := os.ReadFile(victim)
	mustErrIf(t, err != nil || string(encoded) != "untouched", "outside file changed: %q, %v", encoded, err)
	alias := filepath.Join(t.TempDir(), "alias")
	mustErr(t, os.Symlink(root, alias))
	if _, err := behavior.NewFileDraftStore(alias); err == nil {
		t.Fatal("symlink store root was accepted")
	}
	if _, err := behavior.NewFileDraftStore(""); err == nil {
		t.Fatal("empty store root was accepted")
	}
}

func TestFileDraftKeepsUnknownSubmissionMetadata(t *testing.T) {
	ctx := context.Background()
	store, _ := newFileStore(t)
	editor := newEditor(t, nil)
	current := behavior.Values{"title": "submitted"}
	begin := editor.Begin(current)
	finish := editor.Complete(saveResult(begin.Submission, behavior.SaveUnknown), current)
	mustErr(t, store.Put(ctx, "key", finish.Snapshot))
	recovered, exists, err := store.Load(ctx, "key")
	mustErrIf(t, err != nil || !exists || !reflect.DeepEqual(finish.Snapshot, recovered) || recovered.Outcome != behavior.SaveUnknown,
		"unknown metadata was lost: %+v, %v, %v", recovered, exists, err)
}

func TestFileDraftTightensDirectoryAndRejectsSharedFiles(t *testing.T) {
	ctx := context.Background()
	store, root := newFileStore(t)
	mustErr(t, os.Chmod(root, 0o755))
	if _, err := behavior.NewFileDraftStore(root); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(root)
	mustErrIf(t, err != nil || privatefile.Check(root) != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700, "existing directory was not tightened: %v, %v", info, err)
	snapshot := newEditor(t, nil).Snapshot()
	mustErr(t, store.Put(ctx, "key", snapshot))
	if runtime.GOOS == "windows" {
		mustErr(t, privatefile.Check(draftPath(root, "key")))
		return
	}
	mustErr(t, os.Chmod(draftPath(root, "key"), 0o644))
	if _, _, err := store.Load(ctx, "key"); err == nil {
		t.Fatal("group/world-readable draft was accepted")
	}
	if cleared, err := store.ClearIfRevision(ctx, "key", snapshot.DraftRevision()); cleared || err == nil {
		t.Fatal("unsafe file was blindly cleared")
	}
}

func TestDraftStoreRefusesReplacedDirectory(t *testing.T) {
	store, root := newFileStore(t)
	ctx := t.Context()
	snapshot := newEditor(t, nil).Snapshot()
	mustErr(t, store.Put(ctx, "key", snapshot))
	mustErr(t, os.Rename(root, root+"-original"))
	other, err := behavior.NewFileDraftStore(root)
	mustErr(t, err)
	mustErr(t, other.Put(ctx, "key", snapshot))
	if _, ok, err := store.Load(ctx, "key"); err == nil || ok {
		t.Error("read from a different directory")
	}
	if err := store.Put(ctx, "other", snapshot); err == nil {
		t.Error("wrote to a different directory")
	}
	if ok, err := store.ClearIfRevision(ctx, "key", snapshot.DraftRevision()); err == nil || ok {
		t.Error("cleared a replacement draft")
	}
	if _, ok, err := other.Load(ctx, "key"); err != nil || !ok {
		t.Fatal("replacement draft lost")
	}
}
