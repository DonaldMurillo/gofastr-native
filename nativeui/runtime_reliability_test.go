package nativeui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type reliabilityStore struct {
	behavior.DraftStore
	failPut, afterPut, failClear, conflictClear bool
}

func (s *reliabilityStore) Put(ctx context.Context, key string, snapshot behavior.Snapshot) error {
	if s.failPut && !s.afterPut {
		return errors.New("checkpoint unavailable")
	}
	if err := s.DraftStore.Put(ctx, key, snapshot); err != nil {
		return err
	}
	if s.failPut {
		return errors.New("checkpoint acknowledgement lost")
	}
	return nil
}

func (s *reliabilityStore) ClearIfRevision(ctx context.Context, key string, revision behavior.DraftRevision) (bool, error) {
	if s.failClear {
		return false, errors.New("cleanup unavailable")
	}
	if s.conflictClear {
		return false, nil
	}
	return s.DraftStore.ClearIfRevision(ctx, key, revision)
}

type reliabilityApp struct {
	app             *nativeui.App
	mu              sync.Mutex
	title           string
	writes, effects atomic.Int32
	save            func(context.Context, nativeui.Request) (nativeui.Result, error)
}

func newReliabilityApp(t *testing.T) *reliabilityApp {
	t.Helper()
	f := &reliabilityApp{title: "saved"}
	screen := func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		key := "draft"
		if req.Route == "/created" {
			key = "saved-draft"
		}
		return nativeui.Screen{Title: "Editor", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: f.title}}, Draft: &nativeui.Draft{Key: key}}, Actions: []nativeui.Action{{ID: "save", Label: "Save", Commit: true}, {ID: "effect", Label: "Effect"}}}, nil
	}
	actions := map[string]nativeui.Handle{
		"save": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
			f.writes.Add(1)
			f.mu.Lock()
			f.title = req.Values["title"]
			f.mu.Unlock()
			if f.save != nil {
				return f.save(ctx, req)
			}
			return nativeui.Result{Saved: &nativeui.SavedState{Route: "/editor", Values: req.Values}, ClearDraft: true, Navigation: &nativeui.Navigation{Kind: "pop"}, Haptic: "success"}, nil
		},
		"effect": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			f.effects.Add(1)
			return nativeui.Result{Haptic: "success"}, nil
		},
	}
	app, err := nativeui.New("/editor", nativeui.Route{Path: "/editor", Screen: screen, Actions: actions}, nativeui.Route{Path: "/created", Screen: screen, Actions: actions})
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	return f
}

func reliabilityCommand(t *testing.T, rt *nativeui.Runtime, cmd nativeui.Command) nativeui.Reply {
	t.Helper()
	cmd.Version = nativeui.ProtocolVersion
	encoded, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	response, err := rt.CommandJSON(context.Background(), string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(response), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func reliabilityOpen(t *testing.T, app *nativeui.App, store behavior.DraftStore) (*nativeui.Runtime, nativeui.Command, nativeui.Reply) {
	t.Helper()
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store})
	if err != nil {
		t.Fatal(err)
	}
	hello := reliabilityCommand(t, rt, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityHaptics: nativeui.SupportAvailable}}})
	opened := reliabilityCommand(t, rt, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/editor"})
	if hello.Error != nil || opened.Error != nil || opened.Editor == nil {
		t.Fatalf("open: hello=%+v opened=%+v", hello, opened)
	}
	return rt, nativeui.Command{Connection: hello.Connection, Instance: opened.Instance, Revision: 1, RequestID: "save", Action: "save", Values: map[string]string{"title": "submitted"}}, opened
}

func reliabilityDisk(t *testing.T) *reliabilityStore {
	t.Helper()
	store, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &reliabilityStore{DraftStore: store}
}

