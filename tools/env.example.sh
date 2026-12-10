# Copy to tools/env.sh (gitignored) and `source` it for integration work.
#
# An AutoQuestGen checkout with a prepared .venv. Without it, generate_book.sh
# and the integration tier are skipped; the offline suite still runs.
export QUESTGEN_AAG="${HOME}/.t3/projects/minecraft/vendor/AutoQuestGen"
export QUESTGEN_WORK="${TMPDIR:-/tmp}/questgen-work"

# A mods dir with one jar enables the (opt-in) integration tier.
export QUESTGEN_INTEGRATION_MODS=""

# Determinism knobs: freeze id minting and the clock for reproducible output.
export QUESTGEN_ID_SEED="dev"
# export QUESTGEN_NOW="2026-01-01T00:00:00"
