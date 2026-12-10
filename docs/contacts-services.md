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
application; Notes only displays the selected names and first phone numbers
in a transient announcement and does not save them or modify note text.
Treat identifiers as opaque private data, not authorization to read contacts.

## Android

Android 17 (API 37) and later use the system Contact Picker when it resolves.
Set `Multiple: true` to select up to 50 contacts. A single or multiple pick
can request any combination of phone, email, postal and organization. The
picker lists contacts with at least one of the requested data types. An empty
field list requests names only. [Android Contact Picker](https://developer.android.com/about/versions/17/features/contact-picker)

If the system session picker is unavailable, Android can pick one phone
number, email address or formatted postal address when that `ACTION_PICK`
row picker resolves. Other requests settle as `unsupported`. The phone and
email intents continue to work with the older picker API. The minimum Android
version is API 24. [Android common intents](https://developer.android.com/guide/components/intents-common#Contacts)

The native renderer reports `contacts/v1` as available when a picker resolves.
Use `Contract.OperationSupport` with `single-phone`, `single-email`,
`single-postal`, or `session` to see which configurations it advertises.
`session` covers single and multiple picks with any field combination. The
renderer checks which picker can handle each request when it runs.

The generated Android WebView host advertises `contacts/v1` with
`single-phone` when its AndroidX listener and a matching picker are available.
Request a single contact with `Fields: []contacts.Field{contacts.Phone}`.
After Go admits the action, choose **Pick contact** to open the system picker.
The result returns to the initiating main document only. See
[WebView hosting](webview-hosting.md#android-native-snapshots) for discovery
and lifecycle details.

The app reads only the granted row or session URI on a worker. Ordinary
manifests declare picker visibility queries and omit `READ_CONTACTS`. The
picker closing without a selection returns `cancelled`. A missing picker or
provider returns `unsupported`, a missing or blocked read grant returns
`denied`, and malformed results or provider failures return `failed`.

Android puts the display name in `GivenName` and leaves `FamilyName` empty.
Session rows are grouped by the opaque lookup key. The legacy row picker uses
that key when available and within bounds, and falls back to the selected
row's ID otherwise. Phone and email values keep their type labels. Organization
uses the first nonempty company name returned for each contact. The adapter
rejects oversized or invalid data. A session can return up to 4,000 provider
rows and 7 MiB of encoded contact data, subject to the per-contact limits above.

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

On Android, `TestAndroidContactsPicker` runs the Java adapter with synthetic
picker and provider results. It covers picker negotiation and fallback,
multiple selection, field projection, cancellation, late results, denial,
missing providers and oversized data. It validates completed results against
the Go contract. The renderer compiled against SDK 36 and generated Go
bindings. A native Notes APK built with minimum API 24 and target API 36.
`TestAndroidContactsPickerManifest` checks the native and WebView picker
queries and verifies that both manifests omit `READ_CONTACTS`.

An earlier Android 15 arm64 run of `--contacts` verified single-phone selection,
Back cancellation and reopening. It used a local Gallery build with the
map screen stubbed out. The crash buffer was empty. Gallery now supports the
shared map screen with an optional [Android tile provider](maps.md#android-provider-setup).
Runtime and provider acceptance for the
updated adapter, including the services smoke test, are NOT RUN. The available
Android 14 emulator exited with code 1 before coming online, and no Android 17
system image was installed. Physical device, TalkBack and IME acceptance are
NOT RUN.
