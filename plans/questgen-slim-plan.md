# QuestGen slim + deterministic — plan

Status: **implemented (phases 0–4), pending review**
Follows: `docs/plans/questgen-skill-fixes.md` (P0 landed in `9d0306e`)
Source runs: pack-b three-questline run; 48-assertion `selftest.py`; measured artifact sizes below.

## 0. Goal

The skill has exactly one job: **generate questlines for mods, and create or update a quest
book**. Everything else it grew — a visual QA rig, launcher plumbing, artwork packaging — is
either optional polish or another skill's responsibility.

Target end state:

| | today | target |
|---|---|---|
| runtimes required for the core path | Python 3.13 + Node ≥18 + JDK 21 | **Python 3.13 only** |
| scripts | 14 files, 3 541 lines | ~9 files, ~1 600 lines |
| commands in the happy path | 9+ (incl. bootstrap, launch, render, review) | **4** |
| bytes written per generated questline | 95 MB (art pack) | **76 KB** |
| default test suite | ~2–4 s, partly subprocess-bound | **< 2 s, byte-reproducible** |

Non-goals: replacing AutoQuestGen, hand-authoring quests (`ftb-quests` owns that), launcher
management (`prismmcp`/`trident` own that), and pixel-perfect visual QA (demoted, see §4).

## 1. Where the weight is

Measured on this machine, from the real run:

| artifact | size / count | what happens to it |
|---|---|---|
| quest book itself | 4–6 chapters, ~100 KB | kept |
| `AutoQuestGen-Art.zip` | **95 MB** (99.9 % of output) | stripped by `prep_donor.py` anyway |
| chapters generated vs merged | 6 → **1** | 5 discarded |
| shop chapter | 1 + its group + 4 reward tables | always discarded |
| renders | 24 × 5.5 MB ≈ **132 MB** | eyeballed once, never reused |
| `--artwork stock --no-animations` output | **76 KB, no `resourcepacks/`** | verified on a 1-jar mods dir |

Line counts:

```
merge_book.py 465   prep_donor.py 434   selftest.py 565   snbt_lint.py 359
snbt_upconvert.py 337   verify_load.py 212   build-bridge.py 197
missing_item_resolver.py 186   normalize_newlines.py 105   render_chapters.mjs 52
bootstrap.sh 87   list_goals.py 88   generate_book.sh 84   ftb_ids.py 99
```

The visual rig (`build-bridge.py` + `render_chapters.mjs` + most of `bootstrap.sh` + ~70 lines
of SKILL.md) exists to produce PNGs that a human looks at. It is the largest non-core mass.

## 2. Cut list

| # | Cut | Evidence | What is lost |
|---|---|---|---|
| C1 | **Screenshot rig out of the core path** → `visual/`, opt-in (§4) | `verify_load.py` already catches missing/re-id'd/blank-title/group-fallback in one HTTP call | pixel aesthetics |
| C2 | **Artwork off by default**: `--artwork stock --no-animations` | 95 MB → **76 KB**; merges strip decorations | decorative dividers/frames |
| C3 | **Shop off by default** | `generate_book.sh` adds `--shop` today; no run has ever kept it | emerald shop chapter |
| C4 | **Fold `prep_donor.py` into `merge_book.py --chapter`** | 899 lines across two stages + a temp dir; the run hit "stale prepped donor" twice | nothing |
| C5 | **Restamp at generation, not at merge** | every AutoQuestGen book uses the *same* chapter ids (`ch4 = 7C2B54A950662844` across 4 donors) — re-id is load-bearing only because of that | needs ~20 lines (`restamp_book.py`) |
| C6 | **Launcher specifics → delegate** | Trident `persist/`/binpatch/`trident run` is 15 lines of trivia unrelated to making books | one doc section |
| C7 | **Small**: fold `normalize_newlines.py` into `verify_load.py --check-endings`; drop `donor.json` (no intermediate donor anymore); drop lint **R12** once the upconverter fix is in; drop the "1.20.1 generate-only" class | C4 removes the staleness `donor.json` guarded; R12 only describes legacy donors | a flag and a file |
| C8 | **Reward tables only when they are used**: AutoQuestGen always writes 4 tables × 15 entries; a merge donor's `table_id` rewards are stripped anyway | measured in §1's 76 KB build (12 unused files per donor) | nothing for merge donors; standalone books keep tables |

