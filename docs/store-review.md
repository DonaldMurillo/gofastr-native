# Store review requests

`device/storereview` defines a shared contract for explicitly handing off an
app review flow for the running application to the platform's app store.

## Capability and discovery

Check `contract.OperationSupport(nativeui.CapabilityStoreReview, storereview.RequestReview)`
for `nativeui.SupportAvailable` before showing a review action. Discovery uses
`store-review/v1` and does not show any prompt or launch another app.

- **Native Android**: advertises `store-review/v1` as `available` with the
  `request` operation only when an installed, enabled, exported store handler
  resolves `market://details?id=<own packageName>` for the running app's own
  package. Otherwise it advertises `unavailable` and omits operations.
- **Native iOS (UIKit)**: advertises `store-review/v1` as `available` with the
  `request` operation through `StoreKit`, with selective legacy `hello`
  downgrade when connecting to an older Go runtime that does not recognize
  `store-review/v1`. WebView hosts (`nativeServices: false`) do not advertise
  `store-review/v1` and refuse it as `unsupported`.
- **Other renderers** (WebView, desktop): unsupported; the runtime refuses
  admission with `unsupported`.

## Requesting a handoff

Return `ServiceRequest.StoreReview` from an explicit, non-committing screen
action (`Action{Commit: false}`) and register its ID in the route's `Services`
map:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID:          "store-review",
    StoreReview: &storereview.Request{Operation: storereview.RequestReview},
}}, nil
```

The request carries no package name or URL. The host always targets the
running app's own store listing so an app cannot spoof another listing or use
the service as an open redirect.

Admission rules enforced by `nativeui`:

- The initiating action must be an explicit, non-committing screen action that
  preserves the screen and editor (`Commit: false`, no `Saved`, no `ClearDraft`).
- Continuations (`service-result`, `file-result`, `respond`) cannot start a
  store-review request.
- Only a foreground, admitted action can launch the store handoff on Android
  or UIKit. Replies deferred across a pause, background transition, or screen
  change settle as `cancelled` without invoking the store or StoreKit.

## Outcomes and limitations

A `completed` outcome carries `ServiceResult.StoreReview` with `HandedOff: true`.
`HandedOff: true` reports **only** that the OS or store provider accepted the
handoff. It never proves that the OS displayed a review prompt (store policy or
throttling may suppress prompts) or that a review was written or submitted.

Non-completed outcomes carry no `StoreReview` payload and no extra or sensitive
fields (such as permission values or other service results):

- `unsupported`: the renderer does not support `store-review/v1`, or no
  enabled store handler is installed for the running app.
- `cancelled`: the initiating screen or foreground session ended before
  execution, or (on UIKit) no foreground-active `UIWindowScene` was available.
- `failed`: store discovery or launching the store activity failed on Android
  (for example, `ActivityNotFoundException` or `SecurityException`).

## Android adapter details

The native Android adapter uses standard Android SDK APIs with no external
Play Core library dependency and keeps the API 24 minimum. Generated native
Android manifests declare `<queries>` entries for `com.android.vending` and
`ACTION_VIEW` on `market://details` without requesting `QUERY_ALL_PACKAGES`.
At launch, the adapter prefers Google Play (`com.android.vending`) when it
resolves the app's own `market://details?id=<package>` URI to an exported,
enabled activity, and otherwise uses the resolved non-self store handler.

## UIKit adapter details

The native iOS UIKit adapter uses Apple's standard `StoreKit` framework with
no additional frameworks or external dependencies. On the main thread, when
the request originates from an admitted foreground screen action and the
presenter's window has a `foregroundActive` `UIWindowScene`, it calls
`SKStoreReviewController.requestReview(in: windowScene)` once and settles
`completed` with `{ "handedOff": true }`.

`HandedOff: true` confirms **only** that iOS accepted the `StoreKit` handoff
call; it never proves that StoreKit presented a review prompt (Apple
rate-limits prompts and suppresses them in some builds such as TestFlight) or
that a review was submitted. Missing or inactive scenes, background/suspended
sessions, or non-admitted continuations settle as `cancelled` without calling
StoreKit. Unknown operations and WebView hosts settle as `unsupported`.
