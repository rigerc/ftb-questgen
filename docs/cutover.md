# M9 cutover — parity run and acceptance record (ftb-ques-f9s)

The Phase-1 plan's final milestone (PLAN.md §7 M9, §12): the Go binary takes
over as the primary toolchain, proven on the fixture pipeline (offline, in
the Go test matrix) and on a real pack (manual run, recorded here, not
committed). This document is the acceptance record.

## 1. What the Go binary proved (committed, offline)

`go/ftb-questgen/cmd/ftb-questgen/m9_test.go` drives the full pipeline —
`generate → spec check → build → lint → layout → balance`, plus `merge` into
committed target books — for **three distinct synthetic content mods** with
real recipe graphs, in **both styles** (`--format 1.21` lang-style and
`--format 1.20` inline-style), six runs per stage. The jars are built at
test time with `archive/zip` per the repo fixture convention; the mod
definitions in the test file are the committed fixture:

| mod | exercises |
|---|---|
| `gemworks` | plain crafting/smelting chain (ore → gem → blade → sword), the ubiquitous-intermediate dedup (`minecraft:stick`), the checkmark fallback |
| `weaveworks` | tag recipes (tag ingredient with two alternatives; the uncraftable member becomes a prerequisite quest) |
| `clockworks` | gated on another mod (`neoforge:mod_loaded` conditions; cross-mod prerequisite quests pulled from a `gearworks` jar) |