func TestRuntimeWireRestartBlocksInterruptedAndUnknownSaves(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprintf("unknown=%t", unknown), func(t *testing.T) {
			f, store := newReliabilityApp(t), reliabilityDisk(t)
			if unknown {
				f.save = func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, errors.New("response lost after write")
				}
			}
			rt, cmd, _ := reliabilityOpen(t, f.app, store)
			cmd.Kind = "action"
			if action := reliabilityCommand(t, rt, cmd); unknown && (action.Error == nil || action.Error.Code != "unknown") {
				t.Fatalf("write did not report uncertainty: %+v", action)
			}
			cmd.Kind, cmd.Revision, cmd.Values["title"] = "checkpoint", 2, "newest typing"
			if r := reliabilityCommand(t, rt, cmd); r.Error != nil || !r.Editor.DraftStored {
				t.Fatalf("pending checkpoint: %+v", r)
			}
			if unknown {
				cmd.Kind = "complete"
				reliabilityCommand(t, rt, cmd)
			}
			restarted, recCmd, rec := reliabilityOpen(t, f.app, store)
			if !rec.Editor.Restored || !rec.Editor.Unknown || rec.Editor.CanLeave || rec.Editor.Values["title"] != "newest typing" || rec.Editor.Baseline["title"] != "submitted" || rec.Response != nil {
				t.Fatalf("restart lost uncertainty/current repository baseline: %+v", rec)
			}
			for _, choice := range []string{"", "keep", "discard"} {
				recCmd.Kind, recCmd.Choice, recCmd.Values["title"] = "leave", choice, "newest typing"
				if r := reliabilityCommand(t, restarted, recCmd); r.Editor == nil || r.Editor.CanLeave || !r.Editor.Unknown {
					t.Fatalf("unknown save escaped through leave %q: %+v", choice, r)
				}
			}
			recCmd.Kind, recCmd.RequestID = "action", "new-save"
			if r := reliabilityCommand(t, restarted, recCmd); r.Error == nil || f.writes.Load() != 1 || f.effects.Load() != 0 {
				t.Fatalf("restart replayed a write/effect: %+v writes=%d", r, f.writes.Load())
			}
			cmd.Kind = "complete"
			if r := reliabilityCommand(t, restarted, cmd); r.Error == nil || r.Response != nil {
				t.Fatalf("old completion crossed process identity: %+v", r)
			}
		})
	}
}

func TestRuntimeWireFailedCheckpointPreventsAction(t *testing.T) {
	for _, afterPut := range []bool{false, true} {
		for _, action := range []string{"save", "effect"} {
			t.Run(fmt.Sprintf("afterPut=%t/action=%s", afterPut, action), func(t *testing.T) {
				f, store := newReliabilityApp(t), reliabilityDisk(t)
				rt, cmd, _ := reliabilityOpen(t, f.app, store)
				store.failPut, store.afterPut = true, afterPut
				cmd.Kind, cmd.Action = "action", action
				if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "draft" || f.writes.Load() != 0 || f.effects.Load() != 0 || r.Response != nil || r.Editor == nil || r.Editor.DraftStored || r.Editor.Values["title"] != "submitted" {
					t.Fatalf("checkpoint failure dispatched action: %+v writes=%d effects=%d", r, f.writes.Load(), f.effects.Load())
				}
				store.failPut = false
				if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
					t.Fatalf("known unexecuted action could not retry: %+v", r)
				}
			})
		}
	}
}

func TestRuntimeWireFailedCheckpointAndDiscardBlockLeave(t *testing.T) {
	for _, choice := range []string{"keep", "discard"} {
		t.Run(choice, func(t *testing.T) {
			f, store := newReliabilityApp(t), reliabilityDisk(t)
			rt, cmd, _ := reliabilityOpen(t, f.app, store)
			cmd.Kind = "checkpoint"
			if r := reliabilityCommand(t, rt, cmd); r.Error != nil || !r.Editor.DraftStored {
				t.Fatalf("initial checkpoint: %+v", r)
			}
			store.failPut, store.failClear = choice == "keep", choice == "discard"
			cmd.Kind, cmd.Choice, cmd.Revision, cmd.Values["title"] = "leave", choice, 2, "newest typing"
			if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "draft" || r.Editor == nil || r.Editor.CanLeave || !r.Editor.Dirty || r.Editor.Values["title"] != "newest typing" {
				t.Fatalf("failed leave lost current buffer or allowed leaving: %+v", r)
			}
			store.failPut, store.failClear = false, false
			if r := reliabilityCommand(t, rt, cmd); r.Error != nil || !r.Editor.CanLeave {
				t.Fatalf("leave did not recover after storage repair: %+v", r)
			}
		})
	}
}

func TestRuntimeWireFailedCompletionCleanupDoesNotRestoreCleanData(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	cmd.Kind = "action"
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	store.failClear = true
	cmd.Kind = "complete"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "draft" || r.Editor == nil || r.Editor.CanLeave || r.Editor.CanNavigate || r.Response == nil || r.Response.Navigation != nil || r.Response.ClearDraft {
		t.Fatalf("failed cleanup authorized leaving: %+v", r)
	}
	f.mu.Lock()
	f.title = "authoritative later edit"
	f.mu.Unlock()
	if _, _, reopened := reliabilityOpen(t, f.app, store); reopened.Editor.Restored || reopened.Editor.Unknown || reopened.Editor.Values["title"] != "authoritative later edit" {
		t.Fatalf("clean cleanup residue replaced fresh repository data: %+v", reopened)
	}
}

