// Package jobs defines named background work scheduled by the native host.
package jobs

import (
	"errors"
	"regexp"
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

const (
	MinIntervalMinutes = 15
	MaxIntervalMinutes = 7 * 24 * 60
	MaxDelayMinutes    = 7 * 24 * 60
)

// Spec gives the host a minimum delay for a one-shot job or an interval for a
// periodic job. The OS chooses actual run times and applies the constraints.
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

// State reports whether the scheduler holds a job with this name.
type State struct {
	Name      Name `json:"name"`
	Scheduled bool `json:"scheduled"`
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
func (request Request) Accept(state State) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if state.Name != request.Name || request.Operation == Schedule && !state.Scheduled || request.Operation == Cancel && state.Scheduled {
		return errors.New("jobs: result does not match the requested job or operation")
	}
	return nil
}
