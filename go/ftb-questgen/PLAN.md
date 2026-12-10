# ftb-questgen — implementation plan

Status: **M0 skeleton** · target: FTB Quests for **1.20.1 (Forge)** and **1.21.1 (NeoForge)**
· hosts: **Linux, macOS, Windows**

A single static binary that generates one mod's questline as a **donor book**, merges it
into an existing FTB Quests book, and gates the result offline — with no Python, Node, JDK,
shell, or launcher on the path.

## 0. Why, and what this is not

The Python toolchain does the job, but it is 4.1k lines of glue plus a 26k-line vendored
generator, and the generator's own build path executes ~35 % of it (measured: 195/822
functions, 8,352/23,848 lines). Porting that 35 % keeps the complexity and loses upstream
fixes. So:

> **This is a clean-room generator plus the book-side tools.** It does not port
> AutoQuestGen's heuristics. AutoQuestGen stays useful as an optional *draft* source:
> generate once with upstream, export the chapter as a spec, edit the spec.

Measured facts this plan is built on (from the `pack-b` runs, the Python skill, and the
pinned FTB Quests source below):

| fact | value |
|---|---|
| real FTB ids | signed 64-bit, written `String.format("%016X", id)` |
| ids FTB itself mints | `Math.abs(RAND.nextLong())` → `[0, 2^63)`; 0 and 1 reserved |
| what a bad id does | `Long.parseLong(s,16)` overflows; `parseHexId` returns empty, `parseCodeString` returns 0 → object regenerated |
| real node spacing floor | `max(dx,dy)/min(size) == 1.0` (donors 1.115) |
| overlap threshold that holds | `< 0.75 × min(size)` in both axes |
| decorative image blocks | share ids and x/y, stacked at `0,0` — never nodes |
| stable load check | `GET /quests`, joined on chapter `filename` |
| generated book size (no art, no shop) | ~76 KB |

## 1. Reference sources (authoritative)

Two sources, both pinned. The in-skill references now document the format better than our
earlier prose, and the upstream source settles the remaining questions.

| source | pin | use |
|---|---|---|
| `skills/questgen/references/snbt-format.md` | current skill | SNBT grammar, id format, item-object shapes, localization file layout |
| `skills/questgen/references/tasks-and-rewards.md` | current skill | 11 task types, 12 reward types, required fields per type |
| `skills/questgen/references/styling.md` | current skill | shapes, sizes, themes, color/icon modifiers |
| `FTBTeam/FTB-Quests` | tag **`v2101.1.40`** (1.21.1) | `BaseQuestFile`, `QuestObjectBase`, `Chapter`, `Quest`, `Task`, `Reward`, `TranslationKey` |
| `FTBTeam/FTB-Quests` | tag **`v2001.4.22`** (1.20.1) | same, for the inline-text generation |

**Do not use `main`.** It is the MC 26.1 line (mod version 10) and has moved on from the
format we write; it is useful only to see where the format is going.

What the pinned source settles, and what it corrected in the earlier plan:

1. **`BaseQuestFile.VERSION == 13` at *both* pins.** The earlier "v12 for 1.20.1, v13 for
   1.21" assumption was wrong. The difference between the generations is **where text
   lives**, not the file version: 1.20.1 has no `translation` package and keeps `title` /
   `description` inline; 1.21.1 moves them to `lang/<locale>.snbt` and *migrates* inline
   values it still finds. So format detection is **structural**: a `lang/en_us.snbt` with
   `chapter.*` / `quest.*` keys means lang-style; otherwise inline-style. `--format auto`
   must look at the files, not only the number.
2. **Ids.** Generation is `Math.abs(RAND.nextLong())` — every id FTB mints is `< 2^63`, and
   `0` / `1` are skipped. Parsing is `Long.parseLong(s, 16)`; overflow is swallowed
   (`parseHexId` → empty, `parseCodeString` → `0`), which is precisely why a high-bit id is
   regenerated instead of rejected. Our minting must produce `[2, 2^63)`, and `ids.Parse`
   must reject `>= 2^63`.