Keep, do not cut: `snbt_upconvert` (AutoQuestGen emits 1.20.1 format), `missing_item_resolver`
(placeholders render "?"), `ftb_ids` + **R13/R11/R8** (the three rules that predicted every real
failure), `verify_load` (the only proof the game kept the ids).

## 3. Target shape

```
questgen/
├── SKILL.md                 ~90 lines: when to use, 4 commands, id invariant, quality bar
├── scripts/
│   ├── generate_book.sh     mods → one mod's donor book (no art, no shop)
│   ├── scan_mods_dir.py     flatten nested jars, fresh symlinks, validate
│   ├── restamp_book.py      deterministic per-mod ids (replaces prep's re-id)
│   ├── snbt_upconvert.py    compat shim
│   ├── missing_item_resolver.py
│   ├── snbt_lint.py         R1–R11, R13
│   ├── ftb_ids.py
│   ├── layout_check.py      offline geometry gate (new, §4.2)
│   ├── merge_book.py        select + prune + merge in one command
│   ├── verify_load.py       disk vs GET /quests (+ --check-endings)
│   └── selftest.py          tiered, deterministic
└── visual/                  optional, not imported by anything above
    ├── bootstrap-visual.sh  clone bridge repo, compile jar (JDK 21 only here)
    ├── build-bridge.py
    └── render_chapters.mjs  contact sheet + failing chapters only
```

Happy path:

```
generate_book.sh <pack>/minecraft out --mod oritech
merge_book.py    <book> out --chapter "Oritech" --group ORITECH   # lint + layout gate inside
# boot once
verify_load.py   <instance>/minecraft
```

## 4. Screenshot verification harness — streamlined

### 4.1 Split structure from aesthetics

The old loop used pixels to answer two different questions:

1. *Is the layout structurally sound?* — overlapping nodes, out-of-viewport nodes, orphan
   quests, absurdly long dependency lines, truncated titles. **This is pure geometry** and can
   be computed from `x:`/`y:`/`size:` in the SNBT, offline, with zero boot time.
2. *Does it look good?* — wrong icon, ugly art, cramped spacing. This needs eyes.

Only (2) belongs in the visual rig. That alone removes the rig from the pipeline.

### 4.2 `layout_check.py` — the deterministic replacement (offline)

```
python3 scripts/layout_check.py <book_or_donor> [--json] [--max-overlaps 0] [--margin 20]
```

Parses each chapter's quest blocks (`id`, `x`, `y`, `size`, `dependencies`, `title`) and reports:

| check | rule | severity |
|---|---|---|
| overlap | axis-aligned boxes of two nodes intersect (`|dx| < (si+sj)/2` and `|dy| < (si+sj)/2`) | hard |
| stacked | two quests share exact `x`/`y` | hard |
| out of bounds | a node's box exceeds the chapter content bbox by `--margin` units | hard |
| orphan | a node with no dependency edge in *and* no edge out inside the chapter | warn |
| long edge | a dependency line longer than `3 × median` (reads as spaghetti) | warn |
| title overflow | estimated text width (`len(title) × size × 0.55`) > `1.6 × size` | warn |
| missing icon | `icon`/task item not in the target pack's jar index (reuses the resolver) | warn |

It is a **pure function of file contents**: no game, no network, no timing, so it is trivially
testable with synthetic coordinate fixtures and belongs in `selftest.py`'s fast tier.

