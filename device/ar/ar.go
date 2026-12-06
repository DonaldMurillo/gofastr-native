// Package ar describes local augmented reality availability and plane placement.
package ar

import (
	"errors"
	"math"
)

// Operation selects an availability check or anchor placement.
type Operation string

const (
	// Check reports whether AR is ready without opening the camera.
	Check Operation = "check"
	// Place opens a session for placing a single anchor.
	Place Operation = "place"
)

// Availability describes device support and installation status for AR.
type Availability string

const (
	// Ready means the device supports AR and the required service is installed.
	Ready Availability = "ready"
	// InstallNeeded means the required service is not installed.
	InstallNeeded Availability = "install-needed"
	// UpdateNeeded means the installed service is too old.
	UpdateNeeded Availability = "update-needed"
	// Unsupported means the device does not support AR.
	Unsupported Availability = "unsupported"
	// Unknown means support or installation status could not be determined.
	Unknown Availability = "unknown"
)

// Request describes an AR operation.
type Request struct {
	Operation Operation `json:"operation"`
}

// Result holds either the availability or the placed anchor position.
type Result struct {
	Availability Availability `json:"availability,omitempty"`
	// Position is the anchor translation in meters (x, y, z). It is relative
	// to the just-ended session, not shareable or persistent world coordinates.
	Position []float64 `json:"position,omitempty"`
}

// Validate rejects unknown operations.
func (r Request) Validate() error {
	if r.Operation != Check && r.Operation != Place {
		return errors.New("ar: unknown operation")
	}
	return nil
}

// Accept validates a completed result against the requested operation.
func (r Request) Accept(result Result) error {
	switch r.Operation {
	case Check:
		if len(result.Position) == 0 {
			switch result.Availability {
			case Ready, InstallNeeded, UpdateNeeded, Unsupported, Unknown:
				return nil
			}
		}
	case Place:
		if result.Availability == "" && len(result.Position) == 3 {
			for _, coordinate := range result.Position {
				if math.IsNaN(coordinate) || math.IsInf(coordinate, 0) {
					return errors.New("ar: anchor position must be finite")
				}
			}
			return nil
		}
	}
	return errors.New("ar: result does not match the operation")
}
