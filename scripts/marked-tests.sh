#!/usr/bin/env bash
# marked-tests.sh MARKER FILE... prints "^(A|B)$", a go test -run pattern for
# the tests with //gofastr:MARKER on the line above them. It fails when it
# finds none, or a marker that is not directly above a test.
set -euo pipefail
marker=$1
shift
names=$(awk -v marker="//gofastr:$marker" '
  FNR == 1 && at { exit bad = 1 }
  at && !/^func Test[A-Za-z0-9_]*\(/ { exit bad = 1 }
  at { sub(/^func /, ""); sub(/\(.*/, ""); print; at = "" }
  $0 == marker { at = FILENAME ":" FNR }
  END { if (at || bad) { print at ": " marker " is not above a test" > "/dev/stderr"; exit 1 } }
' "$@" | sort -u)
if [ -z "$names" ]; then
  echo "no //gofastr:$marker test in: $*" >&2
  exit 1
fi
printf '^(%s)$\n' "$(paste -sd'|' - <<<"$names")"
