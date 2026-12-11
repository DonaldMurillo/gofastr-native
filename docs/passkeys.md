# Passkeys

`device/passkeys` defines interactive WebAuthn passkey creation and sign-in
through `nativeui.ServiceRequest.Passkey`. The renderer advertises
`nativeui.CapabilityPasskeys` (`passkeys/v1`) with the `create` and `sign-in`
operations only when the platform credential manager is available.

The Go application owns challenge issuance, user handle selection, and
cryptographic verification. The native renderer passes the WebAuthn options
JSON to the OS credential manager and returns the opaque WebAuthn response JSON
without interpreting or verifying it.

## Operations and discovery

Query support from the negotiated contract before offering passkey actions:

```go
contract, ok := nativeui.RendererContract(ctx)
canCreate := ok && contract.OperationSupport(nativeui.CapabilityPasskeys, string(passkeys.Create)) == nativeui.SupportAvailable
canSignIn := ok && contract.OperationSupport(nativeui.CapabilityPasskeys, string(passkeys.SignIn)) == nativeui.SupportAvailable
```

Discovery checks OS availability without prompting the user. On native Android,
`passkeys/v1` is opt-in: it is advertised as `available` with `["create",
"sign-in"]` only when the app is built with `--android-passkeys-rp-id` on
Android 14 (API 34) and newer with `android.credentials.CredentialManager`
present. Without `--android-passkeys-rp-id`, on older Android versions, or on
other renderers, `passkeys/v1` is reported as `unavailable` with no operations.

## Initiating creation and sign-in

Start a passkey flow only from an explicit, non-committing screen action
(`Action.Commit == false`, `ServiceRequest.Commit == false`). Service
continuations cannot chain a passkey request (`invalid_request`).

```go
// Passkey creation (PublicKeyCredentialCreationOptions JSON)
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "passkey-create",
    Passkey: &passkeys.Request{
        Operation:   passkeys.Create,
        RequestJSON: creationOptionsJSON,
    },
}}, nil
```

```go
// Passkey sign-in (PublicKeyCredentialRequestOptions JSON)
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "passkey-sign-in",
    Passkey: &passkeys.Request{
        Operation:   passkeys.SignIn,
        RequestJSON: requestOptionsJSON,
    },
}}, nil
```

`passkeys.Request.Validate()` checks that `RequestJSON` is a valid JSON object
of at most 16 KiB containing:

- a non-empty unpadded base64url `challenge` decoding to at least 16 bytes;
- a valid lowercase registrable domain in `rp.id` (for `create`) or `rpId`
  (for `sign-in`) with no scheme, path, port, whitespace, or control
  characters;
- for `create`, a non-empty base64url `user.id` (1 to 64 decoded bytes) and a
  non-empty plain-text `user.name`.

## App-owned challenge issuance and verification

1. Generate a fresh, unpredictable challenge (at least 16 random bytes, encoded
   as unpadded base64url) on the relying party for every attempt and bind it to
   the pending login or registration session with a short expiry.
2. Register a `Route.Services` continuation to receive the `nativeui.ServiceResult`.
3. Only `completed` outcomes carry `ServiceResult.Passkey.ResponseJSON` (a
   bounded non-empty JSON object of at most 64 KiB). `cancelled`, `failed`,
   `unsupported`, and `denied` outcomes never include credential payloads.
4. Send `ResponseJSON` to your relying party and perform full WebAuthn
   verification — checking the exact single-use challenge, expected origin,
   relying party ID hash, user presence and verification flags, credential
   signature, and sign count — before creating or modifying an authenticated
   session. A `completed` service outcome proves only that the OS returned a
   response payload, not that the user is authenticated.

## Sensitive-result handling

Treat both `RequestJSON` (challenges and user handles) and `ResponseJSON`
(attestation and assertion payloads) as sensitive material:

- Do not place passkey requests or responses in screen text, field values,
  announcements, routes, or application logs.
