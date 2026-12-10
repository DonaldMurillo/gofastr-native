// Package motion defines device-relative motion observations.
package motion

// Accelerometer and Gyroscope identify independent operations under motion/v1.
const (
	Accelerometer = "accelerometer"
	Gyroscope     = "gyroscope"
)

// Acceleration measures acceleration in m/s², including the effect of gravity.
// The axes are fixed to the device in its natural orientation.
type Acceleration struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
	// TimestampNanos is the Android sample time in nanoseconds on the
	// elapsedRealtimeNanos clock. It measures time since boot, including sleep.
	TimestampNanos int64 `json:"timestampNanos"`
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
