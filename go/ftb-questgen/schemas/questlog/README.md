# Questlog schemas

JSON Schema (draft 2020-12) documents for the Questlog target's output, one per file
kind Questlog loads from `config/questlog/`. Pinned to **Questlog 3.6.0**
(`Questlog-stonecutter.zip`, `gradle.properties mod.version`) and cross-checked against
the mod's **source**, not just its docs — three docs-vs-code drifts are already encoded:

| drift | docs | code | schema encodes |
|---|---|---|---|
| experience reward level mode | `level` (reward_types.mdx) | **`levels`** (`ExperienceReward.java`) — a `level` key is silently ignored | rejects `level`, accepts `levels` |
| and-objective | absent | registered (`QuestObjectiveRegistry.java`) | `questlog:and` with `objectives[]` |
| origin-objective | absent | registered (Origins compat) | `questlog:origin` with `origin` |
| icon forms | Texture \| Item object | bare item-id **string** and `{item: {id, components}}` also valid (`JsonUtils.getIcon`) | all four forms |
| undocumented quest flags | absent | `repeatable`, `global` read by `Quest.fromJson` | accepted, flagged in `$comment` |

| file | validates |
|---|---|
| [common.json](common.json) | shared `$defs` (RL patterns, predicates, renderable, badge, objective/reward bases) |
| [quest.json](quest.json) | one file under `config/questlog/quests/` |
| [chapter.json](chapter.json) | one file under `config/questlog/chapters/` |
| [objective.json](objective.json) | one element of `requirements` / `objectives` / `failures` — 29 type branches |
| [reward.json](reward.json) | one element of `rewards` (and nested `choice`/`random`) — 6 type branches |

Provenance: `18/18` quests and `2/2` chapters from upstream `examples/questlog/` validate;
negative controls (unknown key, unknown type, bad amount, bad color) are all rejected.
The example run was done with Python's `jsonschema` as a stand-in harness; the Go
validator is the one that ships.

## Validator library: `github.com/santhosh-tekuri/jsonschema/v6`

**Recommended and adopted for QL gates** (QUESTLOG-PLAN.md Q5), recorded as the second
vetted dependency after `gopkg.in/yaml.v3` (AGENTS.md #6's stdlib-only rule gets the same
kind of documented exception M8 gave YAML).

Why this one, per the vetting bar:

- **Pure Go, no cgo, actively maintained**; latest major (v6) implements **draft
  2020-12** — required, because the strictness model (`unevaluatedProperties: false`
  beside sibling `$ref`) does not exist in draft-07. That rules out
  `xeipuuv/gojsonschema` (draft-07, unmaintained) and `qri-io/jsonschema` (weaker error
  surface).
- **Structured errors map 1:1 onto gate findings**: `*jsonschema.ValidationError` is a
  tree of typed `ErrorKind`s (`kind.Required`, `kind.Type`, `kind.Minimum`,
  `kind.Const`, …) with instance locations — QL gates turn them into findings with
  `file: json-pointer` provenance instead of string-matching.
- **Offline**: compile from file paths (`Compiler.Compile("schemas/questlog/quest.json")`);
  relative refs between the five files resolve against the compile location. Metaschemas
  for supported drafts are bundled — *verify offline at adoption with a test that runs
  with the network disabled* (AGENTS.md boundary); the `$schema` URLs must never be
  fetched.
- `jsonschema.UnmarshalJSON` preserves integer precision (`json.Number`) — required for
  `sort_order` and coordinate fields.

## Lint wiring (Q5 sketch)

```go
// internal/gates/questlog.go
import jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

var qlSchemas = map[string]*jsonschema.Schema{ /* compiled once per process, by file kind */ }

func qlSchemaCheck(f string, doc any, add func(gates.Finding)) {
    kind := qlFileKind(f) // quests/*.json → quest.json; chapters/*.json → chapter.json
    if err := qlSchemas[kind].Validate(doc); err != nil {
        var verr *jsonschema.ValidationError
        if errors.As(err, &verr) {
            for _, c := range verr.Causes { // flatten the cause tree
                add(gates.Finding{
                    Rule: "QL2", Severity: gates.SevError,
                    File: f, Where: "/" + strings.Join(verr.InstanceLocation, "/"),
                    Msg: describe(c), // render ErrorKind without the URL noise
                })
            }
        }
    }
}
```

QL2 (registry conformance) is the schema's job; QL1/QL3–QL10 stay hand-rolled
(`gates/questlog.go`) — they need cross-file state (reference resolution, cycles,
manifests) no per-file schema can express. Drift between schema and Go registry is
impossible by construction while QL2 delegates to the compiled schema; the reference test
(Q1) pins the *registry class* side.

## Loose mode

`lint --target questlog --loose` swaps `quest.json`'s strict
`unevaluatedProperties: false` for a permissive root, for third-party files the pinned
schema predates (the in-game editor round-trips the documented field set — verified in
`QuestEditSavePacket` — so the default is strict).
