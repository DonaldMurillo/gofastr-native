# Opening web URLs and receiving Universal Links on iOS

## Hand off a web URL

A user action can return a `nativeui.Result` containing a `ServiceRequest`
with an ID and `OpenURL: &links.Open{URL: "https://example.org/help"}`
from `device/links`. Register a matching `ServiceRespond` on the Go route.
The native UIKit renderer advertises `nativeui.CapabilityOpenURL`
(`open-url/v1`). This service takes an absolute HTTP(S) URL of at most 2048
UTF-8 bytes without credentials. Use punycode for internationalized hosts.

UIKit hands the link to the system with `UIApplication.open`. The OS chooses
the browser or another app. The completion handler supplies the outcome
returned to Go. `completed` means iOS accepted the URL. `failed` means the
URL was invalid or iOS reported failure. Page loading happens in the receiving
app. Use the [in-app browser](../render/ios/docs/services.md#in-app-browser)
for a Safari view or Go navigation to open a local screen directly.

## Associate your site

Universal Links require a signed app and a file served by each associated
domain. Enable **Associated Domains** on the explicit App ID in Apple
Developer and regenerate the app's provisioning profile. Use a development
profile for a debug build or an ad hoc distribution profile for a release
build. See [iOS signing setup](release.md#iphone---platform-ios-device).

Supply the exact lowercase DNS hostnames. The build takes ASCII or punycode
names without wildcards, paths or ports. It claims `applinks:<host>` in the
main app's signed `com.apple.developer.associated-domains` entitlement.

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-device --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --id dev.example.linksdemo \
  --team-id ABCDE12345 --sign-identity 'Apple Development: Your Name' \
  --provisioning-profile /path/to/LinkDemo.mobileprovision \
  --app-link-hosts links.example.org --url-scheme gofastr-links-demo
```

On each configured host, serve
`https://<host>/.well-known/apple-app-site-association` with a valid HTTPS
certificate, `Content-Type: application/json`, and no redirects or filename
extension. Use the app's signed `application-identifier` for `appIDs`. It
combines the App ID prefix from the profile with the app's bundle ID. For
the demo's registered `/features/links` route, use the following association file.

```json
{
  "applinks": {
    "details": [
      {
        "appIDs": ["ABCDE12345.dev.example.linksdemo"],
        "components": [{"/": "/features/links"}]
      }
    ]
  }
}
```

iOS uses Apple's Associated Domains CDN and may take time to pick up
association changes. Check the signed app with
`codesign -d --entitlements - /path/to/LinkDemo.app`. The `ios-sim` build
also packages the host entries for SDK checks.
[Apple's Associated Domains guide](https://developer.apple.com/documentation/xcode/supporting-associated-domains)

## How links reach Go

The generated scene delegate forwards browsing-web activities from connection
options at startup and from the continuation callback while running. The
renderer checks the exact configured host and standard HTTP(S) port, ignores
fragments, and passes the escaped path and query to the same guarded route
entry used by custom schemes. Go checks that the route exists before opening
it. A rejected cold link leaves the app at its normal startup destination.
The warm path respects the current editor's navigation guards.
`--url-scheme` can be configured independently. Treat all incoming path and
query values as untrusted and enforce authorization in Go route handlers.
[Apple's Universal Links handling guide](https://developer.apple.com/documentation/xcode/supporting-universal-links-in-your-app)

## Device acceptance

On a provisioned iPhone with a published association, tap
`https://links.example.org/features/links?source=external` from another app
with the demo stopped, then while the demo is already running. Check that
**Web links** displays `external` both times. Try an unassociated host and a
path excluded by the association. For the Go route rejection check, use a test
association that also covers a path the Go app never registers and confirm that
the app's current screen stays in place or normal startup completes. Use the
demo's **Open Universal Links guide** action to check external handoff.

Executable contracts cover the typed request, both completion outcomes, the
host allowlist and the Go route admission boundary. Association verification,
iOS scene delivery, and handoff on a running device are **NOT RUN**.
