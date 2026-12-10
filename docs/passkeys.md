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
`passkeys/v1` is advertised as `available` with `["create", "sign-in"]` on
Android 14 (API 34) and newer when `android.credentials.CredentialManager` is
present; older Android versions and other renderers report it as unavailable.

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
- Native Android maps provider exceptions to generic non-sensitive messages
  (`cancelled` for user cancellation or interruption, `unsupported` when no
  provider or passkey is available, and `failed` for all other errors) without
  echoing provider exception text or credential payloads.

## Android setup (Digital Asset Links)

Native Android uses the Android 14+ platform `android.credentials.CredentialManager`
API directly with no extra build flags or external Maven dependencies.

Android verifies that your app is authorized for the relying party domain
(`rp.id` / `rpId`) using Digital Asset Links before creating or asserting a
passkey. Host `https://<rpId>/.well-known/assetlinks.json` over HTTPS with your
app's package name (`--id`) and signing certificate SHA-256 fingerprint:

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

On Android, execution requires an admitted foreground screen action. Leaving
the owning screen, locking a protected screen, or destroying the Activity
cancels the active `CancellationSignal` immediately and settles once on the
main thread (or drops settlement on teardown).

## Checks and acceptance

- Go unit tests cover `device/passkeys` request and result validation,
  `nativeui` capability/operation admission, non-committing action and
  continuation guards, and sensitive-payload stripping across traces, errors,
  and replay records.
- Controlled JVM tests and Android SDK compilation checks cover
  `Passkeys.java` discovery (API 33 vs API 34+), `create` and `sign-in` bundle
  contracts, exception mapping, `CancellationSignal` lifecycle, `Services`
  admission gating, and legacy-hello compatibility.
- Android 14+ device/emulator Credential Manager UI, Digital Asset Links
  verification against a live relying party, and TalkBack checks: **NOT RUN**.
