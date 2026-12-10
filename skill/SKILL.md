---
name: questgen
description: Generate, merge, lint and verify FTB Quests quest books with the ftb-questgen Go binary — pack scan → draft spec → donor book → merge, offline lint/layout/balance gates, bridge verify after boot. Trigger when asked to generate quests for a mod, merge quest chapters into a book, fix quest SNBT, resolve lint or layout findings, repair placeholder items, or debug quest ids that silently regenerate.
---

# QuestGen — quest books for FTB Quests, generated and verified offline

Generate a questline for a mod from the pack's own recipe graph, review it as
a spec, build a donor book, and merge it into an existing quest book — with
offline gates (lint R1–R20, layout L1–L10, reward balance) and one live check
after boot. The core path is **one static Go binary** (`ftb-questgen`, built
from this repo's `go/ftb-questgen` tree — no Python, no shell, no launcher on
the path):

```
cd <repo>/go/ftb-questgen && go build -o ftb-questgen ./cmd/ftb-questgen
```

**The Python tree is legacy** (see "What lives in this directory"): kept only
for the live testbed tier and as a parity reference; none of the core
commands below run it. `ftb-questgen doctor` is the first thing to run when
a machine misbehaves.

## The core commands

```
ftb-questgen doctor                                  # environment probe
ftb-questgen scan --mods <pack>/minecraft/mods       # index items/recipes/tags
ftb-questgen pack manifest build <mods> -o items.json  # build-once item manifest
ftb-questgen generate --pack <mods> --mod <modid>    # draft spec (JSON) for one mod
                    [--density N] [--max-depth D] [--module 0x70]
                    [--reward lean|standard|generous]
ftb-questgen spec check <spec.json> --items items.json
ftb-questgen build --spec <spec.json> --out <donor> [--format auto|1.21|1.20]
ftb-questgen lint <book-dir> [--kubejs DIR] [--strict]
ftb-questgen layout <book-dir>
ftb-questgen balance <book-dir> [--policy policy.json]
ftb-questgen merge <book> <donor> --out <merged-dir> [--chapter NAME] [--title REGEX]
                                    [--only STEMS] [--seed TEXT] [--dry-run]
ftb-questgen verify <book-dir>                       # after first boot
```

Every subcommand prints findings in the same textual form the Python gates
used, and accepts `--json` for machine output. Exit codes: `0` clean, `1`
blocking findings or errors, `2` flag misuse, `3` merge refused because the
target's client looks live.

**Generation emits a spec, never a book** (§6.12 of the plan). The draft
spec's titles/subtitles are templated from item display names and its
description lines are `TODO:<key>` placeholders — the prose is yours. Review
the spec (it is plain JSON), author the placeholders, then `build`.
`spec check` validates it against the schema AND the pack's item knowledge:
prefer the build-once manifest (`--items items.json`); unknown ids are WARN
(a lang-key manifest is a proxy for the registry, not the registry).

