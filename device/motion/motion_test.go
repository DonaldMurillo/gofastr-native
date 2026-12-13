package motion

import (
	"encoding/json"
	"math"
	"strings"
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

func TestStepCountValidate(t *testing.T) {
	for _, sample := range []StepCount{
		{Steps: 0, TimestampNanos: 1},
		{Steps: 42, TimestampNanos: 2},
		{Steps: MaxSteps, TimestampNanos: 3},
	} {
		if err := sample.Validate(); err != nil {
			t.Fatalf("valid step count rejected (%+v): %v", sample, err)
		}
	}
	for _, sample := range []StepCount{
		{Steps: 0, TimestampNanos: 0},
		{Steps: 10, TimestampNanos: -1},
		{Steps: -1, TimestampNanos: 1},
		{Steps: MaxSteps + 1, TimestampNanos: 1},
		{Steps: math.MaxInt64, TimestampNanos: 1},
	} {
		if err := sample.Validate(); err == nil {
			t.Errorf("invalid step count accepted: %+v", sample)
		}
	}
}

func TestStepCountJSONWireValidation(t *testing.T) {
	valid := `{"steps":12,"timestampNanos":9007199254740993}`
	var decoded StepCount
	dec := json.NewDecoder(strings.NewReader(valid))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		t.Fatalf("decode valid step count: %v", err)
	}
	if decoded != (StepCount{Steps: 12, TimestampNanos: 9_007_199_254_740_993}) {
		t.Fatalf("decoded = %+v", decoded)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("validate decoded step count: %v", err)
	}

	for _, payload := range []string{
		`{"steps":-1,"timestampNanos":1}`,
		`{"steps":1000000001,"timestampNanos":1}`,
		`{"steps":1.5,"timestampNanos":1}`,
		`{"steps":"12","timestampNanos":1}`,
		`{"steps":NaN,"timestampNanos":1}`,
		`{"steps":Infinity,"timestampNanos":1}`,
		`{"steps":1,"timestampNanos":0}`,
		`{"steps":1,"timestampNanos":1,"extra":true}`,
	} {
		var sample StepCount
		d := json.NewDecoder(strings.NewReader(payload))
		d.DisallowUnknownFields()
		if err := d.Decode(&sample); err == nil {
			if err := sample.Validate(); err == nil {
				t.Errorf("invalid wire payload accepted: %s", payload)
			}
		}
	}
}
