#!/usr/bin/env bash
# Build and test both halves of the workspace. Run from anywhere.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

echo "== questgen skill: selftest (offline, no game) =="
python3 "$here/skill/scripts/selftest.py" --tier all

echo
echo "== go: build / vet / test =="
(cd "$here/go/ftb-questgen" && go build ./... && go vet ./... && go test ./...)

echo
echo "== go: cross-compile check =="
(cd "$here/go/ftb-questgen" && make cross)