3. **Translation keys are a closed set.** `TranslationKey` is exactly `title`,
   `quest_subtitle`, `quest_desc`, `chapter_subtitle`. Titles are strings,
   `quest_desc`/`chapter_subtitle` are lists. There is **no `task.<id>.title` key** — task
   titles are inline fields. (The old Python upconverter wrote `task.*` keys; that path is
   gone.)
4. **The game rewrites books it disagrees with.** `fileVersion != VERSION → markDirty()`, so
   opening an old book in a newer FTB silently rewrites it on exit. A tool that writes a
   format the pack's FTB does not use will be "fixed" by the game, not by us.
5. **The game renames case-colliding chapter files** (`checkAndFixFileCase`). We error
   instead — explicit beats silent rename.
6. **`parseCodeString` accepts `-` and a `#`-prefixed id** as "no id". The parser must
   tolerate both forms on read and never emit them.

## 2. Goals

- **Native output for the target style.** 1.21-style books get lang keys from the start;
  1.20-style books stay inline. No upconverter step in either direction.
- **Spec-driven content.** A reviewable JSON (later YAML) file per mod: stages → quests →
  tasks/rewards/deps. Prose is authored by a human or an LLM; the binary does not invent it.
- **Deterministic.** Same spec + same pack + same seed ⇒ byte-identical book. No map-order
  output, no time-dependent content, no unseeded ids.
- **Portable.** One binary per GOOS, no shell-outs, no launcher assumptions, no POSIX-only
  calls, no fixed paths. §4 is a contract, not an aspiration.
- **Gates in the binary.** Lint, geometry, reward balance and load verification are
  subcommands, so the same rules run in CI and in an agent session.

## 3. Non-goals

- GUI, artwork library, shop chapter, campaign arc, authored scenarios, decor.
- Transcript harvesting or the curated `moddb/` signals.
- Automatic progression for mods without a spec (M8 is opt-in and advisory; gaps fail loudly).
- In-game automation (world creation, camera, screenshots). `verify` is two HTTP GETs.
- Editing a book while the game holds it: the tool refuses and says so.
- Generating themes. Themes are consumed (validated), not invented.

## 4. Portability contract

The Python tool assumed Linux: `bash`, `pgrep`, `grep`, symlink scan dirs, `~/.local/share`
paths. Every one of those is replaced by a portable primitive, and each rule is testable.

