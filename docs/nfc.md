# NFC NDEF tag reading and writing

`device/nfc` defines a bounded, foreground-only contract for reading and writing
NDEF records on a single NFC tag. It is advertised under
`nativeui.CapabilityNFC` (`nfc/v1`) with the separately discoverable operations
`nfc.ReadNDEF` (`read-ndef`) and `nfc.WriteNDEF` (`write-ndef`).

## Availability and build opt-in

NFC tag reading and writing are disabled by default.

On native Android, opt in with `--android-nfc`:

```sh
gofastr-native build --platform android-emu --renderer native --android-nfc --pkg ./path/to/app --out dist/android-nfc
```

The Android opt-in adds `android.permission.NFC` and
`<uses-feature android:name="android.hardware.nfc" android:required="false" />`
to the generated manifest so devices without NFC hardware can still install the
app.

On native iOS (UIKit), opt in with `--ios-nfc` and a plain, nonempty
`--ios-nfc-usage` string (at most 512 UTF-8 bytes):

```sh
gofastr-native build --platform ios-device --renderer native \
  --ios-nfc --ios-nfc-usage "Read and write NDEF badges when you tap a tag." \
  --pkg ./path/to/app --out dist/ios-nfc
```

The iOS opt-in writes `GofastrNFC` (`true`) and `NFCReaderUsageDescription` into
`Info.plist`, weak-links `CoreNFC`, and adds the Near Field Communication Tag
Reading entitlement (`com.apple.developer.nfc.readersession.formats` =
`["TAG"]`, which covers NDEF reads and writes; App Store Connect rejects the older
`NDEF` value). Physical device builds (`--platform ios-device`) require an
explicit App ID whose provisioning profile grants `TAG` under
`com.apple.developer.nfc.readersession.formats`. Custom hosts embedding the
UIKit renderer directly must configure the same `Info.plist` keys and
entitlement.

Check `contract.OperationSupport(nativeui.CapabilityNFC, nfc.ReadNDEF)` before
offering a tag-reading action, and
`contract.OperationSupport(nativeui.CapabilityNFC, nfc.WriteNDEF)` before
offering a tag-writing action. Android advertises `nfc/v1` (`available`) with
`read-ndef` and `write-ndef` only when the build opts in and the device reports
NFC hardware (`PackageManager.FEATURE_NFC` and
`NfcAdapter.getDefaultAdapter(activity) != null`). UIKit advertises `nfc/v1`
(`available`) with `read-ndef` and `write-ndef` only when the build opts in with
nonempty `NFCReaderUsageDescription`, any embedded provisioning profile grants
`TAG`, and `NFCNDEFReaderSession.readingAvailable` is true; Mac Catalyst, iOS
Simulator, iPad, iPhones without NFC hardware, iOS WKWebView hosts, and builds
without the opt-in or entitlement report `nfc/v1` as `unavailable` and refuse
requests as `unsupported`. If an older Go runtime rejects `write-ndef`, both
Android and UIKit strip only `write-ndef` during `hello` negotiation and keep
`read-ndef` advertised. Capability discovery never prompts the user and does not
require NFC to be switched on in system settings.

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

Read bounds and defaults:

- `Operation` must be `nfc.ReadNDEF` (`"read-ndef"`).
- `TimeoutMillis`: default `10000` (10 seconds), maximum `30000` (30 seconds).
- `MaxRecords`: default and maximum `16`.
- `MaxRecordBytes`: default and maximum `4096` bytes per record.
- `Records` must be empty on read requests.
- Combined payload across all records in one tag read is capped at 16 KiB
  (`nfc.MaxTotalPayloadBytes`).

## Requesting a tag write

