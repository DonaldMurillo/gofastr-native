# Background refresh

`ServiceRequest.Refresh` lets Go code schedule periodic work that the OS runs
while the app is in the background or not running. The OS decides when, and
whether, each run happens. The interval is the earliest time before the next
run, and is not a timer. One Go API covers both platforms:

- iOS uses `BGTaskScheduler` with one `BGAppRefreshTask`.
- Android uses `JobScheduler` with one persisted periodic job. No WorkManager,
  AndroidX or Gradle dependency is added.

## Go contract

| Operation | Request | Completed result |
| --- | --- | --- |
| `refresh.Schedule` | `IntervalMinutes` from 15 to 10080 (one week) | `Refresh.Scheduled == true` |
| `refresh.Cancel` | no interval | `Refresh.Scheduled == false` |
| `refresh.Status` | no interval | whether the OS holds a pending request |

```go
"schedule": func(context.Context, nativeui.Request) (nativeui.Result, error) {
	return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device",
		Refresh: &refresh.Request{Operation: refresh.Schedule, IntervalMinutes: 60}}}, nil
},
```

Other outcomes:

- `denied` with `Permission` `denied` or `restricted`. On iOS, Background App
  Refresh is off for the app in Settings, or restricted on the device; this
  applies to every operation. On Android 9 and later, a schedule reports
  `restricted` when the user set the app's battery usage to Restricted. Cancel
  and status still work there. Low Power Mode, Doze and battery saver also delay
  runs but do not appear here.
- `unsupported`: the app was built without `--background-refresh`, or
  `BGTaskScheduler` is unavailable. The iOS simulator never runs app refresh
  tasks.
- `failed` on Android when JobScheduler rejects the job, or when another
  component already holds the job ID the adapter uses.

The work itself runs through two functions the bound `--pkg` package exports.
`refresh.Runner` implements them:

```go
var background = refresh.NewRunner(func(ctx context.Context) error {
	return syncChanges(ctx) // stop when ctx ends
})

func BackgroundRefresh(timeoutMillis int64) error { return background.Run(timeoutMillis) }
func CancelBackgroundRefresh()                    { background.Cancel() }
```

A run gets at most 25 seconds on both platforms. Only one run happens at a time.
`Cancel` ends the context when the OS ends the task early, and the task then
reports failure. The run is not a screen: it cannot show UI or return a service
result. Persist what it changes, and let the next rendered screen read it.
Write the work so a repeated run is harmless. Go cannot stop a goroutine that
ignores its context, so work that does keeps running until the OS kills the
process.

## Build

```sh
go run ./cmd/gofastr-native build --platform ios-sim --renderer native --pkg ./examples/devicefeatures/featuresnative --background-refresh --out dist/mobile/device-features
go run ./cmd/gofastr-native build --platform android-emu --renderer native --pkg ./examples/devicefeatures/featuresnative --background-refresh --out dist/mobile/device-features-android
```

The flag requires the native renderer. A bound package that lacks either
function fails the Swift or Java compile.

On iOS the flag adds three Info.plist entries: `UIBackgroundModes` with `fetch`,
`BGTaskSchedulerPermittedIdentifiers` with `<bundle id>.refresh`, and
`GofastrBackgroundRefresh` naming that identifier. The generated app delegate
registers the task before launch finishes. A run waits for the Go runtime's
`Start` to return, then calls `BackgroundRefresh` off the main thread. Every run
submits the next request first, using the last scheduled interval, so a
schedule lasts until `Cancel`. The Background Modes capability needs no extra
entitlement or App ID setting.

On Android the flag declares an unexported `BackgroundService` guarded by
`android.permission.BIND_JOB_SERVICE`, and generates that class in the app
package. It extends the renderer's `BackgroundJobs` JobService and calls the
bound package's `BackgroundRefresh` and `CancelBackgroundRefresh`. The job is
persisted, so the native renderer's existing `RECEIVE_BOOT_COMPLETED`
permission keeps it across reboots. Android repeats a periodic job on its own,
so a schedule lasts until `Cancel`, and scheduling again replaces the interval.
The activity and the job share a process-wide lease on the Go runtime: the
first one calls `Start`, the last one calls `Stop`, so a job can run in a
process that has no activity. A failed or stopped run waits for the next
period; it is not retried early.

## Acceptance limits

- The iOS simulator accepts the configuration but does not run app refresh
  tasks; scheduling there reports `unsupported`.
