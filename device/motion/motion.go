// Package motion defines device-relative motion and environmental sensor observations.
package motion

import (
	"errors"
	"math"
)

// Accelerometer, Gyroscope, Compass, Barometer and Steps identify independent
// operations under motion/v1.
const (
	Accelerometer = "accelerometer"
	Gyroscope     = "gyroscope"
	Compass       = "compass"
	Barometer     = "barometer"
	Steps         = "steps"
)

// MaxSteps bounds a single foreground StepCount observation.
const MaxSteps int64 = 1_000_000_000

// Acceleration measures acceleration in m/s², including the effect of gravity.
// The axes are fixed to the device in its natural orientation.
type Acceleration struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
	// TimestampNanos is the sample time in nanoseconds on the platform's
	// monotonic boot clock (Android elapsedRealtimeNanos or iOS CoreMotion /
	// ProcessInfo.systemUptime). Use timestamp differences for elapsed time.
	TimestampNanos int64 `json:"timestampNanos"`
}

// Validate checks that all acceleration components are finite and TimestampNanos is positive.
func (sample Acceleration) Validate() error {
	if sample.TimestampNanos <= 0 || !finite(sample.X) || !finite(sample.Y) || !finite(sample.Z) {
		return errors.New("motion: invalid acceleration sample")
	}
	return nil
}

// AngularVelocity measures rotation about the device's X, Y and Z axes in
// radians per second, with the right-hand sign convention.
type AngularVelocity struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
	// TimestampNanos uses the same elapsed-time clock as Acceleration.
	TimestampNanos int64 `json:"timestampNanos"`
}

// Validate checks that all angular velocity components are finite and TimestampNanos is positive.
func (sample AngularVelocity) Validate() error {
	if sample.TimestampNanos <= 0 || !finite(sample.X) || !finite(sample.Y) || !finite(sample.Z) {
		return errors.New("motion: invalid angular velocity sample")
	}
	return nil
}

// Heading measures magnetic azimuth in degrees in [0, 360), clockwise from
// magnetic north (0 is north, 90 is east, 180 is south, 270 is west) along the
// device's natural-orientation +Y axis. It is not corrected for magnetic
// declination or display rotation.
type Heading struct {
	Degrees float64 `json:"degrees"`
	// TimestampNanos uses the same elapsed-time clock as Acceleration.
	TimestampNanos int64 `json:"timestampNanos"`
}

// Validate checks that Degrees is finite in [0, 360) and TimestampNanos is positive.
func (sample Heading) Validate() error {
	if sample.TimestampNanos <= 0 || !finite(sample.Degrees) || sample.Degrees < 0 || sample.Degrees >= 360 {
		return errors.New("motion: invalid heading sample")
	}
	return nil
}

// Pressure measures ambient atmospheric pressure in hectopascals (hPa,
// equivalent to millibars). Values are finite and strictly positive.
type Pressure struct {
	Hectopascals float64 `json:"hectopascals"`
	// TimestampNanos uses the same elapsed-time clock as Acceleration.
	TimestampNanos int64 `json:"timestampNanos"`
}

// Validate checks that Hectopascals is finite and positive, and TimestampNanos is positive.
func (sample Pressure) Validate() error {
	if sample.TimestampNanos <= 0 || !finite(sample.Hectopascals) || sample.Hectopascals <= 0 {
		return errors.New("motion: invalid pressure sample")
	}
	return nil
}

// StepCount measures monotonic non-negative steps observed since the active
// foreground subscription lease began.
type StepCount struct {
	Steps int64 `json:"steps"`
	// TimestampNanos uses the same elapsed-time clock as Acceleration.
	TimestampNanos int64 `json:"timestampNanos"`
}

// Validate checks that Steps is in [0, MaxSteps] and TimestampNanos is positive.
func (sample StepCount) Validate() error {
	if sample.TimestampNanos <= 0 || sample.Steps < 0 || sample.Steps > MaxSteps {
		return errors.New("motion: invalid step count sample")
	}
	return nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
