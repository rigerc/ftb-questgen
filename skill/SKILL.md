---
name: questgen
description: Generate, merge, lint and verify FTB Quests quest books — AutoQuestGen pipeline, 1.20.1→1.21 SNBT upconvert, offline lint/layout gates, verify_load after boot. Trigger when asked to generate quests for a mod, merge quest chapters into a book, fix quest SNBT, resolve lint or layout findings, repair placeholder items, or debug quest ids that silently regenerate.
---

# QuestGen — quest books for FTB Quests, generated and verified offline

Generate a questline for a mod with AutoQuestGen, fix its 1.20.1-era SNBT for
1.21 targets, repair placeholder items against the pack's real jars, and
create or update a quest book — with offline gates (lint, layout, line
endings) and one live check after boot. The core path needs **Python 3.13
only**; the optional screenshot rig lives in `visual/` (JDK 21 + Node, opt-in).

**Everything lives in this skill directory.** `scripts/bootstrap.sh` fetches
AutoQuestGen (pinned) + venv into `work/` (needs git + Python 3.13, nothing
else). A prebuilt checkout works too: `QUESTGEN_AAG=<dir> QUESTGEN_WORK=<dir>`.

## The core commands

```
scripts/selftest.py                                            # once per session
scripts/generate_book.sh <pack>/minecraft <out> [goal] [args]  # generate
scripts/merge_book.py <book> <donor> --chapter/--title ...     # add to a book
python3 scripts/verify_load.py <instance>/minecraft            # after first boot
python3 scripts/balance_report.py <book> [--json]              # reward review (report only)
```

**1. Preflight.** The pack needs MC 1.21.1 + NeoForge + FTB Quests
2101.1.38+ for the full loop. 1.21.4+ (AutoQuestGen refuses), no FTB Quests,
or a non-FTB quest mod = refuse cleanly and say why.

**2. Generate** — `generate_book.sh` scans `mods/` read-only and runs
generate → upconvert → resolve placeholders → lint, exiting non-zero on hard
lint findings (`--allow-findings` overrides). Defaults: `--scope goal` (with a
goal) or `--scope selected`, `--preset epic`, `--artwork stock
--no-animations`, no shop chapter — 76 KB of output instead of a 95 MB art
pack. Goals must resolve in the index (`scripts/list_goals.py <mods>
<cache.pkl> [query]`); **goal scope ≠ quest count** (`--density` changes
layout density, not quest count — curate after generation). Nested/shell jars
scan as 0 items → extract the inner jar and scan a flat dir. The resolver
rewrites confirmed `ftbquests:missing_item` placeholders against the pack's
real jars; leftovers are genuinely broken content — report, don't fake.

**3. Add to an existing book** — `merge_book.py` does it in ONE command, even
from a raw AutoQuestGen donor:

```
scripts/merge_book.py <existing_book> <raw_donor> \
    --chapter "Oritech" --group-title "ORITECH" --seed pack-b-oritech
```

It selects one chapter (`--chapter` stem/filename or `--title` regex via the
donor lang), prunes external deps, strips image decorations and table-backed
rewards, restamps every id deterministically (`<seed>:<old id>` — same seed +
donor → same ids), and merges: collision check, reward-table and (with
`--validate-items <pack>`) item validation, line-ending preservation, group
reuse by title (`--group-id <existing group>` joins it), `order_index` bump,
sibling backup, and a findings delta. `--dry-run` prints the plan. The
donor prep happens in a temp dir — nothing is left behind. `prep_donor.py` is
a deprecated shim kept for old command lines. A whole-donor deterministic
restamp is available standalone: `scripts/restamp_book.py <book> --seed KEY
--out DIR`.

**4. Verify after boot.** Readiness is not correctness: stop the client before
any write (it re-saves the book on exit), then after the first boot run
`verify_load.py <instance>/minecraft` — it joins the disk book to `GET
/quests` on the chapter filename and reports missing / re-id'd / blank title
/ group fallback / quest-count / extra, exit 1 on any anomaly.

## The id invariant (read this before writing any SNBT)

FTB Quests stores object ids as **signed 64-bit longs** and parses them with
`Long.parseLong(s, 16)`. An id whose first hex digit is `8`–`F` is ≥ 2^63,
throws, and is **silently discarded and regenerated** at load: the chapter
loses its `group:`, every `quest.<id>.*` lang key is orphaned (blank titles),
and saved progress detaches. The book still "loads", so lint and the health
endpoint both look fine.

- Never mint ids by hand. Use `scripts/ftb_ids.py` (`new_id()`,
  `safe_hexid()`, `is_loadable()`); `snbt_lint.py` rule **R13** enforces it.
- `QUESTGEN_ID_SEED` makes unseeded minting reproducible; `QUESTGEN_NOW`
  freezes timestamps (backup dirs, provenance); `QUESTGEN_SKIP_LIVE_CHECK=1`
  skips the running-client guard (tests).
- If a book arrives from elsewhere, run `ftb_ids.py check <book>` and repair
  with `safe_hexid` before merging. One donor per mod per book: re-merging an
  old donor reuses ids by design, and the collision refusal says so.

## The offline gates

