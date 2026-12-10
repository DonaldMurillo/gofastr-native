package jobs

import (
	"context"
	"errors"
	"maps"
	"sync/atomic"
	"time"
)

// MaxRunDuration bounds the context of one execution.
const MaxRunDuration = 25 * time.Second

// Runner dispatches work for declared jobs. The native host prepares a separate
// cancellable Run for each execution.
type Runner struct {
	handlers map[Name]func(context.Context) error
}

// NewRunner copies the handlers. Each handler must stop promptly when its
// context ends. Different names may run concurrently.
func NewRunner(handlers map[Name]func(context.Context) error) (*Runner, error) {
	for name, handler := range handlers {
		if err := name.Validate(); err != nil {
			return nil, err
		}
		if handler == nil {
			return nil, errors.New("jobs: missing handler")
		}
	}
	return &Runner{handlers: maps.Clone(handlers)}, nil
}

// Prepare looks up the name and creates a run without invoking its handler.
// The host must execute or cancel the returned run.
func (runner *Runner) Prepare(name Name, timeoutMillis int64) (*Run, error) {
	if runner == nil {
		return nil, errors.New("jobs: no runner is registered")
	}
	handler := runner.handlers[name]
	if handler == nil {
		return nil, errors.New("jobs: no handler is registered for this name")
	}
	if timeoutMillis <= 0 || timeoutMillis > MaxRunDuration.Milliseconds() {
		timeoutMillis = MaxRunDuration.Milliseconds()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMillis)*time.Millisecond)
	return &Run{ctx: ctx, cancel: cancel, handler: handler}, nil
}

// Run is one cancellable execution. A stopped run's handle cannot cancel a
// replacement.
type Run struct {
	ctx     context.Context
	cancel  context.CancelFunc
	handler func(context.Context) error
	started atomic.Bool
}

// Execute calls the handler at most once. Cancellation before Execute skips
// the handler.
func (run *Run) Execute() error {
	if run == nil || run.ctx == nil {
		return errors.New("jobs: run was not prepared")
	}
	if run.started.Swap(true) {
		return errors.New("jobs: run already used")
	}
	defer run.cancel()
	if err := run.ctx.Err(); err != nil {
		return err
	}
	if err := run.handler(run.ctx); err != nil {
		return err
	}
	return run.ctx.Err()
}

// Cancel ends this execution's context. It is safe before or during Execute.
func (run *Run) Cancel() {
	if run != nil && run.cancel != nil {
		run.cancel()
	}
}
