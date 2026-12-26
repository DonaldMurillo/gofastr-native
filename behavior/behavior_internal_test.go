package behavior

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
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

func TestPresentationValidatesBeforeConsuming(t *testing.T) {
	spec := PresentationSpec{Choices: []Choice{{ID: "apply"}, {ID: "cancel", Cancel: true}, {ID: "disabled", Disabled: true}}, Selection: &Selection{
		Options: []Option{{ID: "first"}, {ID: "second"}, {ID: "disabled", Disabled: true}}, Multiple: true, Min: 1, Max: 2}}
	presentation, err := NewPresentation("instance", spec)
	mustErr(t, err)
	for _, input := range []struct {
		instance, choice string
		selected         []string
	}{
		{"foreign", "apply", []string{"first"}}, {"instance", "forged", nil}, {"instance", "disabled", nil},
		{"instance", "", nil}, {"instance", "apply", nil}, {"instance", "apply", []string{"forged"}},
		{"instance", "apply", []string{"first", "first"}}, {"instance", "apply", []string{"disabled"}},
	} {
		if _, err := presentation.Resolve(input.instance, input.choice, input.selected); err == nil {
			t.Fatalf("accepted invalid result: %+v", input)
		}
	}
	outcome, err := presentation.Resolve("instance", "apply", []string{"second", "first"})
	mustErrIf(t, err != nil || outcome.Cancelled || !slices.Equal(outcome.Selected, []string{"first", "second"}), "result: %+v, %v", outcome, err)
	if _, err := presentation.Resolve("instance", "apply", []string{"first"}); err == nil {
		t.Fatal("accepted a second result")
	}
}

func TestPresentationCancellationAndIsolation(t *testing.T) {
	for _, choice := range []string{"", "cancel"} {
		spec := PresentationSpec{Dismissible: true, Choices: []Choice{{ID: "apply"}, {ID: "cancel", Cancel: true}}, Selection: &Selection{Options: []Option{{ID: "one"}}, Min: 1}}
		presentation, err := NewPresentation("instance", spec)
		mustErr(t, err)
		spec.Choices[1].Cancel = false
		spec.Selection.Min = 0
		outcome, err := presentation.Resolve("instance", choice, []string{"untrusted"})
		mustErrIf(t, err != nil || !outcome.Cancelled || len(outcome.Selected) != 0, "cancel: %+v, %v", outcome, err)
	}
	presentation, err := NewPresentation("instance", PresentationSpec{Choices: []Choice{{ID: "ok"}}})
	mustErr(t, err)
	var admitted atomic.Int32
	var workers sync.WaitGroup
	for index := 0; index < 16; index++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if _, err := presentation.Resolve("instance", "ok", nil); err == nil {
				admitted.Add(1)
			}
		}()
	}
	workers.Wait()
	if admitted.Load() != 1 {
		t.Fatalf("admitted %d responses", admitted.Load())
	}
}

func TestTaskReplacementAndReadCancellation(t *testing.T) {
	var task Task
	mustErrIf(t, task.Snapshot().State != TaskIdle, "zero task is not idle")
	first, admitted := task.Begin(TaskRead)
	mustErrIf(t, !admitted || first != 1, "first read not admitted")
	second, admitted := task.Begin(TaskRead)
	mustErrIf(t, !admitted || second != 2 || task.Complete(first, TaskSucceeded, "obsolete"), "stale read applied")
	mustErrIf(t, task.Complete(second, TaskUnknown, "") || !task.Cancel(second) || task.Complete(second, TaskSucceeded, ""), "invalid read settlement")
	mustErrIf(t, !task.Snapshot().CanRetry, "cancelled read is not explicitly retryable")
	third, _ := task.Begin(TaskRead)
	mustErrIf(t, !task.Complete(third, TaskFailed, "offline") || !task.Snapshot().CanRetry, "read error did not expose retry")
	last, _ := task.Begin(TaskRead)
	mustErrIf(t, !task.Complete(last, TaskSucceeded, "") || task.Snapshot().CanRetry, "successful read should not auto retry")
}

func TestTaskUnknownMutationCannotReplay(t *testing.T) {
	var task Task
	token, admitted := task.Begin(TaskMutation)
	mustErrIf(t, !admitted || task.Cancel(token), "mutation is cancellable")
	if _, admitted := task.Begin(TaskRead); admitted {
		t.Fatal("read replaced an active mutation")
	}
	mustErrIf(t, !task.Complete(token, TaskUnknown, "inspect data"), "unknown mutation not retained")
	for _, kind := range []TaskKind{TaskRead, TaskMutation, "invalid"} {
		if _, admitted := task.Begin(kind); admitted {
			t.Fatal("unknown mutation automatically retried")
		}
	}
	mustErrIf(t, task.Snapshot().CanRetry, "unknown outcome exposes blind retry")
}
