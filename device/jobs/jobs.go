// Package jobs defines named background work scheduled by the native host.
package jobs

import (
	"errors"
	"regexp"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Name is a stable identifier declared by the app.
type Name string

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func (name Name) Validate() error {
	if !namePattern.MatchString(string(name)) {
		return errors.New("jobs: name must be 1 to 64 lowercase ASCII letters, digits, underscores or hyphens and start with a letter")
	}
	return nil
}

type Operation string

const (
	Schedule Operation = "schedule"
	Cancel   Operation = "cancel"
	Status   Operation = "status"
)

type Kind string

const (
	OneShot  Kind = "one-shot"
	Periodic Kind = "periodic"
)

type Network string

const (
	NetworkNone      Network = ""
	NetworkConnected Network = "connected"
	NetworkUnmetered Network = "unmetered"
)

// StatusPhase describes the persisted lifecycle state of a named job.
// An empty phase represents a legacy renderer that reports only scheduling presence.
type StatusPhase string

const (
	PhaseNone      StatusPhase = ""
	PhaseIdle      StatusPhase = "idle"
	PhaseScheduled StatusPhase = "scheduled"
	PhaseRunning   StatusPhase = "running"
	PhaseSucceeded StatusPhase = "succeeded"
	PhaseFailed    StatusPhase = "failed"
	PhaseCancelled StatusPhase = "cancelled"
)

func (phase StatusPhase) Validate() error {
	switch phase {
	case PhaseNone, PhaseIdle, PhaseScheduled, PhaseRunning, PhaseSucceeded, PhaseFailed, PhaseCancelled:
		return nil
	default:
		return errors.New("jobs: unsupported status phase")
	}
}

const (
	MinIntervalMinutes    = 15
	MaxIntervalMinutes    = 7 * 24 * 60
	MaxDelayMinutes       = 7 * 24 * 60
	MaxProgressLabelBytes = 128
	MaxErrorCodeBytes     = 64
)

// Safe fixed error tokens for State.LastErrorCode.
const (
	ErrorCodeFailed             = "failed"
	ErrorCodeTimeout            = "timeout"
	ErrorCodeCancelled          = "cancelled"
	ErrorCodeNetworkUnavailable = "network_unavailable"
	ErrorCodeInterrupted        = "interrupted"
)

var errorCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// ValidErrorCode reports whether code is a bounded lowercase token safe to
// persist and return without exposing OS error text, stack traces, or paths.
func ValidErrorCode(code string) bool {
	return len(code) <= MaxErrorCodeBytes && errorCodePattern.MatchString(code)
}

// Progress reports bounded execution progress for a named job.
// When Total is 0, progress is indeterminate.
type Progress struct {
	Completed int64  `json:"completed"`
	Total     int64  `json:"total"`
	Label     string `json:"label,omitempty"`
}

func (progress Progress) Validate() error {
	if progress.Completed < 0 || progress.Total < 0 {
		return errors.New("jobs: progress counts must be non-negative")
	}
	if progress.Total > 0 && progress.Completed > progress.Total {
		return errors.New("jobs: completed progress cannot exceed total")
	}
	if !uitext.Plain(progress.Label, MaxProgressLabelBytes) {
		return errors.New("jobs: progress label must be plain UTF-8 text of at most 128 bytes")
	}
	return nil
}

// Spec gives the host a minimum delay for a one-shot job or an interval for a
// periodic job. The OS chooses actual run times and applies the constraints.
//
// Platform support differs honestly where the underlying OS scheduler differs:
//   - Android (JobScheduler) supports OneShot and Periodic schedules,
//     NetworkNone/NetworkConnected/NetworkUnmetered, RequiresCharging, and
//     boot-persisted schedules when RECEIVE_BOOT_COMPLETED is granted.
//   - iOS (BackgroundTasks) supports OneShot schedules via BGAppRefreshTaskRequest
//     (unconstrained) and BGProcessingTaskRequest (NetworkConnected via
//     requiresNetworkConnectivity and/or RequiresCharging via
//     requiresExternalPower), with DelayMinutes mapped to earliestBeginDate.
//     iOS reports unsupported for Periodic intervals (use background-refresh/v1
//     for periodic app refresh) and NetworkUnmetered (not exposed by
//     BGTaskRequest), and leaves State.Persisted false because BGTaskScheduler
//     schedules are not guaranteed to survive device reboots.
type Spec struct {
	Kind             Kind    `json:"kind"`
	DelayMinutes     int     `json:"delayMinutes,omitempty"`
	IntervalMinutes  int     `json:"intervalMinutes,omitempty"`
	Network          Network `json:"network,omitempty"`
	RequiresCharging bool    `json:"requiresCharging,omitempty"`
}

// Request changes or reads the schedule for one job. Spec is required for
// Schedule and omitted for Cancel and Status.
type Request struct {
	Operation Operation `json:"operation"`
	Name      Name      `json:"name"`
	Spec      *Spec     `json:"spec,omitempty"`
}

// State reports whether the scheduler holds a job with this name along with
// optional persisted status, bounded progress, and run metadata.
// On iOS, local status metadata survives app launches while Persisted remains
// false because BGTaskScheduler does not guarantee reboot persistence.
type State struct {
	Name            Name        `json:"name"`
	Scheduled       bool        `json:"scheduled"`
	Phase           StatusPhase `json:"phase,omitempty"`
	Progress        *Progress   `json:"progress,omitempty"`
	LastRunAtMillis int64       `json:"lastRunAtMillis,omitempty"`
	AttemptCount    int         `json:"attemptCount,omitempty"`
	LastErrorCode   string      `json:"lastErrorCode,omitempty"`
	Persisted       bool        `json:"persisted,omitempty"` // The live schedule survives reboot.
}

// Validate checks every populated field on State. Legacy states that set only
// Name and Scheduled are valid.
func (state State) Validate() error {
	if err := state.Name.Validate(); err != nil {
		return err
	}
	if err := state.Phase.Validate(); err != nil {
		return err
	}
	if state.Progress != nil {
		if err := state.Progress.Validate(); err != nil {
			return err
		}
	}
	if state.LastRunAtMillis < 0 {
		return errors.New("jobs: last run timestamp must be non-negative")
	}
	if state.AttemptCount < 0 {
		return errors.New("jobs: attempt count must be non-negative")
	}
	if state.LastErrorCode != "" && !ValidErrorCode(state.LastErrorCode) {
		return errors.New("jobs: error code must be a lowercase token of at most 64 bytes")
	}
	if state.Persisted && !state.Scheduled {
		return errors.New("jobs: boot persistence requires a live schedule")
	}
	switch state.Phase {
	case PhaseScheduled:
		if !state.Scheduled {
			return errors.New("jobs: scheduled phase requires scheduled=true")
		}
	case PhaseIdle, PhaseCancelled:
		if state.Scheduled {
			return errors.New("jobs: idle or cancelled phase cannot be scheduled")
		}
	}
	return nil
}

func (request Request) Validate() error {
	if err := request.Name.Validate(); err != nil {
		return err
	}
	switch request.Operation {
	case Cancel, Status:
		if request.Spec != nil {
			return errors.New("jobs: only scheduling accepts a job spec")
		}
		return nil
	case Schedule:
		if request.Spec == nil {
			return errors.New("jobs: scheduling requires a job spec")
		}
		return request.Spec.validate()
	default:
		return errors.New("jobs: unsupported operation")
	}
}

func (spec Spec) validate() error {
	switch spec.Kind {
	case OneShot:
		if spec.DelayMinutes < 0 || spec.DelayMinutes > MaxDelayMinutes || spec.IntervalMinutes != 0 {
			return errors.New("jobs: one-shot work accepts a delay of up to one week")
		}
	case Periodic:
		if spec.IntervalMinutes < MinIntervalMinutes || spec.IntervalMinutes > MaxIntervalMinutes || spec.DelayMinutes != 0 {
			return errors.New("jobs: periodic work requires an interval of 15 minutes to one week")
		}
	default:
		return errors.New("jobs: unsupported job kind")
	}
	switch spec.Network {
	case NetworkNone, NetworkConnected, NetworkUnmetered:
		return nil
	default:
		return errors.New("jobs: unsupported network constraint")
	}
}

// Accept checks a completed result against the requested job and operation.
// Legacy renderers that populate only Name and Scheduled remain accepted.
func (request Request) Accept(state State) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := state.Validate(); err != nil {
		return err
	}
	if state.Name != request.Name || request.Operation == Schedule && !state.Scheduled || request.Operation == Cancel && state.Scheduled {
		return errors.New("jobs: result does not match the requested job or operation")
	}
	if request.Operation == Schedule && state.Phase != PhaseNone && state.Phase != PhaseScheduled {
		return errors.New("jobs: schedule result must report scheduled phase")
	}
	if request.Operation == Cancel && state.Phase != PhaseNone && state.Phase != PhaseCancelled && state.Phase != PhaseIdle {
		return errors.New("jobs: cancel result must report cancelled or idle phase")
	}
	return nil
}
