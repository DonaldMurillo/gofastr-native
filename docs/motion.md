# Foreground motion sensors

Native Android and iOS UIKit renderers advertise each available sensor as an
independent operation under `motion/v1`. Check
`contract.OperationSupport(nativeui.CapabilityMotion, ...)` with
`motion.Accelerometer`, `motion.Gyroscope`, `motion.Compass`,
`motion.Barometer`, or `motion.Steps` before offering observation. From a screen
or action, get the contract with `nativeui.RendererContract(ctx)`.

Discovery checks hardware availability for each operation without starting a
listener or prompting:

| Operation | Android (`SensorManager`) | iOS UIKit (`CoreMotion`) |
| --- | --- | --- |
| `motion.Accelerometer` | `Sensor.TYPE_ACCELEROMETER` | `CMMotionManager.isAccelerometerAvailable` |
| `motion.Gyroscope` | `Sensor.TYPE_GYROSCOPE` | `CMMotionManager.isGyroAvailable` |
| `motion.Compass` | `Sensor.TYPE_ACCELEROMETER` + `Sensor.TYPE_MAGNETIC_FIELD` | `CMMotionManager.isDeviceMotionAvailable` + `.xMagneticNorthZVertical` |
| `motion.Barometer` | `Sensor.TYPE_PRESSURE` | `CMAltimeter.isRelativeAltitudeAvailable()` (opt-in via `--ios-motion-usage`) |
| `motion.Steps` | `Sensor.TYPE_STEP_COUNTER` (opt-in via `--android-steps`) | `CMPedometer.isStepCountingAvailable()` (opt-in via `--ios-motion-usage`) |

On Android, accelerometer, gyroscope, compass, and barometer need no build flag
or runtime permission. Step counting (`motion.Steps`) is opt-in: build native
Android with `--android-steps` to add `android.permission.ACTIVITY_RECOGNITION`
and optional `android.hardware.sensor.stepcounter` feature metadata to the
manifest. Default Android builds omit both entries and never advertise `steps`.

On iOS UIKit, accelerometer, gyroscope, and compass use `CMMotionManager` and
need no build flag or `NSMotionUsageDescription`. Barometer (`CMAltimeter`) and
step counting (`CMPedometer`) require a nonempty `NSMotionUsageDescription` in
`Info.plist` (packaged via `--ios-motion-usage` on native iOS builds) so iOS can
present the Motion & Fitness authorization prompt on first observation without
crashing under TCC. Default iOS builds omit `NSMotionUsageDescription` and never
advertise or instantiate `CMAltimeter` or `CMPedometer`. On iOS Simulator and
Mac Catalyst (where `CMMotionManager` and physical motion hardware are
unavailable), UIKit reports no available motion operations.

When required hardware or opt-in metadata is absent, the operation is omitted
from `motion/v1` (and `motion/v1` itself is unavailable if no sensor is present)
without prompting. An available sensor may still fail to register, be denied by
the user, or produce no samples.

| Operation | AppEvents method | Sample |
| --- | --- | --- |
| `motion.Accelerometer` | `SubscribeAccelerometer()` | `motion.Acceleration` in m/s², including the effect of gravity |
| `motion.Gyroscope` | `SubscribeGyroscope()` | `motion.AngularVelocity` in rad/s, with the right-hand sign convention |
| `motion.Compass` | `SubscribeCompass()` | `motion.Heading` magnetic azimuth in degrees in `[0, 360)` |
| `motion.Barometer` | `SubscribeBarometer()` | `motion.Pressure` ambient atmospheric pressure in hectopascals (hPa, `> 0`) |
| `motion.Steps` | `SubscribeSteps()` | `motion.StepCount` monotonic non-negative steps in `[0, motion.MaxSteps]` observed during the active foreground lease |

