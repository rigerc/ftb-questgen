#!/usr/bin/env bash
# Bootstrap the questgen CORE toolchain: AutoQuestGen + its Python venv.
# Idempotent. No JDK, no Node needed for this path — the visual rig (bridge
# jar + screenshots) lives behind visual/bootstrap-visual.sh and is opt-in.
#
# Creates work/ next to this script's skill directory with:
#   - AutoQuestGen clone (pinned) + Python 3.13 venv with pinned deps
# Prereqs on the machine: git, python 3.13 (or uv).
#
# Env overrides: QUESTGEN_WORK, QUESTGEN_AAG_REPO
set -euo pipefail
SKILL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="${QUESTGEN_WORK:-$SKILL_DIR/work}"
AAG_REPO="${QUESTGEN_AAG_REPO:-https://github.com/Antidqrk/AutoQuestGen}"
AAG_PIN="e03fc55639ab8bdeaf7ba9ec936fd2b5a5f8bce6"
mkdir -p "$WORK"
cd "$WORK"

echo "== work dir: $WORK"

# --- AutoQuestGen + venv -------------------------------------------------------
if [ ! -d AutoQuestGen ]; then
  git clone --quiet "$AAG_REPO" AutoQuestGen
fi
git -C AutoQuestGen fetch --quiet origin "$AAG_PIN" 2>/dev/null || true
git -C AutoQuestGen checkout --quiet "$AAG_PIN"
if [ ! -x AutoQuestGen/.venv/bin/python ]; then
  (cd AutoQuestGen && (uv venv --python 3.13 .venv 2>/dev/null || python3.13 -m venv .venv) \
    && uv pip install -r requirements-dev.txt --python .venv/bin/python 2>/dev/null \
    || .venv/bin/python -m pip install -r requirements-dev.txt)
fi
echo "AutoQuestGen: OK"

echo
echo "== bootstrap complete. Toolchain:"
echo "   AutoQuestGen:   $WORK/AutoQuestGen"
echo "   visual rig:     NOT installed (optional) — run visual/bootstrap-visual.sh"
echo "                   if you want in-game screenshots; it needs JDK 21 + Node >= 18"
