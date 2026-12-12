package motion

import (
	"math"
	"testing"
)

func TestAccelerationValidate(t *testing.T) {
	if err := (Acceleration{X: -1.5, Y: 0, Z: 9.81, TimestampNanos: 1}).Validate(); err != nil {
		t.Fatalf("valid acceleration rejected: %v", err)
	}
	for _, sample := range []Acceleration{
		{X: 1, Y: 2, Z: 3, TimestampNanos: 0},
		{X: 1, Y: 2, Z: 3, TimestampNanos: -5},
		{X: math.NaN(), Y: 0, Z: 9.81, TimestampNanos: 1},
		{X: 0, Y: math.Inf(1), Z: 9.81, TimestampNanos: 1},
		{X: 0, Y: 0, Z: math.Inf(-1), TimestampNanos: 1},
	} {
		if err := sample.Validate(); err == nil {
			t.Errorf("invalid acceleration accepted: %+v", sample)
		}
	}
}

func TestAngularVelocityValidate(t *testing.T) {
	if err := (AngularVelocity{X: 0.1, Y: -0.2, Z: 0.3, TimestampNanos: 1}).Validate(); err != nil {
		t.Fatalf("valid angular velocity rejected: %v", err)
	}
	for _, sample := range []AngularVelocity{
		{X: 0.1, Y: 0.2, Z: 0.3, TimestampNanos: 0},
		{X: 0.1, Y: 0.2, Z: 0.3, TimestampNanos: -1},
		{X: math.NaN(), TimestampNanos: 1},
		{Y: math.Inf(1), TimestampNanos: 1},
		{Z: math.Inf(-1), TimestampNanos: 1},
	} {
		if err := sample.Validate(); err == nil {
			t.Errorf("invalid angular velocity accepted: %+v", sample)
		}
	}
}

func TestHeadingValidate(t *testing.T) {
	for _, sample := range []Heading{
		{Degrees: 0, TimestampNanos: 1},
		{Degrees: 90.5, TimestampNanos: 2},
		{Degrees: 359.9999, TimestampNanos: 3},
	} {
		if err := sample.Validate(); err != nil {
			t.Fatalf("valid heading rejected (%+v): %v", sample, err)
		}
	}
	for _, sample := range []Heading{
		{Degrees: 0, TimestampNanos: 0},
		{Degrees: 45, TimestampNanos: -10},
		{Degrees: -0.001, TimestampNanos: 1},
		{Degrees: -90, TimestampNanos: 1},
		{Degrees: 360, TimestampNanos: 1},
		{Degrees: 360.5, TimestampNanos: 1},
		{Degrees: math.NaN(), TimestampNanos: 1},
		{Degrees: math.Inf(1), TimestampNanos: 1},
		{Degrees: math.Inf(-1), TimestampNanos: 1},
	} {
		if err := sample.Validate(); err == nil {
			t.Errorf("invalid heading accepted: %+v", sample)
		}
	}
}

func TestPressureValidate(t *testing.T) {
	for _, sample := range []Pressure{
		{Hectopascals: 1013.25, TimestampNanos: 1},
		{Hectopascals: 0.01, TimestampNanos: 2},
		{Hectopascals: 1085.7, TimestampNanos: 3},
	} {
		if err := sample.Validate(); err != nil {
			t.Fatalf("valid pressure rejected (%+v): %v", sample, err)
		}
	}
	for _, sample := range []Pressure{
		{Hectopascals: 1013.25, TimestampNanos: 0},
		{Hectopascals: 1013.25, TimestampNanos: -1},
		{Hectopascals: 0, TimestampNanos: 1},
		{Hectopascals: -1013.25, TimestampNanos: 1},
		{Hectopascals: math.NaN(), TimestampNanos: 1},
		{Hectopascals: math.Inf(1), TimestampNanos: 1},
		{Hectopascals: math.Inf(-1), TimestampNanos: 1},
	} {
		if err := sample.Validate(); err == nil {
			t.Errorf("invalid pressure accepted: %+v", sample)
		}
	}
}
