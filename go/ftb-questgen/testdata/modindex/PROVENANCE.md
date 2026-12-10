# modindex fixture provenance

Synthetic fixtures written for bead `ftb-ques-qpz` (packwiz/Prism `.index`
TOML reader). No real pack content is committed; every value is invented and
where a string resembles a real project it is a coincidence of the format
(`AANobbMI` etc. are placeholder ids, not references).

| path | source | stripped |
|---|---|---|
| `modindex/packwiz-pack/` | hand-written packwiz pack root (1.20.1 Forge, invented values) | nothing real was ever present |
| `modindex/prism-instance/` | hand-written Prism instance layout (`mods/.index/`, invented values) | nothing real was ever present |

Notes:

- `packwiz-pack/mods/sodium-fabric-0.5.3.jar` and
  `prism-instance/mods/sodium-fabric-0.5.3.jar` are one-line placeholders, not
  jars: they exist so tests can prove the reader filters non-`.toml` files.
- `prism-instance/mods/.index/corrupt.toml` is **corrupt on purpose** (missing
  `]` on the `[download` header, line 8): it is the error-path fixture and
  must keep failing to parse.
- `packwiz-pack/mods/appleskin.toml` deliberately carries a Modrinth version
  (`2.5.1+mc1.20.1`) that does not appear in its `filename`, so tests can
  prove versions come from the TOML fields, never from the filename.
