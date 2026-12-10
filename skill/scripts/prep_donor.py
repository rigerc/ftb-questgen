#!/usr/bin/env python3
"""DEPRECATED shim — merge_book.py --chapter does this in one command now.

Old command lines keep working for one release:

  python prep_donor.py <donor_book> <out_dir> [options]

still prepares the same mini donor book into <out_dir> (same flags, same
id/lang/prune behaviour), but the recommended path is the single command:

  python merge_book.py <existing_book> <raw_donor_book> \
      --chapter <name-or-title-regex> --seed <key> [--group-title ...]

donor.json is no longer written; provenance is printed instead.

Options (unchanged):
  --chapter NAME       donor chapter file stem or `filename:` value
  --title REGEX        pick the chapter whose lang title matches
  --filename NAME      output chapter file stem (default: <title>_progression)
  --chapter-title TXT  override the chapter title
  --group-title TXT    override the group title (default: upper-case title)
  --seed TEXT          deterministic id restamping
  --keep-art           keep the decorative images block
  --keep-loot          keep table_id/choice rewards (they will not resolve)
  --pack DIR           source pack dir, recorded in the printed provenance
  --dry-run            print the plan, write nothing
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import merge_book  # noqa: E402
import snbt_lint  # noqa: E402


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(
        description="Prepare a donor chapter (deprecated: use merge_book --chapter)"
    )
    ap.add_argument("donor", help="AutoQuestGen book dir (has chapters/, lang/)")
    ap.add_argument("out", help="output mini donor book dir")
    ap.add_argument("--chapter", help="donor chapter file stem or filename")
    ap.add_argument("--title", help="regex matched against the donor chapter title")
    ap.add_argument("--filename", help="output chapter file stem")
    ap.add_argument("--chapter-title", dest="chapter_title")
    ap.add_argument("--group-title", dest="group_title")
    ap.add_argument("--seed", help="deterministic id restamping seed")
    ap.add_argument("--keep-art", action="store_true")
    ap.add_argument("--keep-loot", action="store_true")
    ap.add_argument("--pack", help="source pack minecraft/ or mods/ dir")
    ap.add_argument("--dry-run", action="store_true")
    opts = ap.parse_args(argv[1:])

    print(
        "NOTE: prep_donor.py is deprecated — merge_book.py --chapter selects, "
        "prunes and merges in one command; this shim will be removed",
        file=sys.stderr,
    )

    out_dir = Path(opts.out)
    if opts.dry_run:
        print("dry-run: nothing written")
        return 0
    if out_dir.exists() and any(out_dir.iterdir()):
        print(f"error: output dir is not empty: {out_dir}", file=sys.stderr)
        return 2

    prepared, provenance = merge_book.prepare_donor(
        Path(opts.donor),
        out_dir,
        chapter=opts.chapter,
        title=opts.title,
        filename=opts.filename,
        chapter_title=opts.chapter_title,
        group_title=opts.group_title,
        group_id=None,
        seed=opts.seed,
        keep_art=opts.keep_art,
        keep_loot=opts.keep_loot,
    )
    if opts.pack:
        provenance["pack"] = opts.pack
    print("provenance:")
    for key in sorted(provenance):
        print(f"  {key}: {provenance[key]}")

    findings = snbt_lint.lint(prepared)
    hard = [f for f in findings if not f.startswith("WARN ")]
    print(f"lint: {len(hard)} hard finding(s), {len(findings) - len(hard)} warning(s)")
    for f in findings:
        print(f"  {f}")
    return 1 if hard else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
