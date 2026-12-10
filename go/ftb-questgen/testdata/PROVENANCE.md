# testdata provenance

Every fixture book here must be traceable, and small. Record:

| path | source | stripped |
|---|---|---|
| (none yet) | | |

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
