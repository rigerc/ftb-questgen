#!/usr/bin/env bash
# Bootstrap the OPTIONAL visual rig: ftbquests-visual-mcp + built bridge jar.
# Only this path needs JDK 21 and Node >= 18; the core questgen path does not.
#
# Steps:
#   1. clone the bridge repo (pinned)
#   2. compile the bridge jar against a 1.21.1 NeoForge instance that has
#      FTB Quests installed (QUESTGEN_MC_DIR, or autodetected from
#      trident/Prism instance dirs)
#
# Env: QUESTGEN_WORK, QUESTGEN_VISUAL_REPO, QUESTGEN_MC_DIR, QUESTGEN_CACHE_ROOTS
set -euo pipefail
SKILL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="${QUESTGEN_WORK:-$SKILL_DIR/work}"
VIS_REPO="${QUESTGEN_VISUAL_REPO:-https://github.com/RedyRT/ftbquests-visual-mcp}"
VIS_PIN="0e1308e80372868c2b0f8a71150b5e7cc7783d1c"
mkdir -p "$WORK"
cd "$WORK"

echo "== visual work dir: $WORK"

if [ ! -d ftbquests-visual-mcp ]; then
  git clone --quiet "$VIS_REPO" ftbquests-visual-mcp
fi
git -C ftbquests-visual-mcp fetch --quiet origin "$VIS_PIN" 2>/dev/null || true
git -C ftbquests-visual-mcp checkout --quiet "$VIS_PIN"

# The bridge compiles against the exact NeoForge 1.21.1 + FTB APIs of a real
# install. Any instance's game dir provides the FTB jars; library caches are
# searched in a chain (trident cache, Prism cache) via visual/build-bridge.py.
PRISM_DATA="${PRISM_DATA:-$HOME/.local/share/PrismLauncher}"
MC_DIR="${QUESTGEN_MC_DIR:-}"
if [ -z "$MC_DIR" ]; then
  MC_DIR=$(ls -d "$HOME/.local/share/trident/instances"/*/build 2>/dev/null | while read -r d; do
    ls "$d"/mods/*ftb-quests*.jar >/dev/null 2>&1 && { echo "${d%/build}"; break; }
  done | head -1)
  [ -z "$MC_DIR" ] && MC_DIR=$(ls -d "$PRISM_DATA"/instances/*/minecraft 2>/dev/null | while read -r d; do
    ls "$d"/mods/*ftb-quests*.jar >/dev/null 2>&1 && { echo "$d"; break; }
  done | head -1)
fi
BRIDGE_JAR="$WORK/ftbquests-visual-mcp/build"/ftbquests-bridge-neoforge-1.21.1-*.jar
if ls $BRIDGE_JAR >/dev/null 2>&1; then
  echo "bridge jar: present ($(ls $BRIDGE_JAR | head -1))"
elif [ -n "$MC_DIR" ] && ls "$MC_DIR"/mods/*ftb-quests*.jar >/dev/null 2>&1; then
  echo "== building bridge against $MC_DIR/mods"
  cp "$SKILL_DIR/visual/build-bridge.py" ftbquests-visual-mcp/build-bridge.py
  (cd ftbquests-visual-mcp && QUESTGEN_MC_DIR="$MC_DIR" python3 build-bridge.py)
else
  echo "bridge jar: SKIPPED" >&2
  echo "  set QUESTGEN_MC_DIR to a 1.21.1 NeoForge instance whose mods/ contain" >&2
  echo "  FTB Quests; the SRG-remapped client from a first launch is also needed." >&2
  exit 1
fi

echo
echo "== visual bootstrap complete:"
echo "   bridge jar:      $(ls $BRIDGE_JAR | head -1)"
echo "   render chapters: $SKILL_DIR/visual/render_chapters.mjs (needs a running client)"
