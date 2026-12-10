<img src="assets/icon.svg" width="64" height="64" alt="">

# ftb-questgen

[![ci](https://github.com/rigerc/ftb-questgen/actions/workflows/ci.yml/badge.svg)](https://github.com/rigerc/ftb-questgen/actions/workflows/ci.yml)

Generate one mod's questline for FTB Quests, merge it into an existing book, and gate the
result offline — plus the Go rewrite that turns that workflow into a single static binary.

Two halves, one repo:

| | what | state |
|---|---|---|
| `skill/` | the working QuestGen skill (Python): AutoQuestGen pipeline, SNBT upconvert, lint R1–R19, geometry gate, merge, load verification, reward report | **works today**; 98 offline checks |
| `go/ftb-questgen/` | the rewrite: spec-driven generator + the same book-side gates, native 1.20.1/1.21 output, no Python/Node/JDK/shell | **M0–M9 complete**; plan in [go/ftb-questgen/PLAN.md](go/ftb-questgen/PLAN.md); second emission target ([Questlog](go/ftb-questgen/QUESTLOG-PLAN.md)) landed |

## Layout

```
skill/                     QuestGen skill source (canonical)
  SKILL.md                 the workflow an agent follows
  references/              SNBT format, task/reward types, styling
  scripts/                 generate, merge, lint, layout, verify, balance, selftest
  scripts/tests/           fixtures + golden output for the Python suite
go/ftb-questgen/           Go module (cmd/, PLAN.md, Makefile)
docs/                      why the skill looks like this; slim plan; MCP plan
tools/dev.sh               run both test suites
```

## Quick start

```bash
tools/dev.sh          # python suite + go build/vet/test/cross
```

Individually:

```bash
python3 skill/scripts/selftest.py --tier all     # ~0.2 s, no game, no network
cd go/ftb-questgen
go test ./... && go vet ./...
go run ./cmd/ftb-questgen doctor
make cross                                        # linux/darwin/windows
```

Requirements: **Python 3.13** for the skill, **Go 1.27** for the rewrite. Nothing else — the
core paths need no Node, no JDK, no Minecraft, no launcher.

## What the skill does

```
mods/*.jar
  └─ generate (AutoQuestGen) → 1.20.1 book
       └─ upconvert → 1.21 SNBT + lang
            └─ repair placeholder items
                 └─ lint + layout (offline gates)
                      └─ merge into an existing book
                           └─ verify_load after boot (GET /quests)
```

Four commands: `generate_book.sh`, `merge_book.py`, `verify_load.py`, and `selftest.py`.
Read [skill/SKILL.md](skill/SKILL.md) before changing anything — it documents the traps.

The one rule that outranks everything else: **FTB Quests ids are signed 64-bit longs.** A
16-hex id whose first digit is `8`–`F` overflows, is silently regenerated on load, and takes
the chapter's group and every `quest.<id>.*` lang key with it. Mint with
`skill/scripts/ftb_ids.py`; never by hand. The Go side models this as `ids.ID`.

## What the Go rewrite is

Not a port of AutoQuestGen — a clean-room generator fed by a reviewable spec, plus the
book-side tools. The 26k-line Python generator executes only ~35 % of itself on a build, and
porting that would keep the complexity and lose upstream fixes.

Milestones M0–M9 in [PLAN.md](go/ftb-questgen/PLAN.md) are complete (see
[docs/cutover.md](docs/cutover.md) for the acceptance record).

## The Questlog target

Beyond the FTB SNBT books, the same spec pipeline emits **Questlog** (Infernal Studios,
pinned 3.6.0) — plain JSON, one file per quest, loaded from `config/questlog/`:

```bash
cd go/ftb-questgen
go run ./cmd/ftb-questgen build --spec myspec.json --out staging/ --target questlog
go run ./cmd/ftb-questgen lint staging/ --target questlog [--items items.json]
```

The quest file **is** the id (`quests/create/cogwheels.json` → `questlog:create/cogwheels`),
so there are no signed-long ids to mint. `build --target questlog` writes a **staging tree**
(`chapters/` + `quests/`) — copying it into an instance's `config/questlog/` is a manual step;
the tool never touches a live Minecraft instance. `merge`/`layout`/`balance`/`verify` are
FTB-only and refuse a staging tree; the questlog path's offline gate is `lint --target
questlog` (QL1–QL10, schema-conformance via the pinned draft-2020-12 documents in
[go/ftb-questgen/schemas/questlog/](go/ftb-questgen/schemas/questlog/), cycle detection with a
distinct exit 3). A clean QL lint is weaker proof than the FTB lint+verify pair — Questlog has
no HTTP surface, and lint's footer says so. Plan and acceptance:
[QUESTLOG-PLAN.md](go/ftb-questgen/QUESTLOG-PLAN.md).

## Tests

- `skill/scripts/selftest.py` — tiers `unit` / `contract` / `integration`; fixtures and
  golden output live in `skill/scripts/tests/`; deterministic (seeded ids, frozen clock).
- `go test ./...` — the regression gate: parser round-trips, gate parity, emitter goldens,
  CLI exit codes (all offline).
- `make cross` proves the binary needs no cgo and no shell.

No test may require a game, a network, or a launcher.

## Provenance

This repo is a working snapshot of the QuestGen work from the `minecraft` repo
(`.agnostic-ai/skills/questgen/` + `ftb-questgen/`). The skill here is the canonical copy for
this repo; if you are also working in the modpack repo, port changes back rather than letting
the two drift.

Reference sources for the format are pinned: `FTBTeam/FTB-Quests` at `v2101.1.40` (1.21.1) and
`v2001.4.22` (1.20.1). The skill vendors AutoQuestGen (MIT) via `skill/scripts/bootstrap.sh`.

## License

MIT — see [LICENSE](LICENSE). Upstream projects (AutoQuestGen, FTB Quests,
ftbquests-visual-mcp) keep their own licenses.

Created in [T3 Code](https://t3.codes).
