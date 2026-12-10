// Package pack identifies modpack sources (Prism Launcher, CurseForge) and
// lists a pack's mods, degrading per file and per source instead of failing.
//
// This is the detection/scan foundation of the M7 pack scanner (PLAN.md §5,
// §7): jar *content* scanning (items, recipes, tags, nested jars) stays in
// M7. What lives here today:
//
//   - Detect (detect.go): identify the pack source from a directory by
//     peeking at a candidate manifest's identifying field BEFORE that
//     format may claim the project, with a documented source-priority rule.
//   - manifest.go: strict whole-file reads of the JSON formats — Prism
//     mmc-pack.json, CurseForge minecraftinstance.json and manifest.json —
//     plus Prism instance.cfg (name only).
//   - Scan (scan.go): a run that degrades per file and per source, collects
//     per-file problems as warnings on the RunRecord, and never aborts on
//     one bad optional file. A manifest that was DETECTED but cannot be
//     READ is an error, never a silently empty result.
//   - jar-filename listing as the last-resort mod source. Full jar scanning
//     (contents, nested jars) is M7; this package only walks filenames.
//
// Degradation policy (deliberate and deterministic; see scan.go):
//
//	optional metadata absent (.index, instance.cfg) → next-best source, no warning
//	optional metadata unreadable (per file)         → warning naming the file, keep going
//	optional metadata dir present, no reader        → warning, fall back to jar filenames
//	no manifest detected at all                     → warning, jar-filename-only scan
//	detected manifest unreadable                    → error (no silent success)
//	case-insensitive jar filename collision         → error (portable-output rule)
//
// Per-mod TOML metadata (Prism's mods/.index, packwiz packs) is parsed by
// internal/modindex, which plugs into Scan through the IndexReader
// interface: modindex.PackReader is the adapter (modindex imports this
// package, never the reverse). This package never parses TOML itself; the
// walked metadata directory defaults to the reader's DirName() and can be
// overridden per scan with WithIndexDir (packwiz pack roots keep their
// .toml files directly in mods/).
package pack
