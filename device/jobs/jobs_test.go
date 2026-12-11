package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestRequestValidation(t *testing.T) {
	for _, name := range []Name{"sync", "upload-2", "a" + Name(strings.Repeat("_", 63))} {
		if err := name.Validate(); err != nil {
			t.Errorf("rejected valid name %q: %v", name, err)
		}
	}
	for _, name := range []Name{"", "a b", "0a", "Sync", "sync/path", "α", "s" + Name(strings.Repeat("a", 64))} {
		if name.Validate() == nil {
			t.Errorf("accepted invalid name %q", name)
		}
	}
	for _, test := range []struct {
		operation Operation
		spec      *Spec
		valid     bool
	}{
		{Cancel, nil, true},
		{Status, nil, true},
		{"remove", nil, false},
		{Cancel, &Spec{}, false},
		{Status, &Spec{}, false},
		{Schedule, nil, false},
		{Schedule, &Spec{Kind: OneShot}, true},
		{Schedule, &Spec{Kind: OneShot, DelayMinutes: MaxDelayMinutes, Network: NetworkConnected}, true},
		{Schedule, &Spec{Kind: OneShot, DelayMinutes: -1}, false},
		{Schedule, &Spec{Kind: OneShot, DelayMinutes: MaxDelayMinutes + 1}, false},
		{Schedule, &Spec{Kind: OneShot, IntervalMinutes: 15}, false},
		{Schedule, &Spec{Kind: Periodic, IntervalMinutes: MinIntervalMinutes, Network: NetworkUnmetered, RequiresCharging: true}, true},
		{Schedule, &Spec{Kind: Periodic, IntervalMinutes: MaxIntervalMinutes}, true},
		{Schedule, &Spec{Kind: Periodic, IntervalMinutes: MinIntervalMinutes - 1}, false},
		{Schedule, &Spec{Kind: Periodic, IntervalMinutes: MaxIntervalMinutes + 1}, false},
		{Schedule, &Spec{Kind: Periodic, IntervalMinutes: 15, DelayMinutes: 1}, false},
		{Schedule, &Spec{Kind: "other"}, false},
		{Schedule, &Spec{Kind: OneShot, Network: "cellular"}, false},
	} {
		request := Request{Name: "sync", Operation: test.operation, Spec: test.spec}
		if err := request.Validate(); (err == nil) != test.valid {
			t.Errorf("validate %s %+v: %v", test.operation, test.spec, err)
		}
	}
}

func TestProgressValidation(t *testing.T) {
	valid := []Progress{
		{Completed: 0, Total: 0},
		{Completed: 5, Total: 0, Label: "Indeterminate"},
		{Completed: 0, Total: 10},
		{Completed: 10, Total: 10, Label: strings.Repeat("a", MaxProgressLabelBytes)},
		{Completed: 3, Total: 8, Label: "Uploading café"},
	}
	for _, progress := range valid {
		if err := progress.Validate(); err != nil {
			t.Errorf("rejected valid progress %+v: %v", progress, err)
		}
	}
	invalid := []Progress{
		{Completed: -1, Total: 10},
		{Completed: 0, Total: -1},
		{Completed: 11, Total: 10},
		{Completed: 1, Total: 2, Label: strings.Repeat("a", MaxProgressLabelBytes+1)},
		{Completed: 1, Total: 2, Label: "line1\nline2"},
		{Completed: 1, Total: 2, Label: "tab\there"},
		{Completed: 1, Total: 2, Label: "nul\x00byte"},
		{Completed: 1, Total: 2, Label: "bad\xffutf8"},
	}
	for _, progress := range invalid {
		if progress.Validate() == nil {
			t.Errorf("accepted invalid progress %+v", progress)
		}
	}
}

