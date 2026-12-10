package jobs

import (
	"context"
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
}