Return a `nativeui.ServiceRequest` with `Operation: nfc.WriteNDEF` from an
explicit, non-committing screen action that preserves the screen and editor:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "write-badge",
    NFC: &nfc.Request{
        Operation:     nfc.WriteNDEF,
        TimeoutMillis: 10000,
        Records: []nfc.Record{
            {Kind: nfc.RecordText, Language: "en", Text: "Badge 42"},
            {Kind: nfc.RecordURI, URI: "https://example.com/badges/42"},
        },
    },
}}, nil
```

Write bounds and rules:

- `Operation` must be `nfc.WriteNDEF` (`"write-ndef"`).
- `TimeoutMillis`: default `10000` (10 seconds), maximum `30000` (30 seconds).
- `MaxRecords` and `MaxRecordBytes` must be zero on write requests.
- `Records`: between 1 and `16` (`nfc.MaxRecordsLimit`) records.
- Supported write record kinds:
  - `text`: UTF-8 `Text` (no NUL bytes, up to 4096 bytes) and optional short
    ASCII/BCP-47 `Language` code (up to 63 bytes).
  - `uri`: non-empty UTF-8 `URI` without spaces or control characters (up to
    4096 bytes), encoded with the NFC Forum URI prefix table.
  - `mime`: valid ASCII `type/subtype` `MIMEType` (up to 255 bytes) and optional
    binary `Payload` (up to 4096 bytes).
  - `external`: valid `<domain>:<type>` `External` name (up to 255 bytes) and
    optional binary `Payload` (up to 4096 bytes).
  - `unknown` and unrecognized record kinds are rejected on write.
- Combined payload across all written records is capped at 16 KiB
  (`nfc.MaxTotalPayloadBytes`), and encoded message bytes are capped at 24 KiB
  (`nfc.MaxEncodedMessageBytes`).
- Writes are non-destructive standard NDEF writes and never lock tags or mark
  them permanently read-only.

Requests from committing actions, continuations, file drops, or results that
save or clear a draft are rejected. Write payloads are withheld from unadmitted
`action` replies until `complete` admits the service. Only one NFC session can
run at a time.

## Decoded read result

A `completed` `ServiceResult` for `read-ndef` carries `NFC *nfc.Result`:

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

## Write result

A `completed` `ServiceResult` for `write-ndef` carries `NFC *nfc.Result`:

- `TagID` (optional): the same opaque, process-scoped identifier format
  (`nfc-<32 hex chars>`) when the tag supplies an ID.
- `RecordCount`: the exact number of NDEF records written, verified against
  `len(request.Records)`.
- `BytesWritten`: positive serialized NDEF message length in bytes (at most
  `nfc.MaxEncodedMessageBytes`).
- `Formatted`: `true` when an unformatted `NdefFormatable` tag was formatted to
  hold the NDEF message, or `false` when writing to an already NDEF-formatted
  tag.

Unknown JSON fields on `nfc.Result` and `nfc.Record` are rejected during
decoding.

## Lifecycle and outcomes

Android enables foreground reader mode (`NfcAdapter.enableReaderMode`) only while
the owning screen and Activity are in the foreground and always calls
`NfcAdapter.disableReaderMode` on completion, timeout, Back, Cancel, screen
departure, `onPause`, `onStop`, or `onDestroy`.
For `write-ndef`, Android checks `Ndef.isWritable()` and `Ndef.getMaxSize()`
before connecting to existing NDEF tags so read-only or undersized tags fail
without writing, falls back to `NdefFormatable.format(message)` for unformatted
NDEF-formatable tags, and returns `unsupported` when a tag supports neither
`Ndef` nor `NdefFormatable`.
Callbacks delivered after the request ends skip tag I/O.
If a callback is already handling a tag, Android disables reader mode and
dismisses the dialog immediately, skips subsequent `connect()`, `getNdefMessage()`,
`writeNdefMessage()`, or `format()` calls after retirement, and delivers the
cancellation result once that callback has closed the tag connection.

iOS (UIKit) releases active screen overrides (keep-awake, orientation,
status-bar, brightness) and presents CoreNFC's system scan sheet via
`NFCNDEFReaderSession(delegate:queue:invalidateAfterFirstRead: false)` while
the owning screen is active in the foreground. Because `NFCNDEFTag` does not
expose a raw hardware UID, completed UIKit results omit `TagID`. Empty NDEF
tags (`NFCReaderError.ndefReaderSessionErrorZeroLengthMessage`) complete with an
empty `Records` slice. For `write-ndef`, CoreNFC does not provide an
`NdefFormatable`-equivalent API: unformatted or non-NDEF tags report
`.notSupported` and settle `unsupported`, read-only or undersized tags settle
`failed` without writing, `Formatted` is always `false`, and `writeLock` is
never called. Transient `willResignActive` while the CoreNFC sheet is presented
does not cancel the session; timeout, user cancellation, backgrounding, screen
departure, or host stop retires the flight fence, invalidates the session, skips
further tag I/O, and settles once.

Outcomes use the standard `nativeui.EffectStatus` values:

- `completed`: one tag was read or written and validated within every bound.
- `cancelled`: the operation timed out, the user cancelled (system NFC sheet,
  dialog, or Back), the owning screen changed, or the app left the foreground.
- `unsupported`: the build did not opt in, the device has no NFC hardware (for
  example Mac Catalyst, Simulator, iPad, or older iPhones), the iOS entitlement
  or usage description is missing, the renderer is WebView, or (for `write-ndef`)
  the discovered tag does not support NDEF writing (including unformatted tags on
  iOS).
- `failed`: NFC is turned off in system settings, another NFC session is already
  active, the tag is read-only or lacks sufficient capacity, the tag does not
  support NDEF on read, a tag I/O or format error occurred, or the request or
  payload was malformed or exceeded limits.
- `denied`: the platform rejected NFC access with a security error.