| concern | rule | why |
|---|---|---|
| **OS matrix** | `CGO_ENABLED=0`; release for `windows/amd64`, `darwin/{arm64,amd64}`, `linux/{amd64,arm64}` | static binary, no toolchain at runtime |
| **no shell** | never `os/exec`; CI greps for it | a shell is the least portable dependency there is |
| **live-client check** | probe `127.0.0.1:<port>` from `runtime.json` with a short `net.DialTimeout`; treat an open port or a `runtime.json` younger than 120 s as "game running" | `pgrep` does not exist on Windows; the port is the real signal |
| **temp space** | `os.MkdirTemp("", "ftb-questgen-*")`, removed on exit and signal | `TMPDIR`/`%TEMP%` differ |
| **paths** | `filepath` joins/cleans everywhere; no hard-coded `~`, `/tmp`, or launcher dirs; inputs are only `--book`, `--mods`, `--out`, `--kubejs` | Prism, MultiMC, Trident, CurseForge, Modrinth App, vanilla all differ |
| **atomic writes** | write `file.tmp-<rand>` in the **same directory**, then `os.Rename` (replaces on Windows, fails across filesystems) | a half-written chapter is a broken book |
| **symlinks** | never required; read jars directly, materialise a scan dir by copy or hardlink | Windows symlinks need privileges |
| **case-insensitive FS** | chapter filenames unique case-insensitively; a collision is a hard error; sort by raw bytes | macOS/Windows merge `Foo.snbt` and `foo.snbt`; FTB renames them itself |
| **newlines** | explicit `\r\n`/`\n` bytes; never `fmt.Fprintln` for book files; goldens pinned with `.gitattributes -text` | `autocrlf` would corrupt byte-identical tests |
| **locale/time** | `sort.Strings` (byte order), UTC `RFC3339`, no localised formatting | determinism must not depend on `LANG` |
| **long paths** | keep `--out` under the profile on Windows; use `\\?\` internally past 259 bytes | MAX_PATH still bites |
| **launcher** | none assumed: a **book dir** and a **mods dir** in, files out | |
| **book style** | detect lang-style vs inline-style from the files; `--format auto\|1.21\|1.20` (default auto) | §1.1: the version number is 13 for both |
| **network** | only `verify`, only `127.0.0.1`, only when asked | no beacons, no telemetry |
| **config** | flags > env (`FTBQ_*`) > defaults; no config file required | works from a fresh terminal anywhere |

`doctor` is the portability probe: OS/arch, Go version, book dir writable, style detected
(lang/inline), id sanity of an existing book, which bridge port answered.

## 5. Architecture

```
cmd/ftb-questgen/        CLI: subcommand dispatch, flag parsing, exit codes
internal/snbt/           tokenizer, parser, writer; document model preserving unknowns
internal/book/           chapters, quests, tasks, rewards, groups, lang; load/save
internal/style/          lang-style vs inline-style detection, text placement
internal/ids/            63-bit id minting, safe repair, deterministic restamp
internal/schema/         task/reward type registry + required fields, shape names
internal/spec/           spec schema, decode, validation, item-id resolution
internal/pack/           jar scanning: items, recipes, tags, nested jars
internal/layout/         DAG → coordinates; geometry checks (overlap/orphan/bounds)
internal/gates/          lint rules R1–R19; findings type shared with layout
internal/balance/        reward review (counts, crate naming, value spread)
internal/emit/           book → SNBT + lang (canonical field order)
internal/merge/          select chapter, restamp, prune, group reuse, order_index, backup
internal/verify/         disk-vs-live reconciliation over the bridge HTTP API
internal/fsutil/         atomic write, newline detection, case-collision check, temp dirs
testdata/                fixture books (CRLF, LF, mixed), specs, golden outputs
```

Dependencies: **stdlib only** for M0–M7. `gopkg.in/yaml.v3` arrives in M8 and only for spec
decoding. No CLI framework (stdlib `flag` per subcommand), no logging framework.

### Data model (sketch)

```go
type Book struct {
    Style    style.Kind        // Lang or Inline
    Chapters []Chapter         // ordered by filename (byte order)
    Groups   []Group
    Lang     map[string]LangValue
    Data     DataSettings
}

type Chapter struct {
    ID, Filename, Title, Group string
    Icon   string
    Order  int
    Images []Image             // preserved, never counted as quests
    Quests []Quest
}

type Quest struct {
    ID, Title, Shape string
    Size, X, Y       float64
    Tasks    []Task
    Rewards  []Reward
    Deps     []string          // ids inside the chapter
    Desc     []string          // lang-style: emitted to lang; inline-style: stays here
}

type LangValue struct { String string; List []string }  // title | subtitle | desc
type ID uint64                                          // never built without ParseID
```

`ids.ID` is a distinct type so the 2^63 rule cannot be violated by accident:
`ids.Parse(string) (ID, error)` rejects `>= 2^63`, `ids.New(seed)` mints in `[2, 2^63)`.

## 6. Core decisions

1. **Parse SNBT properly.** No regex over book files. The parser must round-trip real books:
   unquoted decimal longs (`table_id: 2492709722703021786L`), empty arrays written `[ ]`,
   tab indentation, escapes, `-`/`#`-prefixed "no id", unknown fields preserved in order.
2. **Canonical output.** Field order fixed per object type; maps sorted; `%016X` ids. A
   re-emit of a parsed book is byte-identical *before* any edit (the M1 acceptance test).
3. **Text placement follows the book's style**, not a flag default: lang-style books get
   `lang/<locale>.snbt` keys from the first write; inline-style books keep inline text.
4. **Line endings are data.** Detect the book's majority ending (per file, not per line),
   converge touched files, never leave a mix.
5. **Ids.** `New(seed)` = `sha256("key\x1fseed")`, first 16 hex, sign bit masked, and bumped
   out of `{0,1}`. `Restamp(old, seed)` = the same over `key:old`, so a re-run is stable and
   distinct per key.