`Acceleration` and `AngularVelocity` `X`, `Y` and `Z` axes are device-relative
and follow the device's natural-orientation axes even when the display rotates.
On iOS, CoreMotion's g-unit `CMAcceleration` is negated and scaled by standard
gravity (`9.80665` m/s²) so proper acceleration matches Android (`z ≈ +9.81`
m/s² when resting face-up). `Heading` is computed on Android with
`SensorManager.getRotationMatrix` and `SensorManager.getOrientation` from the
default accelerometer and magnetometer, and on iOS from `CMDeviceMotion.heading`
in the `.xMagneticNorthZVertical` frame (`showsDeviceMovementDisplay = false`),
normalized into `[0, 360)` clockwise from magnetic north (`0` north, `90` east,
`180` south, `270` west) along the device's natural-orientation +Y axis without
declination or display-rotation adjustment. Uncalibrated or singular samples
(such as free fall, a collinear field, or CoreMotion's negative heading
sentinel) are dropped. `Pressure` reports ambient air pressure in hPa
(equivalent to millibars) from Android `Sensor.TYPE_PRESSURE` or iOS
`CMAltitudeData.pressure` (converted from kPa via `× 10`) and rejects
non-positive or non-finite readings. `StepCount` normalizes cumulative sensor
readings into monotonic non-negative integer steps in `[0, motion.MaxSteps]`
observed during each foreground subscription lease. Non-finite, negative, or
oversized raw readings are dropped, and sensor-counter resets re-anchor without
emitting a negative jump. On Android 10 (API 29) and later, step-counter
observation checks `android.permission.ACTIVITY_RECOGNITION` and requests it
only when a foreground subscription becomes active (leaving no listener
registered if denied or revoked); on Android 7.0–9 (API 24–28),
`ACTIVITY_RECOGNITION` is not required. On iOS, `CMAltimeter` and `CMPedometer`
check authorization status and fail closed when denied or restricted. WebView
(including trusted iOS/Android WebView hosts) and desktop renderers report
`motion/v1` and all motion operations as unavailable.

`TimestampNanos` is the platform sample timestamp in nanoseconds on the
monotonic boot clock (Android `elapsedRealtimeNanos`, or iOS `CMLogItem.timestamp`
/ `ProcessInfo.systemUptime`). Use timestamp differences for elapsed time. Each
operation produces samples independently. Samples advance by timestamp within a
listener registration.

Pass your binding's [AppEvents owner](mobile-lifecycle.md#foreground-and-background-events)
in `RuntimeOptions.Events`. For example, run this consumer in an app-owned
goroutine with a context that ends when the app no longer needs samples.

```go
func readAcceleration(ctx context.Context, contract nativeui.Contract, events *nativeui.AppEvents, use func(motion.Acceleration)) {
    if contract.OperationSupport(nativeui.CapabilityMotion, motion.Accelerometer) != nativeui.SupportAvailable {
        return
    }
    samples, cancel := events.SubscribeAccelerometer()
    defer cancel()
    for {
        select {
        case <-ctx.Done():
            return
        case sample, ok := <-samples:
            if !ok {
                return
            }
            use(sample)
        }
    }
}
```

Both Android and iOS request a 50 ms sampling period and drop samples arriving
sooner. The device can deliver samples less frequently. At most one sample per
operation waits for the native bridge, and at most one waits on each Go channel.
A newer sample replaces a pending one. Each new subscriber starts with the next
sample.

Active foreground hosts register listeners only for requested operations. The
last unsubscribe releases that operation's listener(s) without affecting other
active operations. Pausing, losing active/window focus, backgrounding,
privacy-locking, scene disconnect, stopping, destroying the host, or losing the
renderer connection releases hardware listeners and discards pending samples
(while preserving a first-time `.notDetermined` iOS Motion & Fitness permission
prompt across transient `willResignActive` until backgrounding or dismissal).
Active subscriptions can receive fresh samples when a supporting host returns to
the active foreground. Call the returned cancellation function to close a Go
channel. `AppEvents.Close` closes every subscription and ends all observation
demand.
