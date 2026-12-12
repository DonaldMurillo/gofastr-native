# Contact picker

iOS, native Android, and Android WebView provide an explicitly initiated
contact picker through `contacts/v1`. Plain browsers report it as unavailable.
The native and WebView iOS hosts share the same service runner.

Return a `nativeui.ServiceRequest{ID: "contacts", Contacts: &contacts.Request{
Fields: []contacts.Field{contacts.Phone}}}` from an action and register a
`ServiceRespond` under that ID in the route's `Services` map.
Set `Multiple: true` for multiple selection. A completed result carries
`ServiceResult.Contacts`; cancellation carries no contact payload.

Every contact includes name fields and an opaque identifier. Optional
fields are `phone`, `email`, `postal`, and `organization`. Unknown and
duplicate fields are rejected. Only requested fields may be returned.
Selection is limited to 50 contacts (exactly one for single selection),
20 values per list, 512 UTF-8 bytes per name, identifier, organization,
label or value, and 2048 bytes per formatted postal address. Postal addresses
permit tabs and newlines; other strings reject controls. The iOS adapter
truncates content to these limits and validates before settling once.

The iOS adapter uses `CNContactPickerViewController` and returns
`CNContact.identifier` as the contact ID.
It does not request Contacts authorization and does not require
`NSContactsUsageDescription`. Selected contact data is returned to the
application. Notes announces the selected names and phone numbers and appends
one line per contact to the current draft. These lines can persist in local
draft storage. Only **Done** saves them to the note. Notes omits contact IDs.
Treat identifiers as opaque private data, not authorization to read contacts.

For a completed contact pick, a Go service responder can return
`DraftAppend: &nativeui.DraftAppend{Field: "body", Text: lines}` alongside
an announcement. The target must be a writable multiline field. On
`complete`, the runtime appends to the latest buffer, starting a new line
if needed. A renderer should apply the returned `editor.values` when the
revision still matches, even if the draft is dirty.

If newer input arrives before a reply with `draftAppended: true` can be
displayed, retry `complete` with the same request ID, the latest buffer and
revision, and `unappliedRevision` set to the reply's revision. While waiting
for **Check completion**, include the request ID and that same revision marker
on each checkpoint. Go stores the updated text with the append. Omit the
marker once the editor shows the append so later deletions remain intact. A `draft`
storage error can still return the appended text in memory. WebView closes
the picker, keeps that text editable and reports the storage failure.

## Android