6. **Geometry is the layout oracle.** The emitter places nodes from the DAG
   (`x = depth × 2.2`, siblings `2.2` apart) and runs `layout` on its own output; a hard
   finding fails the build.
7. **Specs are data.** JSON in M4, YAML in M8. Unknown keys are errors.
8. **No silent success.** Every gate returns findings; non-zero exit on hard findings;
   `--allow-findings` is explicit. A clean lint is never proof of a loadable book — see M9.
9. **Backups outside the book**, UTC timestamped, numeric suffix on collision; `data.snbt`
   is never written by `merge`.
10. **Verify is two GETs**, joined on `filename`; report missing / re-id'd / blank title /
    group fallback / quest-count / extra.
11. **Style adapters, not forks.** `internal/style` exposes detection plus per-style text
    encoding; the model is style-neutral. A later format is an adapter.

## 7. Milestones

| # | scope | acceptance |
|---|---|---|
| **M0** | module, CLI surface, `version`, `doctor`, CI matrix, `.gitattributes` | `go build/vet` clean on linux+windows+darwin; `GOOS=windows CGO_ENABLED=0 go build` succeeds; unknown command exits 2 |
| **M1** | `internal/snbt` + `internal/book` + `internal/fsutil` | parse every chapter of a real **CRLF** 26-chapter book and re-emit **byte-identical** on all three OSes; `-`/`#` ids tolerated; unquoted longs survive; case-collision fixture errors |
| **M2** | `internal/ids` + `internal/gates` R1–R13 | lint reproduces the Python findings on the same fixtures; high-bit id is hard; `ids.Parse` rejects it; minting never yields 0/1; CI grep finds no `os/exec` |
| **M3** | `internal/layout` | `layout` finds 0 hard on the real book and 3 test donors; synthetic overlap/stacked/orphan fixtures fail naming both ids |
| **M4** | `internal/schema` + `internal/spec` + `internal/style` + `internal/emit` | a 20-quest spec builds a donor book; the 11 task / 12 reward types from the reference are modelled with required fields; output lints and lays out clean; both style fixtures load |
| **M5** | `internal/merge` | one command merges into a copy of the real book: CRLF preserved, group reused by title, `order_index` bumped, `data.snbt` untouched, backup written, re-merge refused; refuses while the bridge port answers |
| **M6** | `internal/gates` R14–R19 | known task/reward types with required fields (R14), `data.snbt` schema (R15), custom rewards ↔ KubeJS with `--kubejs` (R16), color codes (R17), unnamed group/chapter titles (R18), crate rarity naming (R19); `--strict` promotes the warn rules |
| **M7** | `internal/pack` | `scan` indexes 284 jars incl. one nested (`META-INF/*/mod/*.jar`) on all OSes without symlinks; `spec check` fails on an item the pack lacks |
| **M8** | `internal/balance` (§8), `internal/verify`, YAML specs, `--json` everywhere | `balance` reports the §8 metrics and the five flags, exits 0 by default, reproduces the Python findings on the same book; `verify` reproduces the Python findings from a recorded `GET /quests` payload; every command emits JSON |
| **M9** | parity + cutover | build/merge/verify/balance pass on 3 mods in both styles; SKILL.md points at the binary; Python tree marked legacy |

Each milestone is shippable on its own and leaves `go test ./...` green on the CI matrix.

## 8. Rewards balance (report-only)

Balance is a *distribution* property, not a verdict. The Python tool got this right: it
computes numbers offline and prints `FLAG` hints, and never fails a book. Go keeps that
contract and gets better inputs for free — a parsed book instead of regexes (the Python
script skips single-line `rewards: [{ ... }]` objects entirely).

`ftb-questgen balance <book> [--json] [--policy policy.json] [--strict]`

**Metrics** (pure function of the book, sorted output, no time):

| group | numbers |
|---|---|
| per quest | reward count by type, quests with no rewards, duplicate item rewards |
| XP | `xp` and `xp_levels` kept separate; per chapter total, per dependency depth, book median |
| items | reward item count distribution, stack-scale count (`>= 64`), total items per chapter |
| tables | entries, weight sum, `empty_weight`, `P(nothing) = empty/(empty+sum)`, `loot_size`, how many quests reference it |
| mix | share of xp / item / table / command rewards; command rewards listed explicitly (they run server commands) |

