#!/usr/bin/env bash
# With no arguments run just the audited packages. In CI cmd/affected passes
# the full list of selected import paths, including unfloored packages.
# COVERPROFILE reuses an existing go test -coverprofile result.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off
module=github.com/DonaldMurillo/gofastr-native

# Linux, own-package statements. Allow about two points of normal churn.
core='
behavior 91
device/ar 98
device/audio 91
device/audio/multitrack 94
device/audio/multitrack/ebitenout 81
device/authentication 98
device/bluetoothle 94
device/brightness 98
device/browser 98
device/calendar 97
device/contacts 92
device/deviceinfo 98
device/files 83
device/handoff 98
device/iap 94
device/jobs 83
device/links 98
device/location 97
device/mediacontrols 94
device/motion 98
device/network 98
device/nfc 94
device/notifications 97
device/ocr 95
device/orientation 98
device/passkeys 93
device/photos 81
device/push 92
device/refresh 91
device/scanner 98
device/securestore 82
device/settings 98
device/sharein 88
device/sharing 91
device/speech 88
device/statusbar 98
device/storereview 98
device/video 96
device/widgets 95
mobilehost 83
nativeui 91
nativeui/devtrace 93
render/nativeframe 84
render/tui 72
'
extensions='
extension/blockeditor 90
extension/extgen 85
extension/rtc/files 83
extension/transfers 94
extension/usb 87
'
case ${COVER_SCOPE:-all} in
  core) floors=$core ;;
  extension) floors=$extensions ;;
  all) floors=$core$extensions ;;
  *) echo "unknown coverage scope: $COVER_SCOPE" >&2; exit 2 ;;
esac

if [[ $# == 0 ]]; then
  while read -r dir floor; do
    [[ -z "$dir" ]] || set -- "$@" "$module/$dir"
  done <<< "$floors"
fi

profile=${COVERPROFILE:-}
if [[ -z "$profile" ]]; then
  profile=${COVER_OUT:-}
  if [[ -z "$profile" ]]; then
    profile=$(mktemp)
    trap 'rm -f "$profile"' EXIT
  fi
  opts=()
  if [[ ${COVER_SCOPE:-all} == extension ]]; then opts+=(-parallel=8); fi
  go test "${opts[@]}" -count=1 -timeout=12m -coverprofile="$profile" "$@"
fi

# Count statements, not blocks. Only exact package matches count, so a
# subpackage cannot mask missing coverage in its parent.
printf '%s\n' "$@" | LC_ALL=C awk -v root="$module/" -v all="${GOFASTR_TEST_ALL:-0}" -v floors="$floors" '
  BEGIN {
    n = split(floors, rows, "\n")
    for (i = 1; i <= n; i++) {
      if (!length(rows[i])) continue
      if (split(rows[i], pair) != 2 || pair[2] !~ /^[0-9]+$/ || pair[2] > 100 || (root pair[1]) in floor) {
        print "invalid coverage floor:", rows[i]
        failed = 1
        continue
      }
      pkg = root pair[1]
      floor[pkg] = pair[2]
      order[++count] = pkg
    }
  }
  FILENAME == "-" { selected[$1] = 1; next }
  /^mode:/ { next }
  {
    pkg = $1
    sub(/\/[^/]+$/, "", pkg)
    total[pkg] += $2
    if ($3 > 0) covered[pkg] += $2
  }
  END {
    for (i = 1; i <= count; i++) {
      pkg = order[i]
      if (!all && !(pkg in selected)) continue
      if (!total[pkg]) {
        print "FAIL", pkg, "missing statements in coverage profile"
        failed = 1
      } else if (100 * covered[pkg] < floor[pkg] * total[pkg]) {
        printf "FAIL %s coverage %.2f%% below %d%%\n", pkg, 100 * covered[pkg] / total[pkg], floor[pkg]
        failed = 1
      }
      checked++
    }
    if (failed || !count) exit 1
    printf "Coverage floors passed for %d package(s)\n", checked
  }
' - "$profile"
