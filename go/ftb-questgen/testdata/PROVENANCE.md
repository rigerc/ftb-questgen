# testdata provenance

Every fixture book here must be traceable, and small. Record:

| path | source | stripped |
|---|---|---|
| `books/host-crlf/` | skill fixture `skill/scripts/tests/fixtures/host-crlf` — crafted host book, CRLF, synthetic `1A…` ids | all content synthetic |
| `books/donor/` | skill fixture `skill/scripts/tests/fixtures/donor` — crafted LF donor book incl. a `table_id: 2492709722703021786L` reward | all content synthetic |
| `books/merged/` | skill selftest golden `skill/scripts/tests/golden/merged` — merge output, CRLF; its `lang/en_us.snbt` carries the known stray-comma defect (preserved verbatim by the parser, not fixed here) | ids restamped by the merge tool |
| `books/inline/` | crafted inline-style book (no lang dir, title/description in the chapter) | all content synthetic |
| `books/case-collision/` | crafted from `books/host-crlf/chapters/welcome.snbt`: `Caps.snbt` + `caps.snbt` must fail to load | — |
| `books/defects/<rule>/` (r1–r13) | crafted one-book-per-rule negative fixtures (M2, PLAN §10, issue ftb-ques-ist), including the pack-b defect shapes (high-bit id in r13, templating residue in r9, dangling `table_id` in r8); each was run through the Python oracle first — `internal/gates` defects_test.go records the oracle's printed findings per fixture | all content synthetic |
| `snbt/test_rt.snbt` | vendored qbedit study copy (MIT, gitignored) — Quantum Skies v0.7.0 `introduction` chapter, multi-line LF | none |
| `snbt/test_rt2.snbt` | same chapter in qbedit's single-line form (no trailing newline, `\r` escapes inside strings) | none |
| `snbt/edge_lf.snbt` / `snbt/edge_crlf.snbt` | crafted edge fixture: comments, escapes, unicode, number suffixes, empty containers, quoted keys, `-`/`#` no-id forms, trailing comma; identical content in LF and CRLF | all content synthetic |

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
