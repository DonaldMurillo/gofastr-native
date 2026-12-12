# Wallet payments (`gofastr.wallet/v1`)

`extension/wallet` is a compiled service extension (`gofastr.wallet/v1`,
adapter API 2) for bounded wallet payment flows. Apps explicitly register
`wallet.Definition(cfg)` with `nativeui.NewWithExtensions`.

UIKit uses Apple Pay through PassKit. WebView hosts settle wallet requests
as `unsupported`. On Android, the host application calls
`GofastrWallet.installProvider(config, provider)` to supply the Google Play
Services Wallet (`PaymentsClient`) integration (request building, launching
the Google Pay sheet, and returning the resulting token).

**Apple Pay completes after processor approval.** The Go continuation receives
`PaymentResult.ProcessorAuthorized == true` and no token. Do not authorize
that order again. Google Pay returns `PaymentResult.TokenJSON` for the backend
to authorize. Check capture and settlement with the processor in either case.

## Registration-time configuration

Merchant, gateway, gateway parameters, and environment (`test` or `production`)
are fixed once at application registration time via `wallet.Config` (Go) and
`WalletPolicy.ProviderConfig` (Android). Runtime requests never carry those
fields, so screen inputs or continuations cannot switch environments or
redirect encrypted payment tokens to another gateway account.

```go
walletDef, err := wallet.Definition(wallet.Config{
    Environment:  wallet.EnvironmentTest,
    MerchantName: "Acme Coffee Roasters",
    Gateway:      "example-psp",
    GatewayParameters: map[string]string{
        "gatewayMerchantId": "example_merchant_id",
    },
})
if err != nil {
    return err
}
app, err := nativeui.NewWithExtensions(
    "/checkout",
    []extension.Definition{walletDef},
    routes...,
)
```

## Go contract

Issue operations using `wallet.Service(req)` and decode completed outcomes with
`wallet.DecodeResult(&result)` in the route's `Services` continuation:

| Operation | Purpose | Admission gate | Required request fields | Completed result |
| --- | --- | --- | --- | --- |
| `wallet.CanPay` (`can-pay`) | Readiness check without prompts or a sheet | Standard service admission | `Networks` (1–6 unique) | `Ready` (`bool`), `Provider` (`apple-pay` on iOS, `google-pay` or `none` on Android) |
| `wallet.Pay` (`pay`) | Foreground payment sheet | Explicit foreground screen action only (refused from continuations, file-drop replies, deferred responses, and non-foreground contexts) | `Networks`, `CountryCode`, `CurrencyCode`, `AmountMinor` (+ optional `LineItems`, `TimeoutMillis`) | `Payment` with `Provider`, `Network` and either Apple Pay approval or a Google Pay token and optional `Last4` |

### Explicit foreground user-action gate

- **Go runtime**: `wallet.Definition` sets `RequiresExplicitAction` on
  `extension.Definition` for `pay`. `nativeui` checks it in `presentService`
  and refuses `pay` requests originating from service/file/presentation
  continuations (`record.resolves != ""`) or file-drop replies
  (`record.dropRevision != nil`) with `invalid_request`.
- UIKit checks the original action and its foreground generation immediately
  before presentation. Suspension invalidates a delayed `pay` even after
  resume. Checkout also requires an attached presenter in an active scene
  with no other presentation in progress. A stale action returns `cancelled`.
  The `can-pay` query needs no action or presenter.
- **Android renderer**: `Services.run` passes `admittedAction && foreground`
  and the initiating screen `owner` to `Extensions.ServiceFactory.perform`.
  `GofastrWallet` settles `pay` as `cancelled` without invoking the provider
  whenever `admittedForegroundAction` is `false` or the hosting `Activity` is
  finishing or destroyed. The legacy 3-argument `perform` overload also treats
  `admittedForegroundAction` as `false` so an unadmitted caller cannot bypass
  the gate.

### Monetary, ISO, line-item, and sensitive-result bounds

- **Integer minor units & ISO 4217 exponents**: `AmountMinor` is strictly
  `int64` in `1..999_999_999_99` (floating-point values are rejected).
  Go, Java and Swift validate `CurrencyCode` against an active circulating
  ISO 4217 currency table with exact minor-unit exponents (`0` for `JPY`,
  `KRW`, `VND`, `CLP`, `ISK`, etc.; `2` for `USD`, `EUR`, `GBP`, `CAD`, `AUD`,
  `CHF`, etc.; `3` for `BHD`, `JOD`, `KWD`, `OMR`, `TND`, `IQD`, `LYD`).
  Retired codes such as `ANG` and `BGN` and non-currency codes such as
  `XXX` and `XTS` are rejected.
