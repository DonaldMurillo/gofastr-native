# Foreground motion sensors

Native Android advertises each available sensor as an independent operation
under `motion/v1`. Check `contract.OperationSupport(nativeui.CapabilityMotion,
...)` with `motion.Accelerometer`, `motion.Gyroscope`, `motion.Compass`, or
`motion.Barometer` before offering observation. From a screen or action, get
the contract with `nativeui.RendererContract(ctx)`.

Discovery checks `SensorManager.getDefaultSensor(...) != null` for each
operation:

- `motion.Accelerometer`: `Sensor.TYPE_ACCELEROMETER`
- `motion.Gyroscope`: `Sensor.TYPE_GYROSCOPE`
- `motion.Compass`: both `Sensor.TYPE_ACCELEROMETER` and `Sensor.TYPE_MAGNETIC_FIELD`
- `motion.Barometer`: `Sensor.TYPE_PRESSURE`

Discovery starts no listener and needs no build flag or runtime permission.
When required hardware is absent, the operation is omitted from `motion/v1`
(and `motion/v1` itself is omitted if no sensor is present) without prompting.
An available sensor may still fail to register or produce samples.

| Operation | AppEvents method | Sample |
| --- | --- | --- |
| `motion.Accelerometer` | `SubscribeAccelerometer()` | `motion.Acceleration` in m/s², including the effect of gravity |
| `motion.Gyroscope` | `SubscribeGyroscope()` | `motion.AngularVelocity` in rad/s, with the right-hand sign convention |
| `motion.Compass` | `SubscribeCompass()` | `motion.Heading` magnetic azimuth in degrees in `[0, 360)` |
| `motion.Barometer` | `SubscribeBarometer()` | `motion.Pressure` ambient atmospheric pressure in hectopascals (hPa, `> 0`) |

`Acceleration` and `AngularVelocity` `X`, `Y` and `Z` axes are device-relative
and follow Android's natural-orientation axes even when the display rotates.
`Heading` is computed on Android with `SensorManager.getRotationMatrix` and
`SensorManager.getOrientation` from the default accelerometer and magnetometer,
normalized into `[0, 360)` clockwise from magnetic north (`0` north, `90` east,
`180` south, `270` west) along the device's natural-orientation +Y axis without
declination or display-rotation adjustment. Samples whose gravity and
geomagnetic vectors cannot form a rotation matrix (such as free fall or a
collinear field) are dropped. `Pressure` reports ambient air pressure in hPa
(equivalent to millibars) from `Sensor.TYPE_PRESSURE` and rejects non-positive
or non-finite readings.

`TimestampNanos` is the Android sample timestamp, in nanoseconds since boot on
the `elapsedRealtimeNanos` clock, including sleep (for `Heading`, the newer of
the contributing accelerometer and magnetometer timestamps). Use timestamp
differences for elapsed time. Each operation produces samples independently.
Samples advance by timestamp within a listener registration. See the
[Android SensorEvent reference](https://developer.android.com/reference/android/hardware/SensorEvent)
and [Android SensorManager reference](https://developer.android.com/reference/android/hardware/SensorManager).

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

Android requests a 50 ms sampling period and drops samples arriving sooner.
The device can deliver samples less frequently. At most one sample per operation
waits for the Android bridge, and at most one waits on each Go channel. A newer
sample replaces a pending one. Each new subscriber starts with the next sample.

Each resumed, focused Activity registers listeners only for requested
operations. The last unsubscribe releases that operation's listener(s) without
affecting other active operations. Pausing, losing window focus, stopping,
destroying the Activity, or losing the renderer connection releases all
listeners and discards pending samples. Active subscriptions can receive fresh
samples when a supporting Activity resumes and has window focus. Call the
returned cancellation function to close a Go channel. `AppEvents.Close` closes
every subscription and ends all observation demand.
