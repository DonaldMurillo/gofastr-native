# In-app purchases and subscriptions

`device/iap` provides typed storefront services for the native renderers.
Check the `iap/v1` capability (`nativeui.CapabilityIAP`) before showing purchase
controls. Use the advertised operation list on Android. WebView reports
`unsupported`.

Return a `nativeui.Result{Service: &nativeui.ServiceRequest{ID: "store", IAP: &operation}}`
from an explicit action and register `"store"` in the route's `Services` map.
The continuation receives a `nativeui.ServiceResult`; on `EffectCompleted`,
read `result.IAP`. No IAP payload is returned on cancellation, denial, failure,
or unsupported platforms.

## iOS StoreKit 2

The UIKit adapter requires iOS 15 or later. Builds from the CLI target iOS 16
or later.

| Operation | Arguments | Completed payload |
| --- | --- | --- |
| `iap.Products` | `ProductIDs` (1–100 unique App Store IDs) | `Products` with localized names, descriptions and display prices; unknown product IDs can be absent |
| `iap.Purchase` | `ProductID` | `PurchaseState` is `iap.Purchased` with a verified `Transaction`, or `iap.Pending` without one (for example, Ask to Buy) |
| `iap.Entitlements` | None | `Transactions` from StoreKit current entitlements; excludes revoked, upgraded and consumable transactions and requires a matching verified subscribed or grace-period status for auto-renewable subscriptions |
| `iap.Updates` | None | `Transactions` combining verified unfinished transactions and up to 100 recent verified StoreKit updates observed in this process; excludes matching subscription transactions with unknown renewal state |
| `iap.Finish` | `TransactionID` (decimal string) | Empty result; finishes a matching verified unfinished transaction, or does nothing if none remains. Fails if StoreKit still lists the transaction as unfinished after finishing it |
| `iap.SubscriptionStatus` | `ProductID` of an auto-renewable subscription | `Subscriptions` for the product's group, including renewal state, auto-renewal flag and verified transaction; the transaction may identify another tier |
| `iap.Sync` | None | Empty result; asks the App Store to sync purchases, after which the app should re-read entitlements |

