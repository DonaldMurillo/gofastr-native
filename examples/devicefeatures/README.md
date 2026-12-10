# Native device features

`featuresnative` demonstrates native device services through shared Go
contracts. Calendar status, add and read are iOS-only. **Open calendar editor**
prefills the system editor on both platforms. iOS reports a confirmed save or
cancel when EventKitUI supplies that outcome. Android reports closure with the
save outcome unknown. See [calendar events](../../docs/calendar-events.md).

The main screen shows the available [scanner modes](../../docs/scanner.md).
On iOS, **Scan selected image** works with camera access disabled.

On native Android, open **App orientation** and enter text in **Sample draft**.
Choose **Request portrait**, or use **More actions** for **Request landscape**
and **Restore app preference**. Check that the text and caret stay in place
when Android rotates. Leave the screen or background the app to release the
override. The result reports that the request was accepted.

## Language and time zone on Android

Open **Language and time zone** to see the last event from `SubscribeLocale`.
Change the language or time zone in Android settings, return to the app, and
reopen the screen to see the new event. **Read current settings** reads one
snapshot through `deviceinfo.ReadLocale`.

## Status-bar icons on Android

Open **Status-bar icons** and tap **Use light icons**. Under **More actions**,
choose **Use dark icons** or **Use app theme**. Change the icons again, then go
back or switch apps. The status-bar icons should follow the app theme when you
return. See [status-bar appearance](../../docs/android.md#status-bar-appearance).

## Calendar simulator build

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim \
  --renderer native --pkg ./examples/devicefeatures/featuresnative \
  --calendar --out "$HOME/calendar-build"
```

`--calendar-usage` optionally sets the calendar purpose text. Install
`Featuresnative.app` on a compatible simulator, open **Calendar events**, then:

- **Open calendar editor** (under More actions) lets you review and save the
  prefilled sample event or cancel.
- **Add sample event** saves a one-hour `GoFastr sample event` tomorrow.
- **Calendar status** (under More actions) reports authorization without prompting.
- **Read next 7 days** (under More actions) shows returned titles and RFC3339
  start timestamps in the on-screen status area, or an explicit empty result.

Action IDs are `calendar-edit`, `calendar-add`, `calendar-status`, and `calendar-read`.
the native result accessibility ID remains `native.status`.

## Opt-in simulator UI acceptance

The calendar smoke script uses a standalone XCUITest target for direct add,
status and read:

```sh
GOFASTR_IOS_CALENDAR_UI=1 python3 scripts/ios_calendar_smoke.py \
  --app "$HOME/calendar-build/Featuresnative.app" \
  --device <booted-simulator-UDID> --out "$HOME/calendar-build/ui-tests"
```

Select a dedicated simulator using `xcrun simctl list devices booted`.
The script skips without opt-in, Xcode, or an available booted selected device.
It installs the app, runs `simctl privacy <udid> grant calendar <bundle-id>`,
then taps Add, verifies full authorization, and reads the sample event back.
It does not erase app data or remove calendar events; each run adds a sample.
Xcode result bundles retain the read-result screenshot. This checks pregranted
access, not the OS permission prompt or hardware behavior.
