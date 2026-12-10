#!/usr/bin/env bash
# questgen pipeline: generate -> upconvert -> resolve placeholders -> lint
#
# Two generators:
#   --generator aag     (default) AutoQuestGen: goal-driven questline from the
#                       pack's jars. Needs bootstrap.sh (work/AutoQuestGen).
#   --generator derive  FUQ recipe-graph draft: derive_donor.py --mod <id>
#                       computes a chapter skeleton from the mod's own
#                       recipes with computed ids (module default 0x70).
#                       No AutoQuestGen needed. Pass --mod with it.
#
# usage:
#   generate_book.sh <source_pack_mc_dir> <out_dir> [goal] [extra args...]
#
#   <source_pack_mc_dir>  the SOURCE pack's minecraft/ dir (its mods/ is scanned read-only)
#   <out_dir>             where the generated book + resource pack is written
#   [goal]                campaign goal; must resolve in AutoQuestGen's goal index
#                         (list candidates with list_goals.py). Pass "" to skip.
#                         (aag generator only; derive takes --mod instead)
#   extra args            passed through to the generator (--density, --mod, ...)
#
# Defaults this script supplies (override by passing the flag yourself):
#   --scope goal       when a goal is given, --scope selected otherwise
#   --preset epic
#   --artwork stock --no-animations   (76 KB book, no resourcepacks/ dir; the
#                      95 MB art pack is opt-in via --artwork library)
#   no --shop          the emerald shop chapter is opt-in via --shop
# The effective AutoQuestGen command is echoed, so the run is reproducible.
#
# The pipeline FAILS (exit 1) when snbt_lint.py reports hard findings; pass
# --allow-findings to get the book anyway. A book that lints clean can still
# fail to load in game — verify with verify_load.py after the first boot, or
# headlessly with --testbed (boots FUQ's throwaway server; needs its one-time
# setup + EULA: python3 <fuq>/tools/testbed.py setup --accept-eula).
#
# Requires bootstrap.sh to have run (work/AutoQuestGen), or QUESTGEN_AAG set to a
# checkout with a prepared .venv.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK="${QUESTGEN_WORK:-$SCRIPT_DIR/../work}"
AAG="${QUESTGEN_AAG:-$WORK/AutoQuestGen}"
PY="$AAG/.venv/bin/python"
[ -x "$PY" ] || PY="${PYTHON:-python3}"

if [ $# -lt 2 ]; then
  sed -n '2,22p' "$0"; exit 2
fi

has_flag() { local needle="$1"; shift; local a; for a in "$@"; do [ "$a" = "$needle" ] && return 0; done; return 1; }

SRC="$(cd "$1" && pwd)"; OUT="$2"; GOAL="${3:-}"
shift 3 2>/dev/null || shift $#
EXTRA=("$@")
ALLOW_FINDINGS=0
SHOP=0          # C3: the shop chapter is opt-in via --shop
TESTBED=0
RELAYOUT=1      # relayout chapters on the dep graph before the gates (spaghetti prevention)
GEN=aag
MODID=""
MODULE="0x70"
KEEP=()
for a in "${EXTRA[@]}"; do
  case "$a" in
    --allow-findings) ALLOW_FINDINGS=1 ;;
    --testbed) TESTBED=1 ;;
    --no-relayout) RELAYOUT=0 ;;
    --no-shop) SHOP=0 ;;   # legacy spelling of the new default; accepted as a no-op
    *) KEEP+=("$a") ;;
  esac
done
# --generator/--mod/--module take a value; peel them from KEEP in order
FINAL=()
i=0
while [ $i -lt ${#KEEP[@]} ]; do
  case "${KEEP[$i]}" in
    --generator) GEN="${KEEP[$((i+1))]}"; i=$((i+2)) ;;
    --mod) MODID="${KEEP[$((i+1))]}"; i=$((i+2)) ;;
    --module) MODULE="${KEEP[$((i+1))]}"; i=$((i+2)) ;;
    *) FINAL+=("${KEEP[$i]}"); i=$((i+1)) ;;
  esac
done
EXTRA=("${FINAL[@]}")

if [ "$GEN" = derive ]; then
  [ -n "$MODID" ] || { echo "error: --generator derive requires --mod <modid>" >&2; exit 2; }
  CMD=(python3 "$SCRIPT_DIR/derive_donor.py" "$SRC/mods" --mod "$MODID" --module "$MODULE")
  if [ ${#EXTRA[@]} -gt 0 ]; then CMD+=("${EXTRA[@]}"); fi
  CMD+=(-o "$OUT")
  printf '+ %q ' "${CMD[@]}"; echo
  "${CMD[@]}"
else
  DEFAULTS=()
  if ! has_flag --scope "${EXTRA[@]}"; then
    if [ -n "$GOAL" ]; then DEFAULTS+=(--scope goal); else DEFAULTS+=(--scope selected); fi
  fi
  if ! has_flag --preset "${EXTRA[@]}"; then DEFAULTS+=(--preset epic); fi
  # C2: stock artwork, no animations — 76 KB output instead of a 95 MB art pack
  if ! has_flag --artwork "${EXTRA[@]}"; then DEFAULTS+=(--artwork stock); fi
  if ! has_flag --animations "${EXTRA[@]}" && ! has_flag --no-animations "${EXTRA[@]}"; then
    DEFAULTS+=(--no-animations)
  fi
  if [ "$SHOP" = 1 ]; then DEFAULTS+=(--shop); fi

  CMD=("$PY" "$AAG/autoquestgen.py" --build "$SRC/mods" "$OUT" "${DEFAULTS[@]}")
  if [ -n "$GOAL" ]; then CMD+=(--goal "$GOAL"); fi
  CMD+=("${EXTRA[@]}")
  printf '+ %q ' "${CMD[@]}"; echo
  "${CMD[@]}"
fi

python3 "$SCRIPT_DIR/snbt_upconvert.py" "$OUT"

# resolve placeholders against the source pack's real jars
python3 "$SCRIPT_DIR/missing_item_resolver.py" "$OUT" "$SRC/mods"

# relayout on the dep graph: AAG lays chapters hub-and-spoke, which reads as
# spaghetti (layout_check L9 crossings / L5 long edges). Tiered columns read
# left to right; --no-relayout keeps the generated positions.
if [ "$RELAYOUT" = 1 ]; then
  echo "--- relayout ---"
  python3 "$SCRIPT_DIR/layout_fix.py" "$OUT" || true
fi

echo "--- ids ---"
python3 "$SCRIPT_DIR/ftb_ids.py" check "$OUT" || true

echo "--- lint ---"
if python3 "$SCRIPT_DIR/snbt_lint.py" "$OUT"; then
  if [ "$TESTBED" = 1 ]; then
    echo "--- testbed (throwaway server) ---"
    if python3 "$SCRIPT_DIR/testbed_gate.py" "$OUT" "$SRC"; then
      echo "OUT: $OUT"
    else
      echo "OUT: $OUT (the server refused the book — see the notes above)" >&2
      exit 1
    fi
  else
    echo "OUT: $OUT"
  fi
else
  if [ "$ALLOW_FINDINGS" = 1 ]; then
    echo "OUT: $OUT (hard findings allowed by --allow-findings)" >&2
    exit 0
  fi
  echo "OUT: $OUT (NOT installable: hard lint findings)" >&2
  exit 1
fi