func TestStateValidationAndAccept(t *testing.T) {
	// Legacy renderer states that populate only Name and Scheduled stay valid.
	legacyScheduled := State{Name: "sync", Scheduled: true}
	legacyUnscheduled := State{Name: "sync", Scheduled: false}
	if err := legacyScheduled.Validate(); err != nil {
		t.Fatalf("legacy scheduled rejected: %v", err)
	}
	if err := legacyUnscheduled.Validate(); err != nil {
		t.Fatalf("legacy unscheduled rejected: %v", err)
	}
	encoded, err := json.Marshal(legacyUnscheduled)
	if err != nil || string(encoded) != `{"name":"sync","scheduled":false}` {
		t.Fatalf("unexpected legacy JSON: %s (%v)", encoded, err)
	}

	validStates := []State{
		{Name: "sync", Scheduled: false, Phase: PhaseIdle},
		{Name: "sync", Scheduled: true, Phase: PhaseScheduled, Persisted: true},
		{Name: "sync", Scheduled: true, Phase: PhaseRunning, Progress: &Progress{Completed: 2, Total: 5, Label: "Syncing"}, LastRunAtMillis: 1700000000000, AttemptCount: 3, Persisted: true},
		{Name: "sync", Scheduled: false, Phase: PhaseSucceeded, Progress: &Progress{Completed: 5, Total: 5, Label: "Done"}, LastRunAtMillis: 1700000005000, AttemptCount: 3},
		{Name: "sync", Scheduled: true, Phase: PhaseSucceeded, LastRunAtMillis: 1700000005000, AttemptCount: 1, Persisted: true},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: ErrorCodeNetworkUnavailable, LastRunAtMillis: 1700000005000, AttemptCount: 2},
		{Name: "sync", Scheduled: true, Phase: PhaseFailed, LastErrorCode: ErrorCodeTimeout, LastRunAtMillis: 1700000005000, AttemptCount: 2, Persisted: true},
		{Name: "sync", Scheduled: false, Phase: PhaseCancelled, AttemptCount: 1},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "a" + strings.Repeat("b", MaxErrorCodeBytes-1)},
	}
	for _, state := range validStates {
		if err := state.Validate(); err != nil {
			t.Errorf("rejected valid state %+v: %v", state, err)
		}
	}

	invalidStates := []State{
		{Name: "BadName", Scheduled: false},
		{Name: "sync", Scheduled: false, Phase: "unknown"},
		{Name: "sync", Scheduled: false, Phase: PhaseScheduled},
		{Name: "sync", Scheduled: true, Phase: PhaseIdle},
		{Name: "sync", Scheduled: true, Phase: PhaseCancelled},
		{Name: "sync", Scheduled: false, Phase: PhaseIdle, Persisted: true, AttemptCount: 1},
		{Name: "sync", Scheduled: false, Phase: PhaseSucceeded, Persisted: true, AttemptCount: 1},
		{Name: "sync", Scheduled: false, LastRunAtMillis: -1},
		{Name: "sync", Scheduled: false, AttemptCount: -1},
		{Name: "sync", Scheduled: false, Progress: &Progress{Completed: 5, Total: 4}},
		{Name: "sync", Scheduled: false, Progress: &Progress{Completed: 0, Total: 0, Label: "bad\rlabel"}},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "java.io.IOException"},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "/var/tmp/secret.db"},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "C:\\temp\\job.log"},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "Failed"},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "has space"},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "1bad"},
		{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "a" + strings.Repeat("b", MaxErrorCodeBytes)},
	}
	for _, state := range invalidStates {
		if state.Validate() == nil {
			t.Errorf("accepted invalid state %+v", state)
		}
	}

	scheduleReq := Request{Operation: Schedule, Name: "sync", Spec: &Spec{Kind: OneShot}}
	if err := scheduleReq.Accept(legacyScheduled); err != nil {
		t.Fatalf("schedule rejected legacy state: %v", err)
	}
	if err := scheduleReq.Accept(State{Name: "sync", Scheduled: true, Phase: PhaseScheduled, Persisted: true}); err != nil {
		t.Fatalf("schedule rejected persisted scheduled state: %v", err)
	}
	if scheduleReq.Accept(State{Name: "sync", Scheduled: true, Phase: PhaseFailed, LastErrorCode: ErrorCodeFailed}) == nil {
		t.Fatal("schedule accepted failed phase")
	}

	cancelReq := Request{Operation: Cancel, Name: "sync"}
	if err := cancelReq.Accept(legacyUnscheduled); err != nil {
		t.Fatalf("cancel rejected legacy state: %v", err)
	}
	if err := cancelReq.Accept(State{Name: "sync", Scheduled: false, Phase: PhaseCancelled}); err != nil {
		t.Fatalf("cancel rejected cancelled phase: %v", err)
	}
	if cancelReq.Accept(State{Name: "sync", Scheduled: false, Phase: PhaseSucceeded}) == nil {
		t.Fatal("cancel accepted succeeded phase")
	}

	statusReq := Request{Operation: Status, Name: "sync"}
	if err := statusReq.Accept(State{Name: "sync", Scheduled: false, Phase: PhaseSucceeded, Progress: &Progress{Completed: 4, Total: 4, Label: "Finished"}, AttemptCount: 2, LastRunAtMillis: 12345}); err != nil {
		t.Fatalf("status rejected completed one-shot state: %v", err)
	}
	if statusReq.Accept(State{Name: "sync", Scheduled: false, Phase: PhaseFailed, LastErrorCode: "stack\ntrace"}) == nil {
		t.Fatal("status accepted unsafe error code")
	}
}

type recordingSink struct {
	updates []Progress
	reject  bool
}

func (sink *recordingSink) OnProgress(completed, total int64, label string) bool {
	if sink.reject {
		return false
	}
	sink.updates = append(sink.updates, Progress{Completed: completed, Total: total, Label: label})
	return true
}

