package jobs

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"time"
)

// MaxRunDuration bounds the context of one execution.
const MaxRunDuration = 25 * time.Second

type progressContextKey struct{}

type progressReporter func(Progress) error

// ProgressSink receives validated progress updates from a running job.
// Native hosts return true after saving the update.
type ProgressSink interface {
	OnProgress(completed, total int64, label string) bool
}

// UpdateProgress validates progress and forwards it to the active job run's
// progress sink when ctx belongs to a prepared Run. It returns an error if the
// host cannot save the update.
func UpdateProgress(ctx context.Context, progress Progress) error {
	if err := progress.Validate(); err != nil {
		return err
	}
	if ctx == nil {
		return nil
	}
	if report, ok := ctx.Value(progressContextKey{}).(progressReporter); ok && report != nil {
		return report(progress)
	}
	return nil
}

// CodedError attaches a fixed, validated error code token to a handler error.
type CodedError struct {
	Code string
	Err  error
}

func (e *CodedError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *CodedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// WithErrorCode wraps err with a validated lowercase error token. Invalid codes
// fall back to ErrorCodeFailed so raw messages, stack traces, or paths are never
// persisted.
func WithErrorCode(code string, err error) error {
	if !ValidErrorCode(code) {
		code = ErrorCodeFailed
	}
	if err == nil {
		err = errors.New(code)
	}
	return &CodedError{Code: code, Err: err}
}

// ErrorCode maps an execution error to a safe fixed token.
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorCodeTimeout
	}
	if errors.Is(err, context.Canceled) {
		return ErrorCodeCancelled
	}
	var coded *CodedError
	if errors.As(err, &coded) && ValidErrorCode(coded.Code) {
		return coded.Code
	}
	return ErrorCodeFailed
}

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
	run := &Run{cancel: cancel, handler: handler}
	run.ctx = context.WithValue(ctx, progressContextKey{}, progressReporter(run.reportProgress))
	return run, nil
}

// Run is one cancellable execution. A stopped run's handle cannot cancel a
// replacement.
type Run struct {
	ctx     context.Context
	cancel  context.CancelFunc
	handler func(context.Context) error
	started atomic.Bool
	mu      sync.Mutex
	sink    ProgressSink
	lastErr string
}

// SetProgressSink attaches a host callback that receives validated progress
// updates reported via UpdateProgress during Execute.
func (run *Run) SetProgressSink(sink ProgressSink) {
	if run == nil {
		return
	}
	run.mu.Lock()
	run.sink = sink
	run.mu.Unlock()
}

// LastErrorCode returns the safe fixed error token from Execute, or an empty
// string if Execute has not failed.
func (run *Run) LastErrorCode() string {
	if run == nil {
		return ""
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.lastErr
}

func (run *Run) reportProgress(progress Progress) error {
	if err := progress.Validate(); err != nil {
		return err
	}
	if err := run.ctx.Err(); err != nil {
		return err
	}
	run.mu.Lock()
	sink := run.sink
	run.mu.Unlock()
	if sink != nil && !sink.OnProgress(progress.Completed, progress.Total, progress.Label) {
		if err := run.ctx.Err(); err != nil {
			return err
		}
		return errors.New("jobs: host could not save progress")
	}
	return nil
}

func (run *Run) setLastError(err error) {
	code := ErrorCode(err)
	run.mu.Lock()
	run.lastErr = code
	run.mu.Unlock()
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
		run.setLastError(err)
		return err
	}
	if err := run.handler(run.ctx); err != nil {
		run.setLastError(err)
		return err
	}
	if err := run.ctx.Err(); err != nil {
		run.setLastError(err)
		return err
	}
	return nil
}

// Cancel ends this execution's context. It is safe before or during Execute.
func (run *Run) Cancel() {
	if run != nil && run.cancel != nil {
		run.cancel()
	}
}