func TestRuntimeWireFailedPutAcknowledgementCanDiscardWithoutRevivingPendingSave(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	store.failPut, store.afterPut = true, true
	cmd.Kind = "action"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || f.writes.Load() != 0 {
		t.Fatalf("failed checkpoint launched mutation: %+v", r)
	}
	store.failPut = false
	cmd.Kind, cmd.Choice = "leave", "discard"
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil || !r.Editor.CanLeave {
		t.Fatalf("unexecuted checkpoint could not discard: %+v", r)
	}
	if _, _, rec := reliabilityOpen(t, f.app, store); rec.Editor.Restored || rec.Editor.Unknown || rec.Editor.Values["title"] != "saved" {
		t.Fatalf("discard resurrected an unexecuted pending save: %+v", rec)
	}
}

func TestRuntimeWireConditionalCleanupConflictBlocksDiscard(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	cmd.Kind = "checkpoint"
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	store.conflictClear = true
	cmd.Kind, cmd.Choice = "leave", "discard"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "draft" || r.Editor.CanLeave || r.Editor.Values["title"] != "submitted" {
		t.Fatalf("conditional cleanup conflict was treated as success: %+v", r)
	}
	if stored, exists, err := store.Load(context.Background(), "draft"); err != nil || !exists || stored.Current["title"] != "submitted" {
		t.Fatalf("conflicting cleanup erased persisted text: %+v %t %v", stored, exists, err)
	}
}

func TestRuntimeWireFailedCompletionCheckpointBlocksEffectsAndRetry(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	f.save = func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/editor", Values: req.Values}, Navigation: &nativeui.Navigation{Kind: "push", Route: "/created"}, Haptic: "success"}, nil
	}
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	cmd.Kind = "action"
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	store.failPut = true
	cmd.Kind = "complete"
	if r := reliabilityCommand(t, rt, cmd); !r.Committed || r.Error == nil || r.Error.Code != "draft" || r.Editor.CanLeave || r.Editor.CanNavigate || r.Response.Screen != nil || r.Response.Navigation != nil || r.Response.Haptic != "" || len(r.EffectIDs) != 0 {
		t.Fatalf("failed completion checkpoint emitted effects: %+v", r)
	}
	if _, _, rec := reliabilityOpen(t, f.app, store); !rec.Editor.Unknown || rec.Editor.CanLeave {
		t.Fatalf("restart forgot interrupted completion: %+v", rec)
	}
	store.failPut = false
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil || !r.Editor.CanLeave || r.Response.Navigation == nil || f.writes.Load() != 1 {
		t.Fatalf("retrying completion replayed mutation or failed cleanup: %+v writes=%d", r, f.writes.Load())
	}
}

func TestRuntimeWireActiveSaveCannotSettleIntoNewDraftOwner(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	started, release := make(chan struct{}), make(chan struct{})
	f.save = func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		close(started)
		<-release
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/editor", Values: req.Values}, Navigation: &nativeui.Navigation{Kind: "pop"}, Haptic: "success"}, nil
	}
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	cmd.Kind, cmd.Version = "action", nativeui.ProtocolVersion
	encoded, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := rt.CommandJSON(context.Background(), string(encoded)); done <- err }()
	<-started
	newOwner := reliabilityCommand(t, rt, nativeui.Command{Kind: "open", Connection: cmd.Connection, Route: "/editor"})
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if newOwner.Error != nil || !newOwner.Editor.Unknown || newOwner.Editor.CanLeave {
		t.Fatalf("active write was not durably restored as unknown: %+v", newOwner)
	}
	cmd.Kind = "complete"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "superseded" || r.Response != nil {
		t.Fatalf("active save settled over newer owner: %+v", r)
	}
	if _, _, restarted := reliabilityOpen(t, f.app, store); !restarted.Editor.Unknown || f.writes.Load() != 1 {
		t.Fatalf("active save lost durable uncertainty: %+v writes=%d", restarted, f.writes.Load())
	}
}

func TestRuntimeWireSupersededCompletionCannotClearNewerDraftOrEmitEffects(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	cmd.Kind = "action"
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	newOwner := reliabilityCommand(t, rt, nativeui.Command{Kind: "open", Connection: cmd.Connection, Route: "/editor"})
	if r := reliabilityCommand(t, rt, nativeui.Command{Kind: "checkpoint", Connection: cmd.Connection, Instance: newOwner.Instance, Revision: 1, Values: map[string]string{"title": "new owner's text"}}); r.Error != nil {
		t.Fatal(r.Error)
	}
	cmd.Kind = "complete"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "superseded" || r.Response != nil || len(r.EffectIDs) != 0 {
		t.Fatalf("superseded completion emitted stale effects: %+v", r)
	}
	if stored, exists, err := store.Load(context.Background(), "draft"); err != nil || !exists || stored.Current["title"] != "new owner's text" || stored.Outcome != behavior.SaveUnknown {
		t.Fatalf("stale completion changed new owner: %+v exists=%t err=%v", stored, exists, err)
	}
}

