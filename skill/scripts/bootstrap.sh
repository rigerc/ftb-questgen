#!/usr/bin/env bash
# Bootstrap the questgen skill's PYTHON TIERS (legacy, kept deliberately):
# the ftb-universal-questbook (FUQ) engine tools that scripts/testbed_gate.py
# and scripts/snbtio.py import. The Go binary (go/ftb-questgen) needs none
# of this — run its test suite instead: cd go/ftb-questgen && go test ./...
#
# Idempotent. No JDK, no Node needed for this path — the visual rig (bridge
# jar + screenshots) lives behind visual/bootstrap-visual.sh and is opt-in;
# the testbed tier fetches its own JDK via FUQ's testbed.py setup.
#
# Creates work/ next to this script's skill directory with:
#   - ftb-universal-questbook clone (pinned) — stdlib-only, no venv needed
# Prereqs on the machine: git.
#
# Env overrides: QUESTGEN_WORK, QUESTGEN_FUQ_REPO
set -euo pipefail
SKILL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="${QUESTGEN_WORK:-$SKILL_DIR/work}"
FUQ_REPO="${QUESTGEN_FUQ_REPO:-https://github.com/Zatho-Volkith/ftb-universal-questbook}"
FUQ_PIN="c9ad273e530873e8d62643efa3b6e72d105f111c"
mkdir -p "$WORK"
cd "$WORK"

echo "== work dir: $WORK"

# --- ftb-universal-questbook engine tools (stdlib-only, no venv) --------------
if [ ! -d ftb-universal-questbook ]; then
  git clone --quiet "$FUQ_REPO" ftb-universal-questbook
fi
git -C ftb-universal-questbook fetch --quiet origin "$FUQ_PIN" 2>/dev/null || true
git -C ftb-universal-questbook checkout --quiet "$FUQ_PIN"
echo "FUQ tools:    OK"

echo
echo "== bootstrap complete. The Python tiers use:"
echo "   FUQ engine:     $WORK/ftb-universal-questbook/tools"
echo "   visual rig:     NOT installed (optional) — run visual/bootstrap-visual.sh"
echo "                   if you want in-game screenshots; it needs JDK 21 + Node >= 18"