- `snbt_lint.py <book>` — R1–R11, R13–R19: id format, dependency targets, lang
  keys, filename match, unprefixed types, acyclic deps, comma separators,
  reward-table resolution, templating residue, group existence, **R13
  id < 2^63**, **R14 known task/reward types + required fields** (a `kill`
  task without `entity:`, a `command` reward without `command:`; unknown
  types warn — mods can register their own), **R15 data.snbt schema**
  (booleans, numerics, `progression_mode` enum, unknown keys — a typo'd key
  silently uses its default at load), **R16 custom rewards ↔ KubeJS**
  (`type: "custom"` needs an `FTBQuestsEvents.customReward()` handler in
  `kubejs/server_scripts/` — NOT `FTBQuestsKubeJSEvents`, that event does
  not exist; dangling handler ids warn), **R17 lang color codes** (`&0`–`&f`,
  `&k`–`&o`, `&r`; an invalid code renders literally), **R18 group titles**
  (every group in `chapter_groups.snbt` needs a `chapter_group.<id>.title`
  lang key, or the sidebar header renders blank), **R19 crate rarity
  naming** (a crate/loot-named reward table without common/uncommon/rare/
  epic/legendary in its name gets no auto crate styling). R3 also flags a
  title that is blank once `&`-codes are stripped (hard) — the styled
  generator writes `"&e&l"`-style values for blank input. `--strict`
  promotes WARN rules (R3-missing, R10, R14-unknown, R15-unknown-key, R16,
  R17, R19) to hard.
- `layout_check.py <book_or_donor> [--json]` — pure geometry from the SNBT:
  node overlap / stacked x-y / out-of-bounds (hard); orphans, over-long
  dependency edges, title overflow, missing icons with `--mods`, decorative
  images parked off the chapter content bbox (L8, warns).
  Runs inside merge_book as a donor gate; also run it after layout edits.
- `verify_load.py <book> --check-endings` — offline: flags mixed CRLF/LF
  (FTB Quests writes CRLF; a mixed book gets rewritten line-by-line on the
  next save).

## Rewards

- **Merging strips table-backed rewards by default** (`merge_book.py`):
  anything with `table_id:`, `type: "loot"` or `type: "choice"` is removed
  because the donor's reward tables don't exist in the target book.
  `--keep-loot` keeps them, but their tables will not resolve (R8 fires).
  Item / xp / command / toast / custom rewards pass through.
- **Gates:** R8 (table references resolve), R9 (no templating residue in
  table ids), R14 (known reward types + required fields), R16 (custom
  rewards ↔ KubeJS), R19 (crate naming), plus item validation with
  `--validate-items <pack>`.
- **Loot crates:** FTB auto-configures a crate's rarity styling when the
  reward-table name contains common / uncommon / rare / epic / legendary
  (e.g. `common_crate`) — name generated crates accordingly (R19 warns).
- **Custom rewards** need a KubeJS handler in `kubejs/server_scripts/` —
  the event is `FTBQuestsEvents.customReward()`, never
  `FTBQuestsKubeJSEvents` (R16 checks both directions).
- **Balance review:** `balance_report.py <book>` (report only, exit always 0
  — it is not a gate) prints per-chapter xp/item/table payouts, reward-table
  weight sums and `empty_weight` odds, and flags outliers: xp ≥ 4× or ≤ ¼×
  the book median, item counts ≥ 6× median or ≥ 64, and crates that pay
  nothing ≥ half the time. Run it after generation; the flags name the quest.
- The full reward-type reference lives in
  `references/tasks-and-rewards.md`. The skill does not balance rewards
  (xp amounts, item generosity) — AutoQuestGen's `--preset` decides that;
  review the generated values with `balance_report.py`.

Hand-editing SNBT after generation? The vendored ftb-quests references under
`references/` (`snbt-format.md`, `tasks-and-rewards.md`, `styling.md`) are
the syntax source of truth — the lint rules (R14, R15, R17) encode them.

## Fix loop

- Placeholder items → re-run `missing_item_resolver.py <book> <pack mods>`.
- Title/icon/position edits → stop the client, edit SNBT + lang, relaunch
  (`/ftbquests reload` does NOT re-parse changed chapter files). Re-mint any
  new id with `ftb_ids.new_id` and re-run the gates.
- A chapter vanished / lost titles / jumped groups → ids are the suspect:
  `verify_load.py` says `re-id'd` or `blank title`, meaning an id ≥ 2^63 was
  regenerated. Repair with `safe_hexid` and re-merge; do not "restart and hope".

## Playtesting a generated book

In-game commands (operator level 2+):

```
/ftbquests editing_mode [true|false]                  # toggle editing mode
/ftbquests open_book [quest_id]                       # open the quest book
/ftbquests change_progress @p complete <quest_id>     # complete one quest
/ftbquests change_progress @p reset <quest_id>        # reset one quest
/ftbquests change_progress @p reset-all               # reset the whole book
```

Combine with the Fix loop: `/ftbquests reload` refreshes the UI but does not
re-parse changed chapter files — SNBT edits need a relaunch.

## Quality bar and safety

- Bar = **generation-safe**: book loads, `verify_load.py` clean, lint and
  layout gates clean, a short playtest doesn't break the book. A clean lint
  is necessary, not sufficient — only verify_load proves the game kept the
  ids. State the bar explicitly; keep a human in the loop with findings.
- Screenshots are optional polish, not a gate: `visual/` (contact sheet +
  full-size renders of flagged chapters only; `visual/bootstrap-visual.sh`,
  needs JDK 21 + Node). Never run renders while a merge is in flight.
- Bridge tokens are credentials: keep config files out of version control,
  never expose the bridge beyond 127.0.0.1, never point a mutable bridge at a
  real pack. Instance management and quest authoring belong to other skills.
