# Car templates (`gofastr.car/v1`)

`extension/car` is a compiled service extension (`gofastr.car/v1`, adapter API 2)
for CarPlay and Android Auto distraction-optimized templates, action allowlists,
and bounded session-lifecycle observation. Applications opt in by registering
`car.Definition()` with
`nativeui.NewWithExtensions`.

## Registering and issuing operations

```go
import (
    "github.com/DonaldMurillo/gofastr-native/extension"
    "github.com/DonaldMurillo/gofastr-native/extension/car"
    "github.com/DonaldMurillo/gofastr-native/nativeui"
)

app, err := nativeui.NewWithExtensions(
    "/", []extension.Definition{car.Definition()}, routes...,
)
```

An action builds a typed `extension.ServiceOperation` with `car.Service` and
decodes a completed continuation result with `car.DecodeResult(result.Extension)`:

```go
op, err := car.Service(car.Request{
    Operation: car.SetRoot,
    Template: &car.Template{
        ID:    "favorites",
        Kind:  car.TemplateList,
        Title: "Favorites",
        Items: []car.ListItem{
            {ID: "home", Title: "Home", Subtitle: "12 min", ActionID: "nav-home"},
        },
        Actions: []car.Action{
            {ID: "refresh", Label: "Refresh", Primary: true},
        },
    },
})
```

## Distraction-optimization limits and template kinds

All limits are enforced in both Go (`ValidateService` / `AcceptService`) and
the Android policy engine (`CarTemplatePolicy.java`):

| Limit | Maximum |
| --- | --- |
| Template stack depth | `5` (`car.MaxStackDepth`) |
| List items (`list`) | `12` (`car.MaxListItems`), optional `emptyText` <= 128 bytes |
| Grid items (`grid`) | `1..8` (`car.MaxGridItems`), title <= 48 bytes, required `actionId` |
| Pane rows (`pane`) | `1..4` (`car.MaxPaneRows`), requires `1..2` actions |
| Message body (`message`) | `1..240` bytes (`car.MaxMessageBytes`), requires `1..2` actions |
| Actions per template | `2` (`car.MaxActions`), at most one `primary`, label <= 48 bytes |
| Title / subtitle | `64` / `96` bytes, plain UTF-8 without control characters |
| Event inbox | `32` FIFO entries (`car.MaxInboxEvents`) |

Opaque session and event identifiers follow strict patterns:
- `SessionID`: `^car-[0-9a-f]{32}$`
- `EventID`: `^carevt-[0-9a-f]{32}$`

Unknown JSON fields, cross-kind template fields, cross-operation request or
result fields, duplicate identifiers, and control characters are rejected.

## Operations and lifecycle

| Operation | Purpose |
| --- | --- |
| `status` | Read-only projection and session snapshot (`available`, `connected`, `state`, optional `sessionId`, `stackDepth`, `pendingEvents`). Never starts a session or prompts. |
| `set-root` | Replaces the template stack with a validated root template (depth 1). |
| `push` | Pushes a validated template onto the active stack; refuses without a root or beyond depth 5. |
| `pop` | Pops the top template; refuses cleanly to pop below root depth 1 (`applied: false`). |
| `pop-to-root` | Collapses the stack back to depth 1. |
| `update` | Replaces the top template in place without changing stack depth. |
| `next-event` | Peeks the oldest unacknowledged event from the 32-entry FIFO inbox without removing it. |
| `acknowledge` | Removes a processed event by `eventId` from the inbox. |

Session states transition through `disconnected` -> `connected` ->
`foreground` <-> `background` -> `disconnected`. Disconnecting clears the
active stack and session ID while enqueueing a `disconnected` event so Go can
observe and acknowledge the transition. Driver actions (`action`) are accepted
only from the current top render and only when the `actionId` appears on its
allowlist. Callbacks from ended sessions and replaced renders are dropped, even
when the new template uses the same action ID. Head-unit back pops enqueue
`template-popped` and never pop below root depth 1.

## Native Android adapter

`GofastrCar.java` and `CarTemplatePolicy.java` compile against standard Android
SDK API 24+ with zero external Play or Jetpack dependencies:

- Install a `GofastrCar.CarHostBridge` with `GofastrCar.installHostBridge`.
  Reinstall the same bridge instance after its teardown returns. Other bridge
  instances can be installed while the previous instance is being released.
  Call `get()` on the returned session factory as each Car App Library session
  is created. Keep that callback object with the host session and use its
  `onConnected`, `onForeground`, `onBackground`, and `onDisconnected` methods.
- `applyStack` receives the originating session and the validated stack.
  Use each `RenderedTemplate.template` to build the screen and capture that
  `RenderedTemplate` in its action and head-unit back listeners. Use
  `onHeadUnitPop()` for head-unit-initiated back navigation.
- If the host changes sessions or pops the active template during a stack operation, the
  superseded operation returns `failed`. Replacing, clearing, or tearing down
  the bridge retires its callbacks and stack. The installed service factory
  picks up a new bridge on its next call.
- Startup discovery takes one snapshot of car capability support and operation
  names for the Go handshake. Discovery never starts a session or prompts.
  When a host bridge reports projection available, all eight operations are
  advertised. Without projection, only `status` is
  advertised while `UiModeManager` reports `Configuration.UI_MODE_TYPE_CAR`
  or an active session awaits `onDisconnected`. Otherwise the capability is
  reported as `unavailable`.
- If projection becomes unavailable before `onDisconnected`, `status` reports
  `disconnected` with no session ID and zero stack depth. The status result's
  `available` field is `true` in car UI mode and `false` outside it. The
  disconnect callback clears the session and stack and queues the disconnect
  event.

## Verification status

Verified automatically:
- Go contract, distraction bounds, cross-operation/unknown-field validation,
  `extensiontest.Check`, `extensionlint.Static`, and `nativeuitest` end-to-end
  command admission (`extension/car/car_test.go`).
- The `CarTemplatePolicy.java` JVM suite covers capability discovery,
  all four template kinds, 5-deep stack transitions, session lifecycle,
  allowlist filtering of stale/unknown action IDs, 32-entry FIFO inbox,
  reentrant host disconnect and pop, and teardown
  (`extension/car/testdata/CarTemplatePolicyTest.java`).
- The JVM catalog test compiles the installed factory and exercises stale
  callbacks, synchronous disconnect, bridge replacement, and teardown during
  `perform`. When projection availability drops before the disconnect callback,
  the test checks that `status` passes the capability gate outside car UI mode.
  Go validates the returned snapshot. The test also connects projection during
  startup discovery and checks that Go accepts both the original snapshot and
  a fresh one that advertises all eight operations
  (`cmd/gofastr-native/android_car_test.go`).
- `GofastrCar.java` and `CarTemplatePolicy.java` compilation with
  `javac --release 11` against `android.jar` and adapter API 2, plus
  `gofastr-native extension check --pkg ./extension/car --java`.

**NOT RUN**:
- Android Auto Desktop Head Unit (DHU) runtime verification.
- CarPlay Simulator verification (no UIKit/CarPlay Swift adapter is included in this package yet).
- Physical in-vehicle head-unit hardware testing.
- Voice and rotary controller accessibility checks.