Acceptance: on the three pack-b donors it reports 0 hard findings, and on a fixture with two
nodes at the same coordinates it fails with their ids.

### 4.3 Rendering — on demand, for failures only

- A single **contact sheet** (all chapters at fit-zoom, downscaled) for the first pass, plus a
  full-size PNG **only for chapters `layout_check` or `verify_load` flagged**.
- `report.json` gains `contentBounds`, `viewport`, `outOfViewport[]`; the boolean `clipped`
  goes away (in the run it said `false` while the node looked clipped, because the report had
  silently resolved a *different* chapter id — the report must echo the requested id/title).
- Renders are deleted after review; the contact sheet + `report.json` + `findings.md` are the
  retained artifacts.
- Do not run renders while a merge is in flight (§ the stale-book class of bug).

### 4.4 What "deterministic" can mean for pixels

Pixels are never byte-stable, so pin what can be pinned and tolerate the rest:

| factor | control |
|---|---|
| GUI scale | pin `guiScale: 2` in the render request; assert the returned `guiScale` |
| window size | pin 1280×720 (the run captured 2560×1440) |
| zoom | `fit: true`, record the resolved zoom in the report |
| world/time | GUI-only capture, but `pause_game: true` in `data.snbt` for the test world |
| capture timing | poll `/client/state` for `captureBusy == false` and `ready == true`; never `sleep` |
| focus | assert `window.focused` before capture (`xdotool windowactivate` if false) |
| animations | generate with `--no-animations`; no shader packs on the test instance |
| comparison | downscale to 320 px, compare a perceptual hash with a Hamming threshold (not bytes) |

Goldens, if wanted: 320 px thumbs (~20 KB × 24 ≈ 0.5 MB) + pHash, not full PNGs.

### 4.5 Setup cost moves behind a flag

`bootstrap.sh` keeps only AutoQuestGen + venv. A separate `visual/bootstrap-visual.sh` clones
the bridge repo and compiles the jar, and only that path needs JDK 21 + Node. Drop the MCP
companion (`ftbquests-plugin/mcp-server` smoke test) entirely — it duplicates the REST API —
and drop the mcpfabric `/rpc` table from SKILL.md; if a world must be created, that is one
mcpfabric call, or use an existing test world.

Acceptance: `python3 scripts/selftest.py` works on a machine with no JDK and no Node.

## 5. Test streamlining + determinism

### 5.1 Determinism contract

| source | today | control |
|---|---|---|
| `ftb_ids.new_id()` | `secrets` unless `--seed` | `--seed` / `QUESTGEN_ID_SEED` |
| `datetime.now()` | backup dir, `donor.json.created` | `QUESTGEN_NOW` |
| absolute paths in output | `donor.json.book`, printed book/backup paths | store relative; normalise in snapshots |
| `pgrep -af java` | environment-dependent | `QUESTGEN_SKIP_LIVE_CHECK=1` |
| `set` iteration | CPython order | `sorted()` at every output; `PYTHONHASHSEED=0` in the runner |
| backup dir | `%Y%m%d-%H%M%S` + `mkdir()` | **bug**: two merges in one second raise `FileExistsError`; add `-2` suffix |

### 5.2 Harness shape

- **In-process calls**: every script has `main(argv)`; call it through a `call()` helper that
  catches `SystemExit`. Removes ~15 process spawns and gives real tracebacks. Keep two
  subprocess tests that only prove the CLIs still work.
- **File fixtures** on disk (`tests/fixtures/donor/`, `tests/fixtures/host-crlf/`) instead of
  f-string templates. Two `\t`-vs-tab bugs in one session is enough.
- **Table-driven lint cases**: `[(name, mutation, expected_code)]` over one base fixture.
- **Three tiers**, one entry point: `unit` (<0.5 s) / `contract` (~2 s, default) /
  `integration` (~30 s, opt-in: real AutoQuestGen on a 1-jar mods dir, then merge).
  Runner flags: `--tier`, `--json` (CI), `--keep` (leave the temp tree for inspection).