func TestRunnerProgressAndErrorCodes(t *testing.T) {
	runner, err := NewRunner(map[Name]func(context.Context) error{
		"sync": func(ctx context.Context) error {
			if err := UpdateProgress(ctx, Progress{Completed: 1, Total: 3, Label: "Fetching"}); err != nil {
				return err
			}
			if err := UpdateProgress(ctx, Progress{Completed: 4, Total: 3}); err == nil {
				t.Error("accepted out-of-bounds progress update")
			}
			return UpdateProgress(ctx, Progress{Completed: 3, Total: 3, Label: "Done"})
		},
		"coded": func(ctx context.Context) error {
			return WithErrorCode(ErrorCodeNetworkUnavailable, errors.New("dial tcp 10.0.0.1:443: i/o timeout"))
		},
		"raw": func(ctx context.Context) error {
			return WithErrorCode("/etc/passwd", errors.New("raw internal path"))
		},
		"slow": func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	sink := &recordingSink{}
	run, err := runner.Prepare("sync", 5000)
	if err != nil {
		t.Fatal(err)
	}
	run.SetProgressSink(sink)
	if err := run.Execute(); err != nil {
		t.Fatalf("sync execute failed: %v", err)
	}
	if run.LastErrorCode() != "" {
		t.Fatalf("successful run recorded error code %q", run.LastErrorCode())
	}
	if len(sink.updates) != 2 || sink.updates[0] != (Progress{Completed: 1, Total: 3, Label: "Fetching"}) || sink.updates[1] != (Progress{Completed: 3, Total: 3, Label: "Done"}) {
		t.Fatalf("unexpected progress updates: %+v", sink.updates)
	}

	rejectedRun, err := runner.Prepare("sync", 5000)
	if err != nil {
		t.Fatal(err)
	}
	sink.reject = true
	rejectedRun.SetProgressSink(sink)
	if err := rejectedRun.Execute(); err == nil || rejectedRun.LastErrorCode() != ErrorCodeFailed {
		t.Fatalf("rejected host write returned err=%v code=%q", err, rejectedRun.LastErrorCode())
	}

	codedRun, err := runner.Prepare("coded", 5000)
	if err != nil {
		t.Fatal(err)
	}
	if codedRun.Execute() == nil || codedRun.LastErrorCode() != ErrorCodeNetworkUnavailable {
		t.Fatalf("expected %q, got %q", ErrorCodeNetworkUnavailable, codedRun.LastErrorCode())
	}

	rawRun, err := runner.Prepare("raw", 5000)
	if err != nil {
		t.Fatal(err)
	}
	if rawRun.Execute() == nil || rawRun.LastErrorCode() != ErrorCodeFailed {
		t.Fatalf("unsafe error code was not normalized to failed: %q", rawRun.LastErrorCode())
	}

	slowRun, err := runner.Prepare("slow", 20)
	if err != nil {
		t.Fatal(err)
	}
	if err := slowRun.Execute(); !errors.Is(err, context.DeadlineExceeded) || slowRun.LastErrorCode() != ErrorCodeTimeout {
		t.Fatalf("timeout returned err=%v code=%q", err, slowRun.LastErrorCode())
	}
}

func TestRunnerCancellationBelongsToOneExecution(t *testing.T) {
	calls := 0
	uploadStarted := make(chan struct{})
	handlers := map[Name]func(context.Context) error{
		"sync": func(ctx context.Context) error {
			calls++
			when, _ := ctx.Deadline()
			remaining := time.Until(when)
			if remaining <= 0 || remaining > MaxRunDuration {
				t.Errorf("unexpected run budget %s", remaining)
			}
			return nil
		},
		"upload": func(ctx context.Context) error {
			close(uploadStarted)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	runner, err := NewRunner(handlers)
	if err != nil {
		t.Fatal(err)
	}
	delete(handlers, "sync")
	prepare := func(name Name, timeoutMillis int64) *Run {
		t.Helper()
		run, err := runner.Prepare(name, timeoutMillis)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(run.Cancel)
		return run
	}
	if _, err := runner.Prepare("missing", 1000); err == nil {
		t.Fatal("undeclared handler prepared")
	}

	old := prepare("sync", 1000)
	next := prepare("sync", math.MaxInt64)
	other := prepare("upload", 5000)
	finished := make(chan error, 1)
	go func() { finished <- other.Execute() }()
	<-uploadStarted
	old.Cancel()
	if err := old.Execute(); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel before execution returned %v", err)
	}
	if err := next.Execute(); err != nil || calls != 1 {
		t.Fatalf("replacement returned %v after %d calls", err, calls)
	}
	if err := next.Execute(); err == nil {
		t.Fatal("executed the same run twice")
	}
	other.Cancel()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("independent cancellation returned %v", err)
	}
	if other.LastErrorCode() != ErrorCodeCancelled {
		t.Fatalf("cancelled run recorded %q", other.LastErrorCode())
	}
}