- On an iOS device, iOS learns from usage and may wait hours or skip runs. To
  force a run, attach the debugger to the device app, pause it, and run
  `e -l objc -- (void)[[BGTaskScheduler sharedScheduler] _simulateLaunchForTaskWithIdentifier:@"<bundle id>.refresh"]`,
  then resume it.
- A force-quit iOS app does not get refresh runs until it is opened again.
  Force-stopping an Android app cancels its job; schedule it again after the
  next launch.
- On Android, force a run with `adb shell cmd jobscheduler run -f <application id> 1734767206`
  (the adapter's fixed job ID, `0x67667266`). `adb shell dumpsys jobscheduler`
  shows the pending job. A forced run skips the scheduler's own timing, so it
  says nothing about when Android would have run the job.
- The demo's `Background refresh` screen shows when the last run happened.

## Named jobs on Android

`ServiceRequest.BackgroundJob` uses the `device/jobs` contract and the
`background-jobs/v1` capability. A native Android build can opt in by
declaring up to 32 names with `--android-background-jobs sync,upload`. Names
start with a lowercase ASCII letter and use up to 64 lowercase ASCII letters,
digits, underscores or hyphens. Keep a name stable across upgrades to retain its
schedule. The opt-in can coexist with `--background-refresh`.

| Operation | Request | Completed state |
| --- | --- | --- |
| `jobs.Schedule` | Declared `Name` and a `Spec` | `BackgroundJob.Scheduled == true`, `Phase == jobs.PhaseScheduled` |
| `jobs.Cancel` | Declared `Name` | `BackgroundJob.Scheduled == false`, `Phase == jobs.PhaseCancelled` |
| `jobs.Status` | Declared `Name` | Live JobScheduler pending flag reconciled with persisted status, progress, and run metadata |

Every completed result includes `BackgroundJob.Name` and `BackgroundJob.Scheduled`.
Hosts that persist status also populate:

- `Phase` (`jobs.StatusPhase`): `idle`, `scheduled`, `running`, `succeeded`,
  `failed`, or `cancelled`. Legacy renderers may omit `Phase` (`""`).
- `Progress` (`*jobs.Progress`): optional bounded progress with non-negative
  `Completed` and `Total` (`Completed <= Total` when `Total > 0`; `Total == 0`
  is indeterminate) and an optional plain UTF-8 `Label` of at most 128 bytes
  with no control characters.
- `LastRunAtMillis`: non-negative Unix timestamp in milliseconds of the last
  recorded run transition.
- `AttemptCount`: monotonic non-negative count of execution attempts recorded
  for this job name.
- `LastErrorCode`: fixed lowercase token of at most 64 bytes (for example
  `timeout`, `network_unavailable`, `interrupted`, or `failed`), never raw OS
  error strings, stack traces, or paths.
- `Persisted`: `true` only while Android holds a boot-persisted schedule for
  the job. A completed one-shot can retain its run history after its schedule ends.

Set `Kind: jobs.OneShot` for one execution with a minimum delay of 0 to
10,080 minutes. Set `Kind: jobs.Periodic` for an interval of 15 to 10,080
minutes. A schedule replaces the previous schedule for that name, clears stale
`LastErrorCode` and previous `Progress`, and leaves other named jobs untouched.
There is no separate keep policy. If Android rejects the replacement, the
previous schedule remains in effect. A status query never submits work.
Use `NetworkConnected` or `NetworkUnmetered` to constrain when Android starts
the job. Omit `Network` for any network state. `RequiresCharging` adds a
charging constraint. These constraints apply to scheduling. The Go handler
uses the process's default network for its requests.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
	ID: "schedule-sync",
	BackgroundJob: &jobs.Request{
		Operation: jobs.Schedule,
		Name:      "sync",
		Spec: &jobs.Spec{
			Kind:             jobs.Periodic,
			IntervalMinutes:  60,
			Network:          jobs.NetworkUnmetered,
			RequiresCharging: true,
		},
	},
}}, nil
```

Register the same names in the bound Go package and expose a prepare function.
The host calls it when Android delivers a job. Each execution has a cancellable
context with a budget of up to 25 seconds. Handlers can report bounded progress
with `jobs.UpdateProgress(ctx, jobs.Progress{...})` and attach a fixed safe
error token with `jobs.WithErrorCode(jobs.ErrorCodeNetworkUnavailable, err)`.

```go
func newJobs() *jobs.Runner {
	runner, err := jobs.NewRunner(map[jobs.Name]func(context.Context) error{
		"sync":   syncChanges,
		"upload": uploadPending,
	})
	if err != nil {
		panic(err)
	}
	return runner
}