- **Deterministic decimal formatting**: `wallet.FormatMinorAmount(amountMinor, currencyCode)`
  in Go and `WalletPolicy.formatDecimalAmount(amountMinor, currencyCode)` in
  Java format integer minor units into ASCII decimal price strings using pure
  integer math (`1299` `USD` → `"12.99"`, `500` `JPY` → `"500"`, `1500` `KWD` →
  `"1.500"`). Google Pay prices use whole numbers or exactly two fractional
  digits. All three implementations reject totals and items that would require rounding.
  Android passes the Google Pay total as `WalletPolicy.Request.decimalAmount`
  and the ISO exponent as `currencyExponent`. For example, 1510 KWD minor
  units produce `"1.51"` and exponent `3`. A total of 1501 is rejected.
  Providers can use `WalletPolicy.formatGooglePayPrice` to format display items.
  See the [Google Pay price format](https://developers.google.com/pay/api/android/reference/request-objects#TransactionInfo).
- **ISO 3166-1 alpha-2 country codes**: Go, Java and Swift validate
  `CountryCode` against the 249 officially assigned ISO 3166-1 alpha-2 country
  codes; unassigned codes such as `ZZ` and `XX` are rejected.
- **Line-item sum semantics**: Optional `LineItems` (up to 16) accept non-zero
  `int64` minor units in `[-999_999_999_99, 999_999_999_99]` (negative values
  permit discounts) with plain UTF-8 labels of 1–96 bytes. When `LineItems` are
  present, all three implementations require their `AmountMinor` values to sum exactly
  to `AmountMinor`.
- **Bounded networks & timeouts**: `Networks` accepts 1–6 unique values from
  `visa`, `mastercard`, `amex`, `discover`, `jcb`, `interac`. `TimeoutMillis`
  defaults to `60000` on `pay` and is bounded to `1..120000`.
- **Sensitive-result protection**: Google Pay's `PaymentResult.TokenJSON` must be a valid
  JSON object of 1–32,768 UTF-8 bytes, `PaymentResult.Network` must belong to
  the request's `Networks`, and optional `Last4` must match `^[0-9]{4}$`.
  **`Last4` is card data and applications should not persist it.** All
  validation errors are fixed, non-sensitive messages that never include raw
  `TokenJSON`, card digits, or gateway parameters. `Config.Redacted()`,
  `Result.Redacted()`, `PaymentResult.Redacted()`, and their `String()` /
  `GoString()` methods mask sensitive fields.

## Apple Pay on iOS

1. [Configure Apple Pay](https://developer.apple.com/documentation/xcode/configuring-apple-pay-support)
   for the host app. Register a merchant ID, arrange a payment processing
   certificate with the processor and enable Apple Pay for the app ID. The
   signed app's `com.apple.developer.in-app-payments` entitlement must include
   the merchant ID and the provisioning profile must allow it.
2. Set two string keys in the host app's `Info.plist` before signing.
   `GofastrApplePayMerchantIdentifier` is the same merchant ID, for example
   `merchant.example.shop` (up to 256 ASCII bytes, starting with `merchant.`,
   with nonempty components of letters, digits or hyphens).
   `GofastrApplePayMerchantName` is the final summary label and should match
   `Config.MerchantName` (nonblank plain text, up to 128 UTF-8 bytes).
   The adapter reads both once. The CLI compiles and registers the adapter
   but does not add these keys or the entitlement. Supply them in the
   native host build and signing configuration.
3. Configure the device and processor for [Apple Pay sandbox testing](https://developer.apple.com/apple-pay/sandbox-testing/).
   Go registration does not transmit gateway settings to PassKit.
   `EnvironmentTest` alone cannot put a device in the Apple Pay sandbox.
4. In the same Swift module as the adapter, install the authorizer on the
   main actor during startup. Bind the request to the host's current order.
   The following example assumes an asynchronous checkout client that maps
   processor responses to `GofastrWallet.Decision`.

```swift
GofastrWallet.installAuthorizer { request, reply in
    checkout.authorize(paymentData: request.paymentData,
                       network: request.network,
                       amountMinor: request.amountMinor,
                       currencyCode: request.currencyCode,
                       completion: reply)
}
```

Start work without blocking the main thread. Reply once from any queue with
`.approved` only after the processor confirms authorization, `.declined` for
a refusal, or `.failed` for an error. Use a stable order idempotency key
on the backend. A timeout or cancellation can race an authorization already
in flight. Reconcile that order with the processor before retrying.

Missing or invalid merchant settings or a device that cannot make payments
produce an `unavailable` capability and `unsupported` service outcome.
`can-pay` checks the requested networks without presenting UI. It returns
`completed` with `ready: false` when no card matches. Readiness does not
verify signing or processor setup. A `pay` with no matching card or no
installed authorizer returns `unsupported` without presenting a sheet.

PassKit receives the allowed networks, 3-D Secure capability, exact decimal
line items (including discounts) and a positive merchant total. The adapter
checks the network and validates the original `PKPaymentToken.paymentData`
as a UTF-8 JSON object of at most 32 KiB before handing it to the authorizer.
Only approval reports success to PassKit. After dismissal, `completed`
carries `apple-pay`, the network and `processorAuthorized: true`. Cancellation
during dismissal preserves that decision. The adapter requests no contacts
and returns no token or card digits to Go.

A decline returns `denied`. Closing the sheet or cancelling before approval
returns `cancelled`. Presentation failure, malformed data, processor errors
and timeout before approval return `failed`. Each of these paths answers
any pending PassKit handler with failure and ignores late processor replies.

## Native Android Google Pay provider seam

`extension/wallet` bundles zero-dependency Java sources targeting Android SDK
API 24+ (`WalletPolicy.java` and `GofastrWallet.java`):

- **Provider seam & registration lifecycle**: Core does not link Google Play
  Services. Host applications bind their Google Play Services Wallet
  (`PaymentsClient`) implementation and registration-time
  `WalletPolicy.ProviderConfig` via
  `GofastrWallet.installProvider(config, provider)`. `installProvider` is a
  process-wide registration point: call it **once before the activity starts**
  and **do not swap it while a payment is in flight**. `installProvider`
  validates `config` once and throws `IllegalArgumentException` on invalid
  configuration.
- **Provider environment check**: `GofastrWallet.Provider.environment()` must
  report the environment (`"test"` or `"production"`) that its `PaymentsClient`
  is configured for. If `provider.environment()` does not match
  `config.environment`, `WalletPolicy` refuses both `can-pay` and `pay` as
  `failed` without invoking the provider.
- **Android-only provider acceptance**: On Android, `WalletPolicy` accepts only
  `google-pay` for active readiness and payment results (plus `none` for
  not-ready readiness); `apple-pay` results are rejected as `failed`.
- **No-UI capability discovery**: `GofastrWallet.capabilities` and
  `supportedOperations` report `available` with `["can-pay", "pay"]` only when
  a config and provider are installed and `provider.isSupported(activity)`
  returns `true`; otherwise they report `unavailable` with no operations.
  Discovery never shows UI or prompts.
- **Lifecycle cancellation and cleanup**. `Services.java` forwards pause,
  stop, screen owner loss, and disposal to the active extension. Pause and stop
  cancel `can-pay`. An admitted `pay` stays pending across pause and stop while
  the provider's activity is open, subject to its timeout. A finishing or
  destroyed host, loss of the initiating screen, or disposal cancels the
  request. Cancellation invokes the provider's `Cancellable` handle,
  suppresses late callbacks, and clears sensitive buffers.

## Verification status

- Go contract, registration-time config, ISO 4217 currency/exponent table and
  `FormatMinorAmount`, ISO 3166-1 alpha-2 country validation, line-item sum
  enforcement, continuation and file-drop refusal for `pay`, redaction,
  non-sensitive error checks, `extensiontest.Check`, `extensionlint.Static`,
  and `nativeuitest` end-to-end admission: passed
  (`GOWORK=off go test -count=1 ./extension/wallet/... ./nativeui ./extension/...`).
- `TestAndroidWalletPolicyJVM` runs `WalletPolicy.java` on a standard JDK.
  `TestAndroidGofastrWalletAdapterJVM` runs `GofastrWallet.java` and
  `WalletPolicy.java` with Android stubs. It copies the extension dispatch
  block from `Services.java` into a fixture, calls fixture lifecycle methods,
  and checks the renderer's lifecycle wiring in source.
- `TestAndroidWalletSDKCompilation` compiles the adapter and policy against
  the installed Android SDK and adapter API 2. It skips if the test cannot
  locate `android.jar` or `javac`. Package-level CI logs do not show whether
  this test ran or skipped.
- Android emulator runtime checks: **NOT RUN**.
- Live Google Pay test-environment payment sheet runs: **NOT RUN**.
- `TestIOSWalletSwiftPolicyAndCallbacks` uses test doubles for suspension,
  processor decisions, cancellation, timeout and late replies. It checks
  malformed tokens against the same fixtures as Go and verifies completed
  replies in Go. `TestIOSWalletSDKCompilation`
  compiles the adapter with the UIKit renderer on macOS with the iOS simulator SDK.
- Live Apple Pay sandbox, simulator and device checkout, and VoiceOver checks are **NOT RUN**.
- Physical-device and TalkBack accessibility checks: **NOT RUN**.