`generate` is deterministic: same pack + flags + module ⇒ byte-identical
spec, and `build` is deterministic in both styles (`--format 1.21` lang-style
— the default for new donors — and `--format 1.20` inline-style for 1.20.1
targets; `auto` detects from the target book). `--density` caps the chapter
(the mod's own quests get the cap, prerequisites trim deepest-first);
`--max-depth` caps prerequisite chains. Modules `0x70`–`0x7F` are reserved
for generated content — one module per generated chapter line, so several
donors can coexist in one book.

**1. Preflight.** `doctor` reports OS/arch, env probes and bridge ports. The
pack needs MC 1.20.1 or 1.21.1 with FTB Quests (`v2001.4.22` / `v2101.1.40`
are the pinned format references). Nothing else is required.

**2. Generate → build.** `scan` reads every jar read-only (nested jars
included); `generate` turns the mod's recipe graph into a draft spec:
crafting → item tasks, tag-scoped recipes → item tasks with the tag's
alternatives, smelting chains → observation tasks, uncraftable prerequisites
(ores, mob drops) → their own quests, cross-mod links first-class (a machine
depending on another mod's ingots depends on that quest), a cycle in the
graph is a hard error naming the cycle. Rewards follow the pack scan (item
rewards) plus the XP fallback curve (`50 + 25 × chapterIndex`), scaled by
`--reward` lean/standard/generous. A quest with authored rewards is never
augmented; table-backed rewards and `command`/`custom` rewards are never
generated.

**3. Add to an existing book** — `merge` does it in one command and never
writes the target in place:

```
ftb-questgen merge <existing_book> <donor_book> --out <merged_dir> \
    --chapter oritech        # stem, filename field, or --title regex
```

Generated donors carry computed qid-scheme ids (`7B MM CC TT …`, module
0x70–0x7F) and keep them on merge (conservative renumbering: a re-merge or a
grown chapter renumbers only what moved, so player progress survives). A
foreign donor (not on the scheme) is restamped deterministically with
`--seed`. Referenced reward tables copy in id-preserving (same id + same
content reuses the target's file; same id + different content is refused);
`data.snbt` is never written; backups are written outside the book,
UTC-timestamped. Item validation prefers the pack's item manifest; the live
jar scan is the fallback and the output says which source ran. `--dry-run`
prints the plan.

**4. Verify after boot.** Readiness is not correctness: stop the client
before any write (it re-saves the book on exit), then after the first boot
run `ftb-questgen verify <book-dir>` — it joins the disk book to `GET
/quests` over the quest bridge on the chapter filename and reports missing /
re-id'd / blank title / group fallback / quest-count / extra (exit 1 on any
anomaly, 2 when the bridge is unreachable). A recorded payload
(`--payload FILE`) reconciles offline. **`verify` cannot see a typo'd item
id** (FTB substitutes barrier blocks and still reports a happy count) — the
item manifest check (`spec check`, merge validation) is the offline defense,
and `scripts/testbed_gate.py` (FUQ throwaway server, legacy Python) stays
the LIVE check tier for generated books: Go has no server tier and does not
replace it.

## The id invariant (read this before writing any SNBT)

FTB Quests stores object ids as **signed 64-bit longs** and parses them with
`Long.parseLong(s, 16)`. An id whose first hex digit is `8`–`F` is ≥ 2^63,
throws, and is **silently discarded and regenerated** at load: the chapter
loses its `group:`, every `quest.<id>.*` lang key is orphaned (blank
titles), and saved progress detaches. The book still "loads", so lint and
the health endpoint both look fine.

- Never mint ids by hand. Generated content uses the **computed qid scheme**
  (`7B MM CC TT AAAA BBBB`, module + slot; marker `7B` keeps every id a
  positive long; reward ids allocate from base 10 so they are visually
  distinct from task ids). The seeded sha256 path (`restamp` semantics) is
  only for whole-book restamps and foreign donors — `merge --seed`.
- Go enforces this by construction: `ids.Parse` rejects `>= 2^63`, and lint
  rule **R13** flags any high-bit id as hard.
- If a book arrives from elsewhere, run `ftb-questgen lint <book>` first —
  R13 names the offenders. One donor per mod per book: re-merging an old
  donor reuses ids by design, and the collision refusal says so.

## The offline gates

- `ftb-questgen lint <book>` — R1–R20: id format (R1), dependency targets
  (R2), lang titles (R3), filename match (R4), unprefixed types (R5),
  acyclic deps (R6), comma separators (R7), reward-table resolution (R8),
  templating residue + `TODO:` prose tokens (R9), dangling lang keys (R10),
  group existence (R11/R18), **R13 id < 2^63**, **R14 known task/reward
  types + required fields**, **R15 data.snbt schema** (a typo'd key silently
  uses its default at load), **R16 custom rewards ↔ KubeJS**
  (`FTBQuestsEvents.customReward()` in `kubejs/server_scripts/`, never
  `FTBQuestsKubeJSEvents`), **R17 lang color codes**, **R19 crate rarity
  naming** (common/uncommon/rare/epic/legendary in the table name), **R20
  silent task types** (`stage` is HARD — FTB rewrites it to `custom` and the
  quest can never complete; `location` warns). `--strict` promotes the WARN
  rules; `--kubejs` points at the pack's KubeJS dir for R16.
- `ftb-questgen layout <book>` — pure geometry: overlap (L1, hard), stacked
  decoratives (L2, hard), bounds (L3, hard), orphans (L4, warn), over-long
  edges (L5, warn), adrift images (L8, warn), a dependency line passing
  under an unrelated quest (L9, warn), a redundant dependency implied by a
  sibling (L10, warn). The emitter runs the same gate on its own output —
  placed output must carry zero hard findings.
- `ftb-questgen balance <book>` — the reward review, report-only (exit 0
  whenever a report was produced; `--strict` turns flags into exit 1 for CI;
  never part of the merge gate): per-quest reward counts, XP per chapter
  against the generator's own curve, item count distribution and stack-scale
  rewards, reward-table `P(nothing)`, and the xp/item/table/command mix. The
  same policy file feeds `generate` and `balance`, so the report compares
  against intent.

## Rewards

- **Merging is table-aware by default**: referenced donor tables copy in
  id-preserving; unreferenced ones are dropped and reported. Table-backed
  rewards (`loot`/`choice`/`all_table`) resolve against named tables the
  reviewed spec carries — an unresolvable `table:` ref is a hard build error
  naming the ref, never a silent drop.
- **Loot crates:** name generated crates with a rarity word (R19 warns).
- **Custom rewards** need a KubeJS handler (R16 checks both directions);
  `command` and `custom` rewards are never generated — humans author them in
  a reviewed spec.
- **Balance review:** `ftb-questgen balance <book>` after generation; the
  flags name the quest and reward. Generosity is a build knob (`--reward`),
  not baked into the spec.

Hand-editing SNBT after generation? The references under `references/`
(`snbt-format.md`, `tasks-and-rewards.md`, `styling.md`) are the syntax
source of truth — the lint rules encode them. Note that the Go writer
follows FTB's own canonical serialization (alphabetical keys) for files it
touches, so the game's first in-game edit of a touched file produces no
whole-file diff; untouched files stay byte-identical.

## Fix loop

- Placeholder items → `spec check --items items.json` on the spec before
  build; after merge, the item-manifest check in merge reports unknown ids.
- Title/icon/position edits → stop the client, edit SNBT + lang, relaunch
  (`/ftbquests reload` does NOT re-parse changed chapter files). Re-run the
  gates after every edit; `layout` findings name both ids of an overlap.
- A chapter vanished / lost titles / jumped groups → ids are the suspect:
  `verify` says `re-id'd` or `blank title`, meaning an id ≥ 2^63 was
  regenerated. Rebuild the donor (the qid scheme keeps ids stable) and
  re-merge; do not "restart and hope".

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

- Bar = **generation-safe**: book loads, `verify` clean, lint and layout
  gates clean, a short playtest doesn't break the book. A clean lint is
  necessary, not sufficient — only `verify` proves the game kept the ids,
  and only the testbed tier (`scripts/testbed_gate.py`) catches the
  invalid-item class in a live modded boot. State the bar explicitly; keep a
  human in the loop with findings.
- Bridge tokens are credentials: keep config files out of version control,
  never expose the bridge beyond 127.0.0.1, never point a mutable bridge at a
  real pack. Instance management and quest authoring belong to other skills.

## What lives in this directory

```
SKILL.md                 this file — the Go binary is the tool
references/              SNBT format, task/reward shapes, styling — the
                         syntax source of truth the lint rules encode
scripts/bootstrap.sh     one-time: fetches the vendored FUQ engine into
                         gitignored work/ (needs git + python3; the FUQ
                         checkout is ~2 MB) for the Python tiers below
scripts/questenv.py      shared env/determinism knobs for the Python tiers
scripts/snbtio.py        the vendored engine's SNBT I/O wrapper (used by
                         testbed_gate)
scripts/testbed_gate.py  the LIVE check tier: FUQ throwaway server
                         (portable JDK under work/, explicit --accept-eULA);
                         catches the invalid-item class verify cannot
scripts/verify_load.py   bridge HTTP cross-check, kept for one release of
                         Go-primary use per PLAN §12 (Go `verify` replaces
                         it last)
scripts/selftest.py      slim selftest for the kept Python tiers (the full
                         140-check Python parity suite retired with the
                         pipeline; the Go test suite is the regression gate:
                         cd go/ftb-questgen && go test ./...)
visual/                  opt-in screenshot rig (JDK 21 + Node), unchanged
work/                    gitignored vendored checkouts (bootstrap.sh creates)
```

Deleted with the pipeline (M9 cutover, PLAN §12): the Python
scan/merge/lint/layout/balance scripts and their fixture/golden suites —
`go/ftb-questgen` implements all of it with committed parity fixtures, and
`docs/cutover.md` records the M9 acceptance runs on both toolchains.