var backgroundJobs = newJobs()

func PrepareBackgroundJob(name string, timeoutMillis int64) (*jobs.Run, error) {
	return backgroundJobs.Prepare(jobs.Name(name), timeoutMillis)
}
```

Use the context for all cancellable work. Different names can run concurrently.
Replacing or cancelling a schedule cancels its active context and prevents a
late completion from settling the replacement. Work that already wrote data can
leave those changes in place. Android may deliver a one-shot again after it
stops a still-scheduled execution, for example when a constraint is lost.
Handler errors finish the attempt with a sanitized `LastErrorCode`. Periodic
schedules keep their next period. Keep handler effects safe to repeat across
process interruptions.

The adapter syncs each per-job JSON record and replaces the previous file
atomically under `context.getFilesDir()/gofastr-jobs/<name>.json`. A failed
write preserves the previous record. Schedule, cancel, and status return
`failed` if they cannot commit the status change. Android may already have
applied the schedule or cancellation when the status write fails.
`jobs.UpdateProgress` returns an error if the host cannot save the update.
A one-shot can retry when a start write fails before the handler runs. A
completion write failure is logged and leaves the last committed history in
place.

On `jobs.Status`, the adapter reconciles the stored record with the generation
and boot persistence of the live Android schedule:

- If Android accepted a replacement before the process committed its status,
  the new generation starts in `scheduled` with fresh progress and error
  fields. `AttemptCount` and `LastRunAtMillis` carry over.
- If a previous process exited while `Phase` was `running` and the job is still
  pending in `JobScheduler`, `Status` reconciles `Phase` to `scheduled` while
  retaining `Progress`, `AttemptCount` and `LastRunAtMillis`. The next attempt
  starts with fresh progress. Late updates from an earlier attempt cannot
  overwrite it, even when both runs belong to the same periodic schedule.
- If a previous process exited while `Phase` was `running` and the job is no
  longer pending, `Status` reconciles `Phase` to `failed` with
  `LastErrorCode: "interrupted"`.
- After a one-shot job finishes and leaves `JobScheduler`, `Status` retains its
  terminal `succeeded` or `failed` phase, final `Progress`, `AttemptCount`,
  `LastRunAtMillis`, and `LastErrorCode`.
- Cancelling one job sets `Phase` to `cancelled`, clears in-flight `Progress`,
  and leaves sibling jobs untouched. A stored cancellation intent restores
  `cancelled` if the process exits after Android removes the schedule.
- A missing schedule reports `Scheduled: false` and `Persisted: false`. A
  previously scheduled job returns to `idle` if it has no cancellation intent.

### OS-dependent scheduling behavior

`JobScheduler` holds the schedule and decides when to trigger execution:

- **Triggers and timing**: minimum delays and periodic intervals are lower
  bounds, not timers. Android batches work and chooses actual start windows.
- **Throttling, Doze, and standby**: Battery saver, Doze, App Standby Buckets,
  job quotas, and unmet network or charging constraints can defer or preempt
  runs. A schedule returns `denied` with `Permission: "restricted"` when Android
  reports background activity restricted; status and cancellation still work.
- **Reboot persistence and force-stop**: reboot persistence requires the app's
  `RECEIVE_BOOT_COMPLETED` permission and `JobInfo.Builder.setPersisted(true)`.
  If the permission is absent or the OS refuses persistence, the adapter falls
  back to a non-persisted job and reports `Persisted: false`; after a reboot,
  `Status` reports `Scheduled: false` while preserving prior durable history.
  Force-stopping an app removes its scheduled jobs; apps can inspect `Status`
  and schedule them again after reopening.

An undeclared name, a job ID already occupied by another component, or
scheduler rejection returns `failed`. The adapter removes jobs for dropped
declarations before a new schedule or when Android delivers the old job.

The named adapter uses Android's [JobScheduler](https://developer.android.com/reference/android/app/job/JobScheduler)
and the app's existing `RECEIVE_BOOT_COMPLETED` permission for reboot
persistence. The opt-in adds `ACCESS_NETWORK_STATE` for network constraints.
The Go runtime uses the same lease as the activity and original refresh.
`background-jobs/v1` is available with the native Android (`--android-background-jobs`)
or native iOS (`--ios-background-jobs`) opt-in.

### Checking restart and reboot

With a JDK installed, run
`GOWORK=off go test -count=1 -v ./render/android -run TestNamedJobsAcrossProcesses`.
The test exits a JVM while a worker has partial progress and opens the same
status files in fresh JVMs. A separate scheduler fixture keeps all pending
jobs across process restart and only persisted jobs across simulated reboot.
Go validates the resulting status for each name.

For a physical check, use a build with at least three declared names.

1. Schedule periodic work and two delayed one-shots. Check that all three
   report `Persisted: true`. Replace one delay and cancel the other one-shot.
   Confirm the periodic job still has the same ID and constraints in
   `adb shell dumpsys jobscheduler`.
2. Record status after the periodic handler reports progress. Background the
   app and verify that its process exits without a force-stop. Reopen it and
   compare the pending IDs, progress, attempt count and timestamp. Account for
   any new attempts Android delivered in the meantime.
3. Reboot, unlock and inspect pending jobs before submitting any new work.
   Check that the cancelled name stays absent and that each surviving job
   dispatches its own handler. A completed one-shot should retain its final
   status without a pending schedule.

Named-job emulator runs, physical-device process restart, reboot, scheduler
delivery, Doze and TalkBack checks are **NOT RUN**.

## Named jobs on iOS

Native UIKit builds can opt into `background-jobs/v1` by declaring up to 32
job names with `--ios-background-jobs sync,upload`. The bound Go package
exports the same `PrepareBackgroundJob(name string, timeoutMillis int64) (*jobs.Run, error)`
function used on Android, and the opt-in can coexist with `--background-refresh`.

```sh
go run ./cmd/gofastr-native build --platform ios-sim --renderer native \
  --pkg ./examples/devicefeatures/featuresnative \
  --ios-background-jobs sync --out dist/mobile/device-features-ios-jobs
