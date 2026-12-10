# Foreground motion sensors

Native Android advertises each available sensor as an operation under
`motion/v1`. Check `contract.OperationSupport(nativeui.CapabilityMotion,
motion.Accelerometer)` or `motion.Gyroscope` before offering observation.
From a screen or action, get the contract with `nativeui.RendererContract(ctx)`.
Discovery looks up the default sensor of each type. It starts no listener and
needs no build flag or runtime permission. An available sensor may still fail
to register or produce samples.

| Operation | AppEvents method | Sample |
| --- | --- | --- |
| `motion.Accelerometer` | `SubscribeAccelerometer()` | `motion.Acceleration` in m/s², including the effect of gravity |
| `motion.Gyroscope` | `SubscribeGyroscope()` | `motion.AngularVelocity` in rad/s, with the right-hand sign convention |

`X`, `Y` and `Z` are device-relative and follow Android's natural-orientation
axes even when the display rotates. `TimestampNanos` is the original Android
sample timestamp, in nanoseconds since boot on the `elapsedRealtimeNanos`
clock, including sleep. Use timestamp differences for elapsed time. The two
sensors produce samples independently. Samples advance by timestamp within a
listener registration. See the [Android SensorEvent reference](https://developer.android.com/reference/android/hardware/SensorEvent).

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
The device can deliver samples less frequently. At most one sample per sensor waits for the Android bridge,
and at most one waits on each Go channel. A newer sample replaces a pending one.
Each new subscriber starts with the next sample.

Each resumed, focused Activity registers one listener per requested sensor. The last
unsubscribe releases that sensor's listener without affecting the other sensor.
Pausing, losing window focus, and losing the renderer connection release both
listeners and discard pending samples. Active subscriptions can receive fresh
samples when a supporting Activity resumes and has window focus. Call the returned cancellation
function to close a Go channel. `AppEvents.Close` closes every subscription
and ends all observation demand.