Per mod × style the test proves: generation deterministic (byte-identical
spec reruns), `spec check` valid with prose warnings only, build
deterministic (byte-identical book trees), lint zero blocking (draft R9
TODO tokens are warnings, §6.8), layout zero hard, balance exit 0 with zero
flags (the generator's own curve must not flag itself), and merge exits 0
into a committed target book (lang-style donor → `testdata/books/merge/
host-crlf-tables`, inline-style donor → `testdata/books/inline`) with the
merged result passing lint (zero blocking), layout (zero hard) and balance
(exit 0). A second test (`TestM9GeneratedSpecsShowTheGraph`) asserts the
chain, the tag prerequisite and the cross-mod gating are actually visible in
the generated specs.

Companion fix: `merge`'s backup unconditionally backed up
`chapter_groups.snbt` whenever groups were added, but an inline-style target
legitimately has none — backup now only copies it when it exists (found by
the inline-merge cases above, fixed with the committed inline book as the
fixture).

## 2. The real-pack parity run (manual, this session, read-only)

Pack: `~/.local/share/PrismLauncher/instances/pack-b-oritech` ("Pack b",
MC 1.21.1 NeoForge — a lang-style 1.21 book). The instance was only read;
the book was copied to a temp dir for every write. Binary built from this
tree at the M9 commits.

### Go pipeline (module 0x70 was already consumed by the pack's own generated chapter, so the run used 0x71–0x73)

`scan` → `pack manifest build` → `generate --density 16 --module 0x71|0x72|0x73`
→ `spec check --items` → `build --format 1.21` → `lint` → `layout` →
`balance` → three sequential `merge`s into the book copy → gates on the
final book.

| stage | oritech (0x71) | farmersdelight (0x72) | buildinggadgets2 (0x73) |
|---|---|---|---|
| scan (whole pack) | 265 mods, 307 jars + 347 nested, 21 033 items, 27 511 recipes, 2 679 tags | same | same |
| generate (density 16) | 16 quests (16 mod, 0 prereq) from 478 recipes | 16 quests (16 mod, 0 prereq) from 248 recipes | 16 quests (6 mod, 10 prereq) from 6 recipes |
| spec check | valid; all 16 ids known to manifest; 16 TODO prose warns | same | same |
| build | lint 16 findings / 0 blocking; layout 16 / 0 hard; balance 0 flags | 16 / 0; 15 / 0; 0 flags | 16 / 0; 8 / 0; 0 flags |
| determinism | spec + book reruns byte-identical | byte-identical | byte-identical |
| merge | group REUSED (`49DD61BB63285085`, the book's existing ORITECH group) | group added `7B72000100000001` | group added `7B73000100000001` |

Final gates on the merged 29-chapter book: lint **0 blocking**, layout
**0 hard**, balance 115 flags (the real book's pre-existing rewards —
report-only, exit 0). `diff -rq` between the original book copy and the
merged book shows exactly the three added chapters plus the two files merge
must touch (`chapter_groups.snbt`, `lang/en_us.snbt`); every other file is
byte-identical (the §6.2 untouched-byte contract at real-pack scale). Go's
per-chapter quest counts sum to 851 and agree chapter-for-chapter with a
parse through the vendored FUQ `snbt.py`.

### Python toolchain (same pack, same three mods, same caps)

`generate_book.sh --generator derive --mod <mod> --module 0x7X --max-quests 16`
(the FUQ recipe-graph drafter — the comparable path; AutoQuestGen was not
run) → its built-in lint → `merge_book.py` ×3 sequential into a book copy →
`balance_report.py`.

| stage | oritech | farmersdelight | buildinggadgets2 |
|---|---|---|---|
| donor | 16 quests, module 0x71, group `7B71000100000001`, lint 0 hard / 0 warn | 16 quests, 0x72, 0 hard | **2 quests** (checkmark stubs), 0x73, 0 hard |
| merge | group reused — the SAME `49DD61BB63285085` the Go merge reused | group added `7B72000100000001` (same id as Go) | group added `7B73000100000001` (same id as Go) |
| final | lint 0 hard, layout warns only; balance_report 172–174 flags | | |

The Python `balance_report` summary counts 837 quests where the book has
851 (FUQ parse and Go agree) — its regex parser's documented undercount, an
oracle scar, not a Go defect.

### Structural diff (script in the run dir, `structural_diff.py`; FUQ `snbt.loads` on both sides)

Keyed on titles; ids are on the same qid scheme in both toolchains and
match module-for-module.

- **oritech**: 16 vs 16 quests, **zero shared titles** — the two drafters
  rank and select differently (Python collapses variant families; Go
  deliberately does not, §8). Dependency shape: Python keeps 16 edges at
  its cap; Go's `--density 16` produced a FLAT chapter (0 edges) because
  the Go cap semantics trim prerequisite quests to keep the mod spine —
  at `--density 60` the Go chapter has 60 quests with 19 dependency edges
  (the chains are in the graph; see §4, gap 4).
- **farmersdelight**: 16 vs 16, zero shared titles; Go picked
  cabinet/sign-canvas families (6 edges), Python picked cooking chains
  (rice → cooked rice, tomato → sauce, 4 edges).
- **buildinggadgets2**: Go reads the mod's 6 recipe files into 16 quests
  with real item tasks and cross-mod prerequisites (Diamond, Emerald,
  Ender Pearl, iron ingots — 25 edges); Python's `derive_chapter` could not
  read them and emitted 2 checkmark stubs. **Go is strictly better here.**
- Task items: where both tools read a recipe, tasks agree (item ids
  identical); Python falls back to `<checkmark>` tasks where Go emits real
  item tasks (Plastic Sheet, Arcane Augment Station).
- The shared book-level artifacts converge exactly: same group ids, same
  qid modules, same group-reuse decision on the real book.

## 3. Gaps found and what was done

1. **`generate` nondeterminism on real packs (FIXED, committed).** The
   depth pass iterated a Go map, but FUQ's in-stack rule makes a memoized
   depth depend on where the recursion enters a conversion cycle (storage
   pairs are pruned only after depth). Two runs picked different quest
   sets — a paint variant flipped between oritech runs. Fix: iterate the
   depth pass in byte order (the same pinning the reciprocal-pruning pass
   already applies) + regression test `TestStoragePairDepthPinnedByteOrder`.
   After the fix: spec and book reruns byte-identical on the real pack.
2. **`merge` backup crash on targets without `chapter_groups.snbt` (FIXED,
   committed)** — see §1.
3. **`layout` CLI not wired (FIXED, committed)** — the M3 gate had no
   subcommand; M9's pipeline needs it.
4. **`--density` cap semantics (REPORTED, open question).** Go caps the
   mod's own quests and trims prerequisite quests to keep the chapter at
   the cap — at tight caps this flattens the chapter (oritech at 16: zero
   edges). The oracle's `--max-quests` keeps the shape of the tree
   (tier-proportional pick across the whole closure). Changing this is a
   selection-pipeline redesign, not a bug fix.
5. **Draft selection heuristics diverge from `derive_chapter` (REPORTED).**
   Variant-family collapsing is deliberately absent (§8 documented
   divergence) and the tier ranking differs, so the two drafters select
   different quest sets from the same graph. Acceptable: generated specs
   are drafts for human review, and Go reads more recipes than the oracle
   (buildinggadgets2). Worth a deliberate decision if draft overlap ever
   matters.

## 4. Cutover state (PLAN.md §12)

| §12 step | status |
|---|---|
| 1. Both toolchains, same three mods, structural diff | done — this document (§2); committed-fixture pipeline proof in the Go test matrix (§1) |
| 2. Keep `verify_load.py` for one release as a cross-check | kept — retire after one release of Go-primary use |
| 2. Keep the testbed gate as the live check for generated books | kept — `testbed_gate.py` stays the live tier; Go `verify` (two GETs) does not replace it, and neither catches the invalid-item class offline |
| 3. Move SKILL.md to the binary | done — the in-repo `skill/SKILL.md` snapshot now IS the Go-binary skill doc (the `docs/cutover/SKILL.md` text, applied 2026-12-10), and the Python pipeline scripts were retired from it (kept tiers: `testbed_gate.py`, `verify_load.py`, `snbtio.py`, slim `selftest.py`); applying the same doc to the canonical skill in the `minecraft` repo remains a user step (read-only from this repo) |

What remains for the user: apply the Go-binary SKILL.md upstream (the text
is `docs/cutover/SKILL.md`, identical to the in-repo `skill/SKILL.md`), then
after one release retire `verify_load.py` (Go `verify` replaces it; the
testbed tier stays).