```

The build writes:

- `GofastrBackgroundJobs` in `Info.plist` mapping each job name to
  `<bundle id>.job.<name>` (always disjoint from `<bundle id>.refresh`).
- One merged `BGTaskSchedulerPermittedIdentifiers` array containing the refresh
  identifier (when `--background-refresh` is also set) plus every declared
  named job identifier.
- One merged `UIBackgroundModes` array containing `fetch` and `processing`.
- `GofastrNamedBackgroundJobs.register(ready:prepare:)` in `AppDelegate` before
  launch finishes, skipping any identifier already owned by
  `GofastrBackgroundRefresh`.

### Platform differences from Android

iOS `BackgroundTasks` exposes a narrower scheduling model than Android
`JobScheduler`, and the UIKit adapter reflects those limits explicitly rather
than approximating them:

- **One-shot only**: `jobs.OneShot` is supported. Unconstrained one-shots
  submit a `BGAppRefreshTaskRequest`; requests with `jobs.NetworkConnected`
  and/or `RequiresCharging: true` submit a `BGProcessingTaskRequest` with
  `requiresNetworkConnectivity` and `requiresExternalPower`. `DelayMinutes > 0`
  sets `earliestBeginDate` (a lower bound, not a timer).
- **Unsupported specs**: `jobs.Periodic` returns `unsupported` (use
  `background-refresh/v1` for periodic app refresh). `jobs.NetworkUnmetered`
  returns `unsupported` because `BGTaskRequest` exposes only binary network
  connectivity, not unmetered/non-expensive network gating.
- **Permissions and platform gating**: `schedule` returns `denied` (`denied` or
  `restricted`) when `UIApplication.shared.backgroundRefreshStatus` is off or
  restricted, while `status` and `cancel` still work. Mac Catalyst, iOS
  Simulator (`BGTaskScheduler.Error.unavailable`), and unconfigured or
  unpermitted builds (`BGTaskScheduler.Error.notPermitted`) return
  `unsupported` cleanly without crashing. The iOS WebView bridge never exposes
  `background-jobs/v1`.
- **Local persistence vs reboot persistence**: per-job status records
  (`phase`, `progress`, `attemptCount`, `lastRunAtMillis`, `lastErrorCode`,
  cancellation intent) are saved atomically under
  `Application Support/gofastr-jobs/<name>.json` (excluded from iCloud backup)
  so `status` and `cancel` reconcile accurately across app launches and
  interrupted runs. If a write fails, the app keeps the latest outcome in
  memory and writes it at the next status, launch or change. An outcome still
  unwritten when the process ends is lost, so a finished run can then report
  `failed` with `interrupted`. Because `BGTaskScheduler` schedules are not guaranteed to
  survive device reboots, iOS always reports `Persisted: false`.

Physical-device iOS `BGTaskScheduler` execution, expiration handling under real
OS power budgets, and process-restart verification are **NOT RUN**
(`real-device-required`).

