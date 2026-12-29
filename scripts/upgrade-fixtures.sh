#!/usr/bin/env bash
# The starter is the CLI's checked-in generated application. Test old source
# and its original lifecycle and persistence assertions against this checkout.
set -euo pipefail
export GOWORK=off GOFLAGS=""
root=$(git rev-parse --show-toplevel)
cd "$root"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
module=github.com/DonaldMurillo/gofastr-native
for tag in v0.16.0 v0.17.0; do
  app="$tmp/$tag"
  mkdir "$app"
  git archive "refs/tags/$tag:examples/starter" | tar -x -C "$app"
  (
    cd "$app"
    # Relocate the generated module so its imports cannot resolve to the
    # current tree's starter, even when both releases have the same paths.
    python3 - <<'PY'
from pathlib import Path
for p in Path('.').rglob('*.go'):
    p.write_text(p.read_text().replace('github.com/DonaldMurillo/gofastr-native/examples/starter/', 'example.org/historical/'))
PY
    go mod init example.org/historical
    go mod edit -require="$module@$tag" -replace="$module=$root"
    go mod tidy
    go test -count=1 ./...
  )
done