Each StoreKit transaction in `Purchase`, `Entitlements`, `Updates` and
`SubscriptionStatus` may carry `JWSRepresentation`, the StoreKit 2 signed
transaction JWS. See [Transaction JWS](#transaction-jws) before using it.

Show StoreKit's `DisplayPrice` rather than formatting or hardcoding prices.
Initiate purchases and restore only from user actions; restore can prompt for
App Store authentication. Never grant access for a pending purchase. Refresh
entitlements at launch, on return to the app and after purchase or restore;
consult expiration and renewal state as appropriate for the product.

The native host listens to `Transaction.updates` at startup. `Updates` is a
non-destructive snapshot, not a stream to Go. Poll when you need to reconcile
access or delivery; observations can repeat. The recent cache is not persistent
or a record of every App Store event. Unfinished transactions survive relaunch.
Treat updates as reconciliation signals, not proof of access. An unknown
subscription status is not an entitlement, including while Ask to Buy awaits
approval in StoreKit testing.
Deduplicate fulfillment by transaction ID, account for revocations/upgrades,
and call `Finish` only **after** durably delivering the purchase. StoreKit
verifies transactions on the device before the adapter reports them. Go does
not verify them again. The adapter does not send app receipts, and nothing here
replaces app-specific server-side validation and App Store Server
Notifications.

### Transaction JWS

`Transaction.JWSRepresentation` is the StoreKit 2 transaction JWS string. It
is opaque and **unverified** in Go. `device/iap` checks only its length. It
does not check the signature or the `x5c` certificate chain, and it does not
check that the payload's `transactionId`, `productId` or `bundleId` match the
other `Transaction` fields. A JWS that reaches Go is not proof of purchase.

- Do not decode the payload on the device and grant access from its claims.
- Send the JWS to the app's server and verify it there before trusting it:
  the App Store signature and certificate chain, the bundle ID, the
  environment and the transaction ID.
- Do not log the JWS, and do not persist it on the device beyond delivering
  it to the server.

The field is empty when StoreKit gives no JWS. It is also empty when the JWS
is longer than `iap.MaxJWSRepresentationBytes` (16,384 bytes): the UIKit
adapter and the Go runtime clear that one field and keep the transaction and
the rest of the result, so a completed purchase still settles. The server can
look up the transaction by ID with the App Store Server API instead. Play
transactions never carry a JWS.

### Demo and simulator acceptance

The Go demo exercises the same service path as a UIKit app. Build it and run
the UI suite on a dedicated booted simulator. The test runner installs the
app and loads the local StoreKit configuration through `SKTestSession`. The
tests reset local transactions and must not run in parallel.

```sh
export GOWORK=off
out="$PWD/dist/storefront"
device="<booted simulator UDID>"
go run ./cmd/gofastr-native build --platform ios-sim --renderer native \
  --pkg ./examples/storefront/storefrontnative --id dev.gofastr.storefront \
  --name "StoreKit Demo" --out "$out"
bash examples/storefront/uitests/run.sh "$device" "$out/Storefrontnative.app" "$out/ui-tests"
```

A simulator `.app` zip can be extracted and installed with `simctl install`
instead of rebuilding. A standalone launch does not activate the local store:
run the suite above to exercise local transactions without App Store Connect.

With Xcode 26.6 on an iOS 18.5 simulator, the three UI tests passed:
purchase, finish and restore; finishing two purchases one at a time, with
Updates empty afterward and again after a relaunch; and an approved Ask to Buy
subscription. On an iOS 26.5 simulator with the same Xcode, catalog lookup
returned no products. An earlier run on iOS 27 that mixed an Xcode 26.6 app
build with the Xcode 27 StoreKit runner reported Finish as done while both
transactions stayed unfinished after relaunch; Finish now fails in that case.
Physical devices, Sandbox and real billing: **NOT RUN**.

Some iOS simulator runtimes reject StoreKit test configuration from the
command line (`SKInternalErrorDomain Code=3`, Apple Feedback FB22237318).
If catalog lookup returns no products and the test log shows this setup error,
use a runtime that supports CLI StoreKit testing rather than signing in to
the App Store.

Before distributing to devices, the app owner must enable In-App Purchase for
the App ID, configure matching products and subscription groups in App Store
Connect, complete the applicable agreements, tax and banking setup, and approve
signing, provisioning and TestFlight/App Store submission. Local simulator
tests do not verify Sandbox, TestFlight, real billing or hardware behavior.

## Android Google Play Billing

Play Billing is opt-in for the native Android renderer. The pinned Google Play
Billing Library is **9.2.1**. It requires Android API 23. The app still has a
minimum runtime of API 24. AndroidX Core 1.15.0 requires compilation with Android
SDK API 35 or newer. [Play Billing release notes](https://developer.android.com/google/play/billing/release-notes)

### Build an Android app

Get the app's Base64 RSA **licensing public key** from Play Console. Use it in a
local configuration file with the product IDs for non-consumable one-time
products (`nonConsumables`), consumable one-time products (`consumables`),
auto-renewable subscriptions (`subscriptions`), or any combination (1 to 100
unique IDs combined across all sections). Configure each one-time product with
one standard buy option and quantity one, and configure each subscription
product with an auto-renewing base plan (`INFINITE_RECURRING`). If a
subscription product exposes multiple eligible base plans, the adapter
deterministically selects the base plan with the lowest `basePlanId`. Keep
rental, pre-order, prepaid, installment and alternative purchase options out of
this catalog.

```json
{
  "licenseKey": "<Google Play licensing public key>",
  "nonConsumables": ["example.unlock"],
  "consumables": ["example.coins"],
  "subscriptions": ["example.monthly"]
}
```

```sh
export GOWORK=off
go run ./cmd/gofastr-native play-billing-libraries --out dist/play-billing --accept-licenses
go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg ./path/to/app --id com.example.app \
  --play-billing-config play-billing.json --play-billing-libraries dist/play-billing
```

The download command verifies pinned SHA-256 hashes. The build uses the local
artifacts and checks their hashes again. Google's Maven metadata lists the
Android SDK License for Billing and several Google supporting libraries.
The dependency set also includes
open-source AndroidX, Kotlin, Guava and other libraries under their respective
terms. The repo ships the adapter source. The opt-in build bundles the
vendor artifacts and retains supplied notices from the packaged dependencies under
`assets/play-billing/`. Review the applicable terms before downloading and
distributing the app. [Google Maven](https://maven.google.com/web/index.html#com.android.billingclient:billing:9.2.1) · [Android SDK License](https://developer.android.com/studio/terms)

Opting in packages the SDK, adds `com.android.vending.BILLING` and includes
the SDK's activity and visibility declarations. Supporting libraries add
network-status access and an app-scoped receiver permission. Default Android APKs omit
the SDK and its permission. The opt-in app needs the Google Play Store billing
service and a Play Store version that supports product details. If the service
is absent at startup, `iap/v1` is unavailable. A device with the service can
still return an error if its account or storefront cannot complete a request.

### Operations and delivery

| Operation | Google Play behavior |
| --- | --- |
| `iap.Products` | Queries requested IDs as `INAPP` or `SUBS` according to their catalog section. Maps `nonConsumables` to `iap.NonConsumable`, `consumables` to `iap.Consumable`, and `subscriptions` to `iap.AutoRenewable` using the selected base plan's recurring `DisplayPrice`. Products without an eligible offer are omitted. |
| `iap.Purchase` | Queries the selected product's configured type. Checkout requires an explicit action from the current foreground screen. A pause, host stop, or screen change ends an unlaunched action's authorization and closes its billing connection immediately (`EffectCancelled`). Checkout that has already opened can still settle while Play's payment sheet is active. Subscription checkout requires the selected base plan's validated `offerToken`. A verified purchase returns `iap.Purchased` with a transaction (`nonConsumable`, `consumable`, or `autoRenewable`). A pending payment returns `iap.Pending` without a transaction. Play checkout cancellation returns `EffectCancelled`. |
| `iap.Entitlements` | Queries owned `INAPP` and `SUBS` purchases for the current Play account. Returns locally verified completed `nonConsumable` and `autoRenewable` transactions from the configured catalog. Consumables, pending purchases, and unlisted purchases are omitted. If a required query fails, the operation fails without returning partial entitlements. |
| `iap.Updates` | Queries current Play ownership across configured product types and returns a non-destructive snapshot of verified unfinished purchases: all unconsumed `consumable` purchases plus unacknowledged `nonConsumable` and `autoRenewable` purchases. Pending, already-acknowledged, and unlisted purchases are omitted. |
| `iap.SubscriptionStatus` | Queries active `SUBS` purchases for a `ProductID` listed under `subscriptions`. Verified active `PURCHASED` subscriptions return `State: iap.Subscribed` with `AutoRenews` from Play's `Purchase.Product.isAutoRenewing()` and a verified `autoRenewable` transaction. One-time, pending, unowned, expired, or unlisted products return an empty `Subscriptions` list. |
| `iap.Finish` | After the app confirms durable delivery, looks up the verified completed purchase across the configured product types. For `consumable` purchases, calls `BillingClient.consumeAsync` so Play fulfills acknowledgement and allows repurchase; `ITEM_NOT_OWNED` and repeated `Finish` calls for an already-consumed transaction in the same session settle idempotently as completed. For `nonConsumable` and `autoRenewable` purchases, calls `BillingClient.acknowledgePurchase` once (an already acknowledged purchase succeeds without another acknowledgement). Pending or unmatched transactions fail without acknowledging or consuming. |

Use `Entitlements` and `Updates` on launch, on return to the app, and when the
outcome of a checkout is uncertain. A pending payment may complete while the app
is closed, and an unconsumed consumable or unacknowledged purchase remains in
`Updates` until `Finish` succeeds. Query again before offering another purchase.
An already-owned response directs the app to reconcile owned purchases or
unfinished updates (and finish any unconsumed consumable before repurchasing).
An expired or cancelled pending purchase can disappear from the query. Play does
not supply a separate cancellation history through this query.

Each billing client enables `enableAutoServiceReconnection()`, and the adapter
performs a bounded reconnect retry on `SERVICE_DISCONNECTED` for non-launched
connection, query, ownership-confirmation, acknowledgement, and consumption
steps without ever re-launching `launchBillingFlow`. Activity destroy closes any
active billing connection and drops late callbacks.

The adapter checks completed purchases against the app package, configured
product, single item quantity and Play signature (and rejects auto-renewing
records on `INAPP` queries). Purchase callbacks also require matching current
ownership and product type before returning a purchased transaction.
Treat purchase observations as repeatable. Use the transaction ID to make
delivery idempotent. Play uses an opaque, package-scoped `play_` ID derived
from the purchase token. The token, signed purchase JSON and signature stay
inside the native provider. StoreKit continues to use decimal transaction IDs.

#### Differences from StoreKit 2

- Google Play's client Billing Library only exposes currently active `SUBS`
  purchases (`PURCHASED` or `PENDING`) and `Purchase.Product.isAutoRenewing()`.
  `SubscriptionStatus` therefore reports locally verified active subscriptions
  as `iap.Subscribed` (with `AutoRenews` true when renewing and false when
  cancelled-until-period-end), and returns an empty list when no active verified
  subscription is present.
- Unlike StoreKit 2, Play's client Billing Library does **not** locally
  distinguish `iap.BillingRetry`, `iap.GracePeriod`, `iap.Expired`, or
  `iap.Revoked`, and does not provide local expiration or revocation timestamps
  (`ExpiresAt` and `RevokedAt` remain `0` on `play_` transactions). Distinguishing
  grace periods, account hold, billing retry, expiration, refunds, and
  revocations requires server-side verification through the Google Play
  Developer API and Real-time Developer Notifications (RTDN).
- On Android, `Updates` reports currently unfinished Play purchases (unconsumed
  consumables and unacknowledged non-consumables/subscriptions) queried from
  Google Play rather than a stream of historical renewals or revocations.
- StoreKit 2's `SubscriptionStatus` returns statuses across the product's
  subscription group; Play's `SubscriptionStatus` matches the requested
  subscription `ProductID`.

Grant access only after checking that the purchase belongs to the intended app
user and fulfils the intended product. The app owns its durable entitlement or
consumable fulfillment record and must call `Finish` only after that record is
committed. Play starts its three-day acknowledgement window when the payment
completes. Treat local signature verification as a client-side check. Account
binding, verification through the Play Developer API and server-side monitoring
of refunds, grace periods, billing retries and revocations need a separate
integration. [Google Play purchase processing](https://developer.android.com/google/play/billing/integrate) · [Play billing security](https://developer.android.com/google/play/billing/security)

Android supports the six operations above (`products`, `purchase`,
`entitlements`, `updates`, `subscriptionStatus`, and `finish`). Prepaid plans,
installment plans, and promotional offer selection are outside this adapter's
scope. `Sync` reports unsupported on Android. Track the remaining verification
work in [#112](https://github.com/DonaldMurillo/gofastr-native/issues/112).

### Android verification

The fake client and Billing Library stub tests compile
`PlayBilling.java`, `PlayPurchaseFlow.java`, and `PlayPurchaseVerifier.java`
with `--release 11` and cover provider absence, mixed `INAPP` (non-consumable
and consumable) and `SUBS` catalog lookup, deterministic base-plan `offerToken`
selection, empty or missing offer handling, checkout cancellation, pending
payment, invalid RSA signature rejection, wrong-package rejection, deferred
replies, foreground or screen changes before checkout, immediate teardown on
host stop for unlaunched purchases, settlement after checkout opens, and
bounded reconnection on `SERVICE_DISCONNECTED`. They also cover
non-consumable-only and consumables-only catalogs when `SUBS` is unavailable,
merged entitlements excluding consumables, unfinished `updates` reconciliation,
`subscriptionStatus` (`subscribed` with `autoRenews` true/false, pending,
unowned, and unknown products), idempotent `INAPP` and `SUBS` acknowledgement,
idempotent consumable `consumeAsync` (including `ITEM_NOT_OWNED` and repurchase),
and repeated callbacks. Go contract tests validate Play Billing wire payloads
through `device/iap.Request.Accept`, `nativeui` operation negotiation, and
explicit-action purchase admission.

Google Play Console test-storefront runs, emulator acceptance, physical-device
purchases, and TalkBack accessibility checks are **NOT RUN**
(`Pending real-device check`). A storefront test requires a matching Play
Console app ID, a published test catalog with one-time products (non-consumables
and consumables) and auto-renewing base plans, and a registered license tester
on a device or emulator with Google Play Store. Use the Play test payment
instruments to exercise approval, cancellation, delayed payment, renewal status,
consumption, and acknowledgement after durable delivery.
[Google Play Billing test guide](https://developer.android.com/google/play/billing/test)
