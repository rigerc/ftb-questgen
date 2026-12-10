# Manifest

| field | value |
|---|---|
| built | 2026-12-10 |
| source repo | /home/bond/.t3/projects/minecraft |
| source commit | 097baa3 (ftb-questgen plan); skill tree at the same HEAD |
| skill source | .agnostic-ai/skills/questgen |
| go source | ftb-questgen/ |

## Included

- `skill/` — SKILL.md, `scripts/` (18 files incl. `tests/fixtures` + `tests/golden`),
  `references/` (snbt-format, tasks-and-rewards, styling).
- `go/ftb-questgen/` — go.mod, cmd/, PLAN.md, README.md, Makefile, .gitattributes,
  .gitignore.
- `plans/` — questgen-skill-fixes.md, questgen-slim-plan.md, questgen-mcp-plan.md.
- `tools/dev.sh` — runs the Python suite and the Go build/vet/test/cross.

## Excluded

- `bin/` and compiled binaries, `__pycache__`, `*.pyc`, `work/`.
- The other four skill copies (`.opencode`, `.claude`, `.agents`, `.pi`) — generated.
- `vendor/AutoQuestGen` (26k lines + 102 MB decor assets) and `vendor/ftbquests-visual-mcp`:
  fetch with `skill/scripts/bootstrap.sh` or set `QUESTGEN_AAG` / `QUESTGEN_VISUAL_REPO`.
- Git history (12 MB). The repo has it; this is a working snapshot.

## Verify the snapshot

```bash
tools/dev.sh
```