- The `nativeui` runtime withholds `ServiceRequest.Passkey` from unadmitted
  `action` replies and clears retained service definitions once admitted or
  refused. `ServiceResult.Passkey` is fingerprinted by SHA-256 for idempotency
  and never retained in session replay records, trace events, inspect snapshots,
  or validation error messages.
- Android Credential Manager candidate queries contain the public-key subtype
  and the validated relying party ID. Sign-in queries also include a fixed
  placeholder challenge for provider parsers. The original options, including
  the real challenge, account details, and credential IDs, go in the full
  request bundle for the selected provider.
- Native Android maps provider exceptions to generic non-sensitive messages
  (`cancelled` for user cancellation or interruption, `unsupported` when no
  provider or passkey is available, and `failed` for all other errors) without
  echoing provider exception text or credential payloads.

## Android setup (`--android-passkeys-rp-id` and Digital Asset Links)

Native Android uses the Android 14+ platform `android.credentials.CredentialManager`
API directly with no external Maven dependencies, and enables passkeys only when
you opt in at build time with `--android-passkeys-rp-id` (one or more
comma-separated lowercase registrable domains, native renderer only):

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --id com.example.myapp \
  --android-passkeys-rp-id example.com \
  --out dist/mobile/android-passkeys
```

The configured relying party ID(s) are embedded in the generated native
`MainActivity`. Before calling Credential Manager, `Passkeys.java` parses
`rp.id` (for `create`) or `rpId` (for `sign-in`) from `RequestJSON` and refuses
any request whose relying party ID does not exactly match one of the build-time
configured domains. Without `--android-passkeys-rp-id`, the renderer advertises
`passkeys/v1` as `unavailable` with no operations and refuses execution without
calling Credential Manager.

Android and third-party credential providers also verify that your app is
authorized for the configured relying party domain using Digital Asset Links.
For `--android-passkeys-rp-id example.com`, host
`https://example.com/.well-known/assetlinks.json` over HTTPS with your app's
package name (`--id`, here `com.example.myapp`) and signing certificate SHA-256
fingerprint (and publish the same file for each additional domain if you pass a
comma-separated list):

```json
[
  {
    "relation": [
      "delegate_permission/common.handle_all_urls",
      "delegate_permission/common.get_login_creds"
    ],
    "target": {
      "namespace": "android_app",
      "package_name": "com.example.myapp",
      "sha256_cert_fingerprints": [
        "AA:BB:CC:..."
      ]
    }
  }
]
```

See [Android Digital Asset Links for passkeys](https://developer.android.com/identity/sign-in/credential-manager#add-support-dal).

On Android, execution requires an admitted foreground screen action. Pausing the
activity while the system Credential Manager sheet is displayed does not cancel
the active request because the platform owns the sheet while the activity is
paused. Leaving the owning screen, locking a protected screen, or destroying the
Activity cancels the active `CancellationSignal` immediately and settles once on
the main thread (or drops settlement on teardown).

## Checks and acceptance

- Go unit tests cover `device/passkeys` request and result validation,
  `nativeui` request validation wiring, capability/operation admission,
  non-committing action and continuation guards, and sensitive-payload stripping
  across traces, errors, first replies, and replay records.
- SDK-free CLI tests cover `--android-passkeys-rp-id` flag validation, native
  Android template generation, and inspect-profile alignment.
- Controlled JVM tests cover the activity's hello after extension discovery for
  builds with and without configured RP IDs and with Credential Manager absent.
  They also cover API-level gating, RP ID mismatch refusal, candidate query
  redaction, byte-for-byte forwarding in full request bundles, exception mapping,
  `CancellationSignal` lifecycle and stale-callback fencing, `Services`
  admission gating, and legacy-hello compatibility.
- Android 14+ device/emulator Credential Manager UI, Digital Asset Links
  verification against a live relying party, and TalkBack checks: **NOT RUN**.