- pytest (`tmp_path`, `monkeypatch`, `parametrize`) if a dev dependency is acceptable — the
  suite drops from ~565 to ~200 lines. Otherwise keep stdlib and the same shape.

### 5.3 The two tests that define "deterministic"

1. **Double-run diff**: run generate-less prep+merge twice with the same seed and frozen
   `QUESTGEN_NOW`, hash the file tree, assert equality.
2. **Golden snapshot**: one checked-in `tests/golden/{merged,prepped}/` compared byte-for-byte
   after relativising paths and dropping `created`. Property assertions say "it behaves";
   goldens say "the output drifted".

`layout_check` is a pure function, so it gets coordinate fixtures (known overlap, known
out-of-bounds, known orphan) and needs no golden files at all.

### 5.4 What not to test

- AutoQuestGen's own layout, artwork or title logic — upstream, pinned, and slow to run.
- Screenshot rendering — needs a JVM, a game and a boot. `verify_load` is unit-tested on the
  `disk_chapters` / `live_chapters` mapping only; pixels stay manual.
- One contract test per guarantee is enough: every fixture book must be lint-clean and every
  id `< 2^63`.

### 5.5 Budget

| tier | target | contents |
|---|---|---|
| unit | < 0.5 s | ids, lint table, upconvert move, layout geometry |
| contract | < 2 s | prep+merge in one command, CRLF, group reuse, determinism double-run, golden |
| integration | < 45 s | 76 KB AutoQuestGen build + merge + lint |
| visual (manual) | minutes | contact sheet + failing chapters only |

## 6. Sequencing

| phase | work | acceptance | status |
|---|---|---|---|
| 0 | Determinism knobs (`QUESTGEN_ID_SEED`, `QUESTGEN_NOW`, `QUESTGEN_SKIP_LIVE_CHECK`), backup-collision fix, relative paths in output | `selftest.py` passes twice in a row with identical trees | ✅ done |
| 1 | `restamp_book.py`; fold prep into `merge_book.py --chapter`; drop `donor.json` | one command merges a chapter; no temp donor dir; selftest updated | ✅ done |
| 2 | `layout_check.py` (offline) + contact-sheet render mode; move bridge to `visual/`; `bootstrap.sh` loses JDK/Node | selftest runs with no JDK/Node; donors report 0 hard geometry findings | ✅ done |
| 3 | Test refactor: tiers, file fixtures, lint table, double-run + golden | default suite < 2 s, byte-reproducible | ✅ done (75 checks, ~0.1 s) |
| 4 | SKILL.md rewrite (~90 lines), drop R12/1.20.1 class/launcher section; `generate_book.sh` defaults: no shop, stock art | docs match the four commands | ✅ done (SKILL.md 271 → 117 lines) |

Phases 0–1 are mechanical and testable offline; phase 2 is the only one needing the game, and
only to regenerate the contact-sheet fixtures once.

## 7. Risks

- **Cross-pack donor items.** `--validate-items` stays (default-on when the target pack is
  given). C5 makes ids per-mod but does not make items portable.
- **Restamp changes ids for existing donors**, so re-merging an old donor into a book that
  already has it will collide. Document "one donor per mod per book"; the collision refusal
  already says what to do.
- **Losing screenshot QA.** Mitigated by `layout_check` (structure) + a contact sheet
  (aesthetics) instead of 24 full-size PNGs; the rig remains available for releases.
- **Removing `prep_donor.py` as a command** breaks muscle memory — keep it as a hidden shim
  that calls `merge_book.py --chapter` for one release.

## 8. Not in scope

- Modifying AutoQuestGen (restamp lives in this skill).
- Replacing the REST bridge with the MCP companion, or vice versa.
- Quest content design (progression quality, rewards balance) — AutoQuestGen's job.