func TestRuntimeWireDraftKeyMigrationCheckpointsBeforeCleanup(t *testing.T) {
	for _, failure := range []string{"put", "clear"} {
		t.Run(failure, func(t *testing.T) {
			f, store := newReliabilityApp(t), reliabilityDisk(t)
			f.save = func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Saved: &nativeui.SavedState{Route: "/created", DraftKey: "saved-draft", Values: req.Values}, Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
			}
			rt, cmd, _ := reliabilityOpen(t, f.app, store)
			cmd.Kind = "action"
			if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			cmd.Kind, cmd.Revision, cmd.Values["title"] = "checkpoint", 2, "newer create text"
			if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			store.failPut, store.failClear = failure == "put", failure == "clear"
			cmd.Kind = "complete"
			if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "draft" || r.Editor.CanLeave || r.Editor.Values["title"] != "newer create text" || r.Response.Navigation != nil {
				t.Fatalf("migration failure lost newer edits: %+v", r)
			}
			if old, exists, err := store.Load(context.Background(), "draft"); err != nil || !exists || !old.Pending || old.Current["title"] != "newer create text" {
				t.Fatalf("migration cleared recovery before replacement checkpoint: %+v %t %v", old, exists, err)
			}
			if failure == "clear" {
				if saved, exists, err := store.Load(context.Background(), "saved-draft"); err != nil || !exists || saved.Pending || saved.Current["title"] != "newer create text" || saved.Baseline["title"] != "submitted" {
					t.Fatalf("migration did not checkpoint canonical draft first: %+v %t %v", saved, exists, err)
				}
			}
			store.failPut, store.failClear = false, false
			if r := reliabilityCommand(t, rt, cmd); r.Error != nil || !r.Editor.Dirty || r.Response.Navigation != nil || f.writes.Load() != 1 {
				t.Fatalf("migration settlement did not recover without replay: %+v", r)
			}
			if _, exists, err := store.Load(context.Background(), "draft"); err != nil || exists {
				t.Fatalf("old semantic key was not cleared: %t %v", exists, err)
			}
			restarted, rCmd, _ := reliabilityOpen(t, f.app, store)
			if reopened := reliabilityCommand(t, restarted, nativeui.Command{Kind: "open", Connection: rCmd.Connection, Route: "/created"}); reopened.Error != nil || !reopened.Editor.Restored || reopened.Editor.Unknown || reopened.Editor.Values["title"] != "newer create text" || reopened.Editor.Baseline["title"] != "submitted" {
				t.Fatalf("canonical identity lost migrated newer text: %+v", reopened)
			}
		})
	}
}

func TestRuntimeWireNewCanonicalOwnerBlocksOldMigrationDiscard(t *testing.T) {
	f, store := newReliabilityApp(t), reliabilityDisk(t)
	f.save = func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/created", DraftKey: "saved-draft", Values: req.Values}}, nil
	}
	rt, cmd, _ := reliabilityOpen(t, f.app, store)
	cmd.Kind = "action"
	if r := reliabilityCommand(t, rt, cmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	store.failClear = true
	cmd.Kind = "complete"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "draft" {
		t.Fatalf("expected cleanup fault: %+v", r)
	}
	newOwner := reliabilityCommand(t, rt, nativeui.Command{Kind: "open", Connection: cmd.Connection, Route: "/created"})
	if newOwner.Error != nil {
		t.Fatal(newOwner.Error)
	}
	if r := reliabilityCommand(t, rt, nativeui.Command{Kind: "checkpoint", Connection: cmd.Connection, Instance: newOwner.Instance, Revision: 1, Values: map[string]string{"title": "new canonical owner"}}); r.Error != nil {
		t.Fatal(r.Error)
	}
	store.failClear = false
	cmd.Kind, cmd.Choice = "leave", "discard"
	if r := reliabilityCommand(t, rt, cmd); r.Error == nil || r.Error.Code != "superseded" {
		t.Fatalf("old migration owner could discard: %+v", r)
	}
	if _, exists, err := store.Load(context.Background(), "draft"); err != nil || !exists {
		t.Fatalf("superseded discard cleared old uncertainty: %t %v", exists, err)
	}
	if stored, exists, err := store.Load(context.Background(), "saved-draft"); err != nil || !exists || stored.Current["title"] != "new canonical owner" {
		t.Fatalf("superseded migration changed newer canonical draft: %+v %t %v", stored, exists, err)
	}
}
