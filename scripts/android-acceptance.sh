#!/usr/bin/env bash
# Run only on a disposable hosted Linux runner. Use a fresh AVD and test ID.
set -euo pipefail
: "${ANDROID_HOME:?missing Android SDK}"
export PATH="$ANDROID_HOME/cmdline-tools/latest/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator:$PATH"
api=35
pkg=./examples/notes/notesnative
apk=Notesnative.apk
flags=(--microphone-usage 'Record private voice notes.' --url-scheme notes-demo)
smoke=()
case "${ANDROID_SUITE:-standard}" in
  standard) ;;
  android-services) smoke=(--services) ;;
  android-local-network)
    api=37.0
    pkg=./examples/devicefeatures/featuresnative
    apk=Featuresnative.apk
    flags=(--android-target-api 37 --android-local-network)
    smoke=(--local-network)
    ;;
  *) echo 'Unknown Android acceptance suite' >&2; exit 2 ;;
esac
image="system-images;android-$api;google_apis;x86_64"
sdkmanager "$image" "platforms;android-$api" 'build-tools;35.0.0' emulator
go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg "$pkg" --id dev.gofastr.androidqa "${flags[@]}" --out dist/android-acceptance/app

sudo chgrp "$(id -gn)" /dev/kvm
sudo chmod g+rw /dev/kvm
export ANDROID_AVD_HOME
ANDROID_AVD_HOME=$(mktemp -d)
avdmanager create avd --name notes --package "$image" --device pixel_6 <<<no
serial=emulator-5554
adb start-server
emulator -avd notes -port 5554 -no-window -no-audio -no-snapshot -no-boot-anim -gpu swiftshader_indirect &
pid=$!
trap 'adb -s "$serial" emu kill || true' EXIT
for ((i=0; i<150; i++)); do
  kill -0 "$pid"
  if [[ $(adb -s "$serial" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r') == 1 ]]; then
    adb -s "$serial" shell input keyevent 82
    adb -s "$serial" install dist/android-acceptance/app/"$apk"
    python3 scripts/android_smoke.py --serial "$serial" --out dist/android-acceptance/results "${smoke[@]}"
    exit 0
  fi
  sleep 2
done
echo 'Android emulator did not finish booting' >&2
exit 1