**Policy** (all optional, defaults match the generator's own curve):

```json
{ "xp":     { "base": 50, "perChapter": 25, "tolerance": 2.0 },
  "items":  { "outlier": 6.0, "stackScale": 64 },
  "tables": { "maxEmptyChance": 0.5 },
  "strict": false }
```

Flags: `xp outlier` (actual/expected outside `tolerance`, needs ≥ 4 XP rewards for a stable
median), `item outlier`, `stingy table`, `empty quest`, `command reward`, `duplicate reward`.
Expected XP per chapter is `base + perChapter × chapterIndex` — the generator's documented
curve — so the report compares against intent, not against whatever the book happens to do.

**Exit codes**: `0` whenever a report was produced, flags or not. `--strict` turns flags into
exit `1` for CI use. Balance must never be part of the merge gate: taste does not block a
merge, and a book with odd numbers still loads.

**Not modelled**: item worth, fun, economy. There is no item-value table and inventing one
would dress opinion up as measurement; the report says "this quest pays 8× the median", and
a human decides if that is intended.

**Tests**: a fixture with one 8× XP reward (flags), one 64-item reward (flags), one table at
`P(nothing) = 0.75` (flags), one quest with no reward (counted, not flagged), and a clean
book that must report zero flags; plus a golden metrics JSON so drift is visible.

## 9. Testing strategy

- **Round-trip oracle (M1).** Real books are the spec for the writer: parse → re-emit →
  `bytes.Equal`. Goldens committed with `testdata/.gitattributes` `*.snbt -text`.
- **Schema conformance (M4/M6).** `internal/schema` is the single source of truth for task
  and reward types; a test asserts the registry covers every type named in
  `references/tasks-and-rewards.md` (the markdown is copied into `testdata/` with a pin
  comment so drift is a test failure, not a runtime surprise).
- **Platform matrix in CI.** `ubuntu-latest`, `windows-latest`, `macos-latest`, plus a
  cross-compile job. No test may require a shell, a network, or a game.
- **Golden books (M4+).** Spec → book, checked in, `go test -update` regenerates; ids are
  seeded so goldens are stable across platforms.
- **Geometry fixtures (M3).** Touching pair (pass), overlapping pair (fail), island (warn),
  decorative `0,0` stack (pass).
- **Negative fixtures (M2/M6).** One book per rule, including the real defects from the
  pack-b run: high-bit id, templating residue, dangling `table_id`, one-line group block,
  unnamed group, mistyped crate.
- **Portability fixtures.** CRLF, LF, mixed, a case-only filename difference, a path with
  spaces — asserted on the matrix.
- **Property tests.** SNBT parse/write idempotence; spec validation idempotence.

## 10. Risks

| risk | mitigation |
|---|---|
| SNBT variants we have not seen | round-trip real books; preserve unknown fields; never normalise silently |
| Gate scope creep (R14–R19, KubeJS) | gates are separate packages with their own fixtures; each can ship alone |
| The format moves (MC 26.1 `main`) | pinned tags per target; adapters; `version` is read, not assumed |
| Windows path/line-ending surprises | `fsutil` owns every write; matrix CI from M0 |
| Layout quality is subjective | geometry gate is the contract; prose and icons are authored |
| Spec authoring is the real cost | ship a 20-quest example; `spec check` explains every failure; M9 can ingest an AutoQuestGen draft |

## 11. Cutover

1. Run both toolchains on the same three mods in both styles; diff structurally (titles,
   task items, dependency shape — ids will differ).
2. Keep `verify_load.py` for one release as a cross-check; Go `verify` replaces it last.
3. Move `SKILL.md` to the binary; leave the Python tree marked legacy until M9 passes on a
   real pack.

## 12. Deliberately not ported

GUI, prompt builders, scene editor, art browser, decor assets (102 MB), shop, campaign arc,
authored scenarios, transcript statistics. If a future spec needs one of these, it becomes a
new spec field, not a ported code path.
