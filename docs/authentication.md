# Native sign-in with Apple and OAuth

The native UIKit renderer supports Sign in with Apple via
`ASAuthorizationController` and browser-based OAuth authorization code flows
via `ASWebAuthenticationSession`. Choose the operation with
`device/authentication.Request` in a `nativeui.ServiceRequest.Authentication`.
The renderer advertises `CapabilitySignInWithApple` and
`CapabilityOAuthWebLogin` separately. Native Android supports OAuth through
Custom Tabs when the app configures a callback. Both capabilities are unavailable
in WebView.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "sign-in",
    Authentication: &authentication.Request{
        Operation: authentication.Apple,
        Nonce:     appleNonceForThisAttempt,
    },
}}, nil
```

Register a `Route.Services["sign-in"]` continuation to consume the outcome.
`cancelled`, `failed` and `unsupported` never carry credentials. On
`completed`, Apple returns an authorization code, identity token and Apple
user identifier; validate the token and nonce on your backend, with the
expected issuer, audience and expiry, before establishing an app session.
Generate a fresh nonce for each attempt. This API sends the nonce supplied
by your app as-is. It does not request name or email scopes.

For OAuth, supply `Operation: authentication.OAuth`, an HTTPS
`AuthorizationURL` with an ASCII or punycode host on Android, a custom-scheme
`RedirectURI`, and a fresh unpredictable `State`. Build the URL with the
provider's client ID, exact redirect URI, `response_type=code`, the same state,
and an S256 PKCE challenge. Keep the original PKCE verifier for the exchange.
The adapter validates the callback scheme, host, path and
state, and returns only the authorization code and state. It does not
exchange tokens, support implicit flows or HTTPS callbacks, or assume a
provider-specific login endpoint. On iOS, set `PreferEphemeralSession` to
request a browser session without sharing the user's normal browser cookies.

Treat these results as sensitive. Do not put credentials in screen state,
announcements, routes or logs. A completed service means the OS returned
authorization material, not that the user is signed in to your app.

## Developer account and provider setup

- Enable **Sign in with Apple** on the app's explicit App ID in the
  [Apple Developer portal](https://developer.apple.com/account/resources/identifiers/list),
  regenerate the provisioning profile, and build the native iOS app with
  `--sign-in-with-apple`. The device signer rejects profiles without
  `com.apple.developer.applesignin = [Default]`. With your own native host,
  add the capability in Xcode and set `GofastrSignInWithApple` to `true` in
  the app's Info.plist.
- Register the public native client and exact callback URI with the OAuth
  provider, and use an application-specific reverse-DNS scheme. The system
  session handles the OAuth callback; do not forward it as an app navigation
  route. Never bundle a confidential OAuth client secret.
- Verify successful Apple authorization on a provisioned iPhone and
  successful OAuth sign-in against the configured provider before release.

## Android OAuth setup

Build with `--android-oauth-redirect-uri` and use that exact URI as the OAuth
request's `RedirectURI` and the provider's registered redirect. Use a dedicated
lowercase scheme, a lowercase host, and a literal path, for example
`com.example.myapp.oauth://signin/callback`. Use a different scheme for
`--url-scheme`. The callback URI allows ASCII letters, digits, `.`, `_`, `~`,
and `-` in path segments. Use unescaped segments and omit the port, query and
fragment in the registered URI.

The generated manifest gives the callback its own exported activity with a
scheme, host and path filter. The receiver checks the full route and state
again before sending the Go continuation the authorization code and state.
Another app can claim the custom scheme. Use a provider that enforces S256 PKCE
when exchanging the code. Before opening the tab, the Android renderer checks
that the URL requests a code with an S256 challenge and that its state and
redirect URI match the request.
Malformed redirects, duplicate query parameters and callbacks from an earlier
attempt are ignored. The receiver exits without opening an app screen.
See [Android intent data matching](https://developer.android.com/guide/topics/manifest/data-element).

The renderer advertises `oauth` under `oauth-web-login/v1` when the callback
is configured and an installed browser supports HTTPS Custom Tabs. Query this
with `nativeui.RendererContract(ctx)` and
`contract.OperationSupport(nativeui.CapabilityOAuthWebLogin, string(authentication.OAuth))`.
Each request checks the provider again. A missing provider or a request for
`PreferEphemeralSession` returns `unsupported`. The selected browser manages
cookies and sign-in data.

Start sign-in from an action on the visible screen. If the app pauses before
launch, the request is cancelled. Once the tab opens, the attempt can return
to the same editor while that activity lives. Closing the tab without a valid
callback or pressing Back in the host while the tab is pending cancels the
attempt. Activity teardown abandons the attempt. Drafts follow the editor's
normal checkpoint and privacy policy.

Build the device-features example with its placeholder OAuth configuration to
try opening and closing a Custom Tab from **Native sign-in**. Its authorization
URL uses a reserved example domain. Use your own registered client and callback
for a provider acceptance test.

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --id dev.gofastr.features \
  --android-oauth-redirect-uri dev.gofastr.features.oauth://signin/callback \
  --out dist/mobile/android-oauth
```

## Simulator demo

The shared device-features example has a **Native sign-in** screen. It
uses a reserved example domain rather than an OAuth provider. For ad hoc
simulator builds, `--sign-in-with-apple` enables the Apple API call but
does not add the restricted device entitlement; expect failure or
cancellation, not a successful login. Do not enter account credentials in
the demo.
On an English-language simulator without an Apple Account:

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --sign-in-with-apple \
  --id dev.gofastr.features --url-scheme dev.gofastr.features --out dist/auth-ios
xcrun simctl install "$SIMULATOR_UDID" dist/auth-ios/Featuresnative.app
xcodebuild test -project examples/devicefeatures/ios-ui-tests/AuthUITests.xcodeproj \
  -scheme AuthUITests -destination "platform=iOS Simulator,id=$SIMULATOR_UDID" \
  -parallel-testing-enabled NO
ditto -c -k --keepParent dist/auth-ios/Featuresnative.app dist/auth-ios/Featuresnative-simulator.zip
```

Unzip the simulator artifact and install its `.app` with `xcrun simctl
install`. The build targets the simulator host's processor architecture
and is not an iPhone-installable distribution build.
