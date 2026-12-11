# NFC NDEF tag reading

`device/nfc` defines a bounded, foreground-only contract for reading NDEF records
from a single NFC tag. It is advertised under `nativeui.CapabilityNFC` (`nfc/v1`)
with the separately discoverable operation `nfc.ReadNDEF` (`read-ndef`). Future
write operations can be advertised independently without changing existing apps.

## Availability and build opt-in

NFC tag reading is disabled by default. On native Android, opt in with
`--android-nfc`:

```sh
gofastr-native build --platform android-emu --renderer native --android-nfc --pkg ./path/to/app --out dist/android-nfc
```

The opt-in adds `android.permission.NFC` and
`<uses-feature android:name="android.hardware.nfc" android:required="false" />`
to the generated manifest so devices without NFC hardware can still install the
app.

Check `contract.OperationSupport(nativeui.CapabilityNFC, nfc.ReadNDEF)` before
offering a tag-reading action. Android advertises `nfc/v1` (`available`) and
`read-ndef` only when the build opts in and the device reports NFC hardware
(`PackageManager.FEATURE_NFC` and `NfcAdapter.getDefaultAdapter(activity) != null`).
Capability discovery never prompts the user and does not require NFC to be
switched on in system settings.

## Requesting a tag read

Return a `nativeui.ServiceRequest` with `NFC` from an explicit, non-committing
screen action that preserves the screen and editor, and register the matching ID
in the route's `Services` map:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "read-badge",
    NFC: &nfc.Request{
        Operation:      nfc.ReadNDEF,
        TimeoutMillis:  10000,
        MaxRecords:     16,
        MaxRecordBytes: 4096,
    },
}}, nil
```

Bounds and defaults:

- `Operation` must be `nfc.ReadNDEF` (`"read-ndef"`).
- `TimeoutMillis`: default `10000` (10 seconds), maximum `30000` (30 seconds).
- `MaxRecords`: default and maximum `16`.
- `MaxRecordBytes`: default and maximum `4096` bytes per record.
- Combined payload across all records in one tag read is capped at 16 KiB
  (`nfc.MaxTotalPayloadBytes`).

Requests from committing actions, continuations, or results that save or clear a
draft are rejected. Only one NFC read session can run at a time.

## Decoded result

A `completed` `ServiceResult` carries `NFC *nfc.Result`:

- `TagID` (optional): an opaque, process-scoped identifier (`nfc-<32 hex chars>`)
  derived with an ephemeral HMAC-SHA256 key when the tag supplies an ID. Raw
  hardware UIDs are never passed to Go and are rejected by `Request.Accept`.
- `Records`: a bounded slice of decoded NDEF records (`kind` is one of `text`,
  `uri`, `mime`, `external`, or `unknown`).
  - `text`: UTF-8 `Text` (decoded from NDEF Text RTD UTF-8 or UTF-16) and
    optional IANA `Language`.
  - `uri`: expanded `URI` from NDEF URI RTD (using the NFC Forum prefix table)
    or absolute URI records.
  - `mime`: validated `MIMEType` and bounded binary `Payload`.
  - `external`: NFC Forum `External` type name and bounded binary `Payload`.
  - `unknown`: bounded binary `Payload`.

Empty NDEF records (`TNF_EMPTY`) are skipped, and an empty NDEF message returns
an empty `Records` slice. Malformed, truncated, or oversized payloads are never
silently truncated; they fail validation and settle as `failed`.

## Lifecycle and outcomes

Android enables foreground reader mode (`NfcAdapter.enableReaderMode`) only while
the owning screen and Activity are in the foreground and always calls
`NfcAdapter.disableReaderMode` on completion, timeout, Back, Cancel, screen
departure, `onPause`, `onStop`, or `onDestroy`.
Callbacks delivered after the request ends skip tag I/O.
If a callback is already handling a tag, Android disables reader mode and
dismisses the dialog immediately. The cancellation result follows once that
callback has finished using the tag connection.

Outcomes use the standard `nativeui.EffectStatus` values:

- `completed`: one tag was read and validated within every bound.
- `cancelled`: the read timed out, the user cancelled (dialog or Back), the
  owning screen changed, or the Activity left the foreground.
- `unsupported`: the build did not opt in or the device has no NFC hardware.
- `failed`: NFC is turned off in system settings, another NFC session is already
  active, the tag does not support NDEF, a tag I/O error occurred, or the payload
  was malformed or exceeded limits.
- `denied`: Android rejected NFC access with a security error.
