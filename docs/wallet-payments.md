# Wallet payments (`gofastr.wallet/v1`)

`extension/wallet` is a compiled service extension (`gofastr.wallet/v1`,
adapter API 2) for bounded Apple Pay and Google Pay payment flows. It lives
outside core (`nativeui/` and `render/*` are unchanged); apps explicitly select
`wallet.Definition()` with `nativeui.NewWithExtensions`.

Completing a wallet payment sheet returns an opaque payment token
(`PaymentResult.TokenJSON`) for the application's own backend or payment
service provider (PSP) to authorize and capture. **Completing the wallet sheet
is not server-side payment settlement.**

## Go contract

Register `wallet.Definition()` per application:

```go
app, err := nativeui.NewWithExtensions(
    "/checkout",
    []extension.Definition{wallet.Definition()},
    routes...,
)
```

Issue operations from an explicit action using `wallet.Service(req)` and decode
completed outcomes with `wallet.DecodeResult(&result)` in the route's
`Services` continuation:

| Operation | Purpose | Required fields | Completed result |
| --- | --- | --- | --- |
| `wallet.CanPay` (`can-pay`) | No-UI readiness check; never prompts or opens a sheet | `Environment`, `Networks` (1–6 unique) | `Ready` (`bool`), `Provider` (`google-pay`, `apple-pay`, or `none`) |
| `wallet.Pay` (`pay`) | Explicit foreground payment sheet | `Environment`, `Networks`, `MerchantName`, `CountryCode`, `CurrencyCode`, `AmountMinor`, `Gateway` (+ optional `GatewayParameters`, `LineItems`, `TimeoutMillis`) | `Payment` (`Provider`, `TokenJSON`, `Network`, optional `Last4`) |

### Monetary, field, and sensitive-result bounds

- **Integer minor units only**: `AmountMinor` is strictly `int64` in
  `1..999_999_999_99`. Floating-point currency values are rejected. Optional
  `LineItems` (up to 16) accept non-zero `int64` minor units in
  `[-999_999_999_99, 999_999_999_99]` (negative values permit discounts) with
  plain UTF-8 labels of 1–96 bytes.
- **Strict ISO codes & explicit environment**: `CurrencyCode` matches
  `^[A-Z]{3}$`, `CountryCode` matches `^[A-Z]{2}$`, and `Environment` must be
  explicitly set to `test` or `production` (no silent default).
- **Bounded networks & gateway config**: `Networks` accepts 1–6 unique values
  from `visa`, `mastercard`, `amex`, `discover`, `jcb`, `interac`. `Gateway` is
  a 1–64 byte safe token; `GatewayParameters` holds up to 8 entries (1–64 byte
  safe keys, 1–256 byte plain UTF-8 values). `TimeoutMillis` defaults to
  `60000` on `pay` and is bounded to `1..120000`.
- **Sensitive-result protection**: `PaymentResult.TokenJSON` must be a valid
  JSON object of 1–32,768 UTF-8 bytes, `PaymentResult.Network` must belong to
  the request's `Networks`, and optional `Last4` must match `^[0-9]{4}$`. All
  validation errors are fixed, non-sensitive messages that never include raw
  `TokenJSON`, card digits, or gateway secrets. `Result.Redacted()`,
  `PaymentResult.Redacted()`, `Request.Redacted()`, and their `String()` /
  `GoString()` methods mask sensitive fields.

## Native Android Google Pay adapter

`extension/wallet` bundles zero-dependency Java sources targeting Android SDK
API 24+ (`WalletPolicy.java` and `GofastrWallet.java`):

- **Injectable provider seam**: Core does not link Google Play Services. Apps
  linking Google Play Services Wallet (`PaymentsClient`) bind their Google Pay
  sheet implementation via `GofastrWallet.installProvider(provider)` before
  startup.
- **No-UI capability discovery**: `GofastrWallet.capabilities` and
  `supportedOperations` report `available` with `["can-pay", "pay"]` only when
  a provider is installed and `provider.isSupported(activity)` returns `true`;
  otherwise they report `unavailable` with no operations. Discovery never shows
  UI or prompts.
- **Outcome mapping & cleanup**: User dismissal settles as `cancelled`,
  missing/unsupported providers settle as `unsupported`, malformed/oversized or
  disallowed-network tokens settle as `failed` with a fixed non-sensitive
  message, and valid tokens settle as `completed`. `WalletPolicy` enforces
  single-settlement, concurrent-request refusal, deadline timeouts, late
  callback suppression, sensitive `char[]` buffer zeroing, and cancellation on
  pause, owner loss, and disposal.

## Verification status

- Go contract, request/result bounds, redaction, non-sensitive error checks,
  `extensiontest.Check`, `extensionlint.Static`, and `nativeuitest` end-to-end
  admission: passed (`GOWORK=off go test -count=1 ./extension/wallet/...`).
- Pure-JVM tests of unmodified `WalletPolicy.java` (`WalletPolicyTest.java`):
  passed (`javac --release 11` and `java`).
- Compilation of unmodified `GofastrWallet.java` and `WalletPolicy.java`
  against the Android SDK (`android.jar`) and adapter API 2: passed
  (`GOWORK=off go run ./cmd/gofastr-native extension check --pkg ./extension/wallet --java`).
- Android emulator runtime checks: **NOT RUN**.
- Google Pay test-environment payment sheet runs: **NOT RUN**.
- Apple Pay iOS simulator and physical device runs: **NOT RUN**.
- Physical device and TalkBack accessibility checks: **NOT RUN**.
