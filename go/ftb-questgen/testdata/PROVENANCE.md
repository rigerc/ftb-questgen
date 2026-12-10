# testdata provenance

Every fixture book here must be traceable, and small. Record:

| path | source | stripped |
|---|---|---|
| `books/host-crlf/` | skill fixture `skill/scripts/tests/fixtures/host-crlf` — crafted host book, CRLF, synthetic `1A…` ids | all content synthetic |
| `books/donor/` | skill fixture `skill/scripts/tests/fixtures/donor` — crafted LF donor book incl. a `table_id: 2492709722703021786L` reward | all content synthetic |
| `books/merged/` | skill selftest golden `skill/scripts/tests/golden/merged` — merge output, CRLF; its `lang/en_us.snbt` carries the known stray-comma defect (preserved verbatim by the parser, not fixed here) | ids restamped by the merge tool |
| `books/inline/` | crafted inline-style book (no lang dir, title/description in the chapter) | all content synthetic |
| `books/case-collision/` | crafted from `books/host-crlf/chapters/welcome.snbt`: `Caps.snbt` + `caps.snbt` must fail to load | — |
| `books/qbedit-grid/chapters/from_nothing.snbt` | vendored qbedit study copy (MIT) `snbt/test_chapter.snbt` — a real hand-made grid chapter (Ex Nihilo Ad Omnia "From Nothing", 29 quests), renamed to its `filename` field; the M3 real-grid layout donor | none |
| `books/defects/<rule>/` (r1–r13) | crafted one-book-per-rule negative fixtures (M2, PLAN §10, issue ftb-ques-ist), including the pack-b defect shapes (high-bit id in r13, templating residue in r9, dangling `table_id` in r8); each was run through the Python oracle first — `internal/gates` defects_test.go records the oracle's printed findings per fixture | all content synthetic |
| `snbt/test_rt.snbt` | vendored qbedit study copy (MIT, gitignored) — Quantum Skies v0.7.0 `introduction` chapter, multi-line LF | none |
| `snbt/test_rt2.snbt` | same chapter in qbedit's single-line form (no trailing newline, `\r` escapes inside strings) | none |
| `snbt/edge_lf.snbt` / `snbt/edge_crlf.snbt` | crafted edge fixture: comments, escapes, unicode, number suffixes, empty containers, quoted keys, `-`/`#` no-id forms, trailing comma; identical content in LF and CRLF | all content synthetic |

## merge/ fixtures (internal/merge, M5)

Crafted small books exercising the merge semantics (PLAN §7 M5, rewards epic
ftb-ques-4vq.4); all content synthetic. The host is CRLF so the merge's
line-ending policy is observable; donors are LF, the form `build` writes.

| path | covers |
|---|---|
| `merge/host-crlf-tables/` | CRLF target book with one reward table (`kit.snbt`, id `2297E2492DE046DA`, long `2492709722703021786`), group `1A1A…` titled `GETTING STARTED` in lang | all content synthetic |
| `merge/donor-reuse/` | qid donor (module `0x72`): its `kit.snbt` carries the SAME id and SAME parsed content as the host's but different bytes (key order) — merge must reuse the host file; `orphan_crate.snbt` is referenced by nothing — dropped and reported | all content synthetic |
| `merge/donor-collision/` | same donor shape, but `kit.snbt` differs in content (`loot_size: 2`) — merge hard-errors, never silently re-ids or overwrites | all content synthetic |
| `merge/donor-group-reuse/` | qid donor (module `0x71`) whose group title `getting started!` matches the host's `GETTING STARTED` after normalization — the host group is reused, the donor group is not added | all content synthetic |
| `merge/donor-foreign/` | non-scheme ids (`5C2B…`) — the seeded restamp path (`--seed`); its loot reward references the host kit table by long, which must still resolve (table ids are uids, never restamped) | all content synthetic |

## layout/ fixtures (internal/layout, M3)

Single chapter files (the geometry gate runs per chapter); each was run
through the canonical Python oracle first
(`minecraft/.agnostic-ai/skills/questgen/scripts/layout_check.py`, the copy
with the FUQ L9/L10 rules) and the oracle's printed findings are pinned in
`internal/layout/layout_test.go`. The `testdata/.gitattributes` `*.snbt -text`
rule covers this directory too.