Android 17 (API 37) and later use the system Contact Picker when it resolves.
Set `Multiple: true` to select up to 50 contacts. A single or multiple pick
can request any combination of phone, email, postal and organization. The
picker lists contacts with at least one of the requested data types. An empty
field list requests names only. [Android Contact Picker](https://developer.android.com/about/versions/17/features/contact-picker)

If the system session picker is unavailable, default builds (without
`--contacts`) declare no `READ_CONTACTS` permission and can pick one phone
number, email address or formatted postal address when that `ACTION_PICK`
row picker resolves. Other requests settle as `unsupported`. The phone and
email intents continue to work with the older picker API. The minimum Android
version is API 24. [Android common intents](https://developer.android.com/guide/components/intents-common#Contacts)

To support multi-field single-contact selection (`phone`, `email`, `postal`,
`organization`, or names only) and multi-contact selection (`Multiple: true`,
up to 50 contacts) on Android versions without the system session picker,
build native Android with `--contacts`. That opt-in adds
`android.permission.READ_CONTACTS`, queries the `com.android.contacts`
provider and `vnd.android.cursor.dir/contact` picker, and enables
`contactsProviderEnabled()` in the generated activity. Even with `--contacts`,
single-field `phone`, `email`, and `postal` requests continue to prefer the
permission-free row picker when it resolves. Expanded requests require a
foreground admitted screen action and request `READ_CONTACTS` at runtime only
when not yet granted, settling as `denied` without retrying if declined.
Single-contact expanded requests open a system `ACTION_PICK` activity.
The renderer checks `READ_CONTACTS` again on return and verifies the local
contact item URI against its provider row before querying `ContactsContract.Data`
for the requested MIME types and `StructuredName` (`GivenName` and `FamilyName`). For
multi-contact requests, the worker scans up to 500 provider rows and the dialog
allows up to 50 selections. On confirmation, the renderer resolves each
selected lookup URI again. It drops contacts whose row ID or lookup key changed
and returns `cancelled` if none remain. Data reads match both the verified row
ID and lookup key.
Provider reads return process-scoped opaque contact IDs, never expose raw
contact URIs or database paths, cap values at 20 per field, 512 UTF-8 bytes
for plain text, and 2048 UTF-8 bytes for multiline postal addresses, and log
no contact data.

The native renderer reports `contacts/v1` as available when a picker or
opt-in provider resolves, without prompting during discovery. Use
`Contract.OperationSupport` with `single-phone`, `single-email`,
`single-postal`, or `session` for permission-free pickers, and `multiple`,
`phone`, `email`, `postal`, or `organization` for opt-in provider-backed
selection. `session` covers single and multiple picks with any field
combination on Android 17+. Older Go runtimes that reject expanded operation
names cleanly downgrade during `hello`. The renderer checks which picker or
provider can handle each request when it runs.

The generated Android WebView host advertises `contacts/v1` with
`single-phone` when its AndroidX listener and a matching picker are available.
Request a single contact with `Fields: []contacts.Field{contacts.Phone}`.
After Go admits the action, choose **Pick contact** to open the system picker.
The result returns to the initiating main document only. See
[WebView hosting](webview-hosting.md#android-native-snapshots) for discovery
and lifecycle details.

The app reads only the granted row or session URI on a worker in default
builds. Default manifests declare picker visibility queries and omit
`READ_CONTACTS`; only `--contacts` on native Android declares `READ_CONTACTS`.
The picker or dialog closing without a selection returns `cancelled`. A missing
picker or provider returns `unsupported`, a missing grant or declined
`READ_CONTACTS` permission returns `denied`, and malformed results or provider
failures return `failed`. Pausing, pressing Back, losing screen ownership, or
locking a protected screen cancels an active in-app multi-select dialog or
in-flight provider query with a single settlement.

Android puts the display name in `GivenName` and leaves `FamilyName` empty in
legacy row and session picks; opt-in provider reads populate `GivenName` and
`FamilyName` from `StructuredName` when present and fall back to the display
name otherwise. Session rows are grouped by the opaque lookup key. The legacy
row picker uses that key when available and within bounds, and falls back to
the selected row's ID otherwise. Opt-in provider reads assign opaque
process-scoped contact IDs. Phone and email values keep their type labels.
Organization uses the first nonempty company name returned for each contact.
The legacy and session adapters reject oversized or invalid data; opt-in
provider reads sanitize control characters and cap counts and byte lengths to
the contract limits. A session can return up to 4,000 provider rows and 7 MiB
of encoded contact data, subject to the per-contact limits above.

The Gallery Device tab has a Contacts demo with a **Choose contact** button
that requests one phone number and displays the selected name and number. The
selection stays in memory only. Run its emulator flow with:

```sh
python scripts/android_smoke.py --contacts --serial emulator-5554 --package dev.gofastr.gallerynative --out dist/contacts-acceptance
```

The script adds a uniquely named synthetic contact and leaves existing app data
and contacts intact. Screenshots and UI XML cover before, picker, after-select
and after-cancel states.

## Checks

In Notes, open or create a note and choose **Pick contact** or **Pick contacts**
from its actions. Go runtime tests, executable Swift wire checks, and the
browser test `TestNotesContactsPickerWebView` cover the contract and injected
completed/cancelled/multiple outcomes. iOS native picker GUI acceptance: NOT RUN.
A successful build or launch does not establish picker acceptance.

On Android, CI-runnable JDK tests (`TestAndroidContactsPicker`,
`TestAndroidContactsExpandedProvider`, and
`TestAndroidContactsConnectLegacyHelloFallback`) compile and run the unmodified
Java adapter and `connect` handshake against controlled Android stubs. They
cover permission-free picker negotiation and fallback, opt-in `--contacts`
discovery without prompting, `READ_CONTACTS` grant/denial/policy-revocation
flows, picker source and URI verification, stale selections, the 500-row scan
limit including skipped rows, and the 50-contact selection limit. They also
cover field projection and bounds, opaque process-scoped IDs, foreground
admission, lifecycle cleanup, and legacy `hello` downgrade. The tests validate
completed wire payloads against the Go contract. `TestAndroidContactsPickerManifest` and
`TestAndroidContactsBuildGating` verify that default native and WebView
manifests omit `READ_CONTACTS` while `--contacts` enables it only for native
Android. Local Android SDK compilation (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`,
SKIPPED in CI when the Android SDK is absent) compiles the native Android
renderer against the Android SDK and generated Go bindings.

An earlier Android 15 arm64 run of `--contacts` verified single-phone selection,
Back cancellation and reopening. It used a local Gallery build with the
map screen stubbed out. The crash buffer was empty. Gallery now supports the
shared map screen with an optional [Android tile provider](maps.md#android-provider-setup).
Android emulator runtime, physical-device Contacts picker and `READ_CONTACTS`
permission prompt, TalkBack, and IME checks are **NOT RUN**.