| path | covers |
|---|---|
| `layout/touching.snbt` | nodes exactly one grid cell apart (`max(dx,dy)/min(size) == 1.0`, the PLAN §0 floor) must PASS — no findings |
| `layout/overlap.snbt` | two nodes closer than `0.75 × min(size)` in both axes: hard L1 naming both ids |
| `layout/stacked.snbt` | two quests at the same x/y: hard L2; the decorative image also parked at `0,0` is NOT a node and is not flagged |
| `layout/decor.snbt` | three decorative images (two stacked at `0,0`, one without x/y) must PASS — never nodes |
| `layout/orphan.snbt` | a quest with no dependency edge in or out: warn L4 |
| `layout/crossing.snbt` | a dependency line passing under an unrelated quest: warn L9 |
| `layout/redundant.snbt` | a dependency already implied by a sibling dependency: warn L10 (and the L10 finding shadows the L9 crossing on the same edge, as in the oracle) |
| `layout/hidden.snbt` | same shape as `crossing.snbt` with `default_hide_dependency_lines: true` — L9 must not fire (nothing is drawn) |

- **source**: pack + version, or the generator and seed that produced it.
- **stripped**: what was removed (instance settings, `options.txt`, player data).
- Real books can carry a modpack's content; do not commit one whose licence you
  cannot state.

## pack/ fixtures (internal/pack)

All synthetic, hand-written for the detect/scan acceptance criteria
(issues ftb-ques-9x9, ftb-ques-sc6). Manifests and metadata are structurally
real (field names match Prism/CurseForge formats) but stripped to the fields
the code reads; jar files are text placeholders, not zip archives.

| path | covers |
|---|---|
| `pack/detect/prism/` | Prism claim via mmc-pack.json content peek; instance.cfg name |
| `pack/detect/cf-instance/` | CurseForge claim via minecraftinstance.json (installedAddons/baseModLoader) |
| `pack/detect/cf-manifest/` | CurseForge claim via manifest.json manifestType == "minecraftModpack" |
| `pack/detect/prism-and-cf/` | source priority: Prism mmc-pack.json wins over CF manifests |
| `pack/detect/wrong-type/` | manifest.json with manifestType != "minecraftModpack" is not claimed |
| `pack/detect/junk-manifests/` | filenames alone never claim; unparseable/wrong-shape manifests rejected |
| `pack/detect/prism-child/` | Detect walks up from `.minecraft` to the instance root |
| `pack/scan/corrupt-index/` | one unreadable metadata file warns and the scan continues |
| `pack/scan/prism-no-index/` | .index absent → jar-filename fallback, no warnings |
| `pack/scan/mmc-unreadable/` | detected (peek claims) but unreadable mmc-pack.json → error |
| `pack/scan/cf-unreadable/` | detected but unreadable manifest.json → error |
| `pack/scan/jars-only/` | no manifest anywhere → warned jar-filename-only scan |
| `books/defects/r13/reward_tables/badcrate.snbt` | high-bit TABLE id (R13 over reward_tables/): Go-beyond-oracle, Python's R13 scans chapters+lang only (§6.13) |
| `pack/scan/prism-minecraft-layout/` | current Prism layout `<instance>/minecraft/mods(+/.index)` — dni found the old `.minecraft`-only chain scanned zero mods there |

## specs/ and golden/build/ (internal/spec + internal/emit, M4)

| path | source | stripped |
|---|---|---|
| `specs/twenty_quests.json` | crafted 20-quest examplemod questline (2 chapters, 12+8 quests): all 12 task and 12 reward types exercised, 3 authored `tables:` blocks (spec/chapter/quest level), authored + templated titles, `TODO:<key>` draft tokens | all content synthetic |
| `golden/build/lang/` | `internal/emit` build of `specs/twenty_quests.json`, lang-style (1.21); regenerate with `go test ./internal/emit -run TestGoldenBooks -update`; ids are computed qids (module 0x70), no seed | generated, committed byte-identical |
| `golden/build/inline/` | same spec, inline-style (1.20): text stays in the chapters, no lang dir | generated, committed byte-identical |
