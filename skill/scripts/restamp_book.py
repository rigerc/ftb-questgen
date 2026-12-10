#!/usr/bin/env python3
"""Restamp every object id in an FTB Quests book, deterministically.

AutoQuestGen reuses the same chapter ids in every book it generates (the
`ch4` chapter is `7C2B54A950662844` in all of them), so two donor books
always collide on merge. Restamping re-ids every object:

  new id = ftb_ids.new_id(seed="<key>:<old id>")

so the same book + key always yields the same ids, two books restamped
with different keys never collide, and every id stays < 2^63 (loadable —
see ftb_ids.py; a high-bit id is silently discarded and regenerated on
load, which detaches groups and orphans lang keys).

Covers quoted 16-hex ids in every .snbt file (chapters/, lang/,
chapter_groups.snbt, reward_tables/, data.snbt) and the unquoted lang-key
prefixes `quest.<id>.`, `chapter.<id>.`, `chapter_group.<id>.`.
`table_id:` longs are uids into the same book's reward tables and are
left untouched (a merge strips table-backed rewards anyway).

usage:
  python restamp_book.py <book_dir> --seed KEY --out DIR

The output is a full copy of the book with every id restamped; provenance
(counts, key) is printed, not written.
"""

from __future__ import annotations

import argparse
import re
import shutil
import sys
from pathlib import Path
from typing import Iterable

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ftb_ids  # noqa: E402

# lang keys carry the same ids unquoted; chapter_group must be tried before
# chapter or the regex would need to backtrack out of `chapter`
LANG_ID_KEY = re.compile(
    r"^(\s*)((?:chapter_group|chapter|quest)\.)([0-9A-Fa-f]{16})(\.)", re.M
)
QUOTED = re.compile(r'"([0-9A-Fa-f]{16})"')


def collect_old_ids(texts: Iterable[str]) -> list[str]:
    """Every object id mentioned in the texts, quoted or as a lang key."""
    found: set[str] = set()
    for text in texts:
        found.update(QUOTED.findall(text))
        found.update(m.group(3) for m in LANG_ID_KEY.finditer(text))
    return sorted(found)


def build_remap(old_ids: Iterable[str], key: str) -> dict[str, str]:
    """Deterministic old -> new id map; every new id is loadable.

    With a key: new id = new_id(seed="<key>:<old>") — the same book and key
    always restamp to the same ids. Without a key: fresh ids via new_id()
    (which honours QUESTGEN_ID_SEED when set, else secrets).
    """
    if key:
        remap = {o: ftb_ids.new_id(seed=f"{key}:{o}") for o in old_ids}
    else:
        remap = {o: ftb_ids.new_id() for o in sorted(old_ids)}
    values = list(remap.values())
    if len(set(values)) != len(values):
        raise SystemExit(
            "error: id collision while restamping — retry with another seed"
        )
    bad = sorted({v for v in values if not ftb_ids.is_loadable(v)})
    if bad:
        raise SystemExit(f"error: restamped ids are unloadable: {bad[:3]}")
    return remap


def restamp_text(text: str, remap: dict[str, str]) -> str:
    """One pass over quoted ids, one over lang-key prefixes."""
    text = QUOTED.sub(lambda m: f'"{remap[m.group(1)]}"', text)
    text = LANG_ID_KEY.sub(
        lambda m: f"{m.group(1)}{m.group(2)}{remap[m.group(3)]}{m.group(4)}", text
    )
    return text


def snbt_files(book: Path) -> list[Path]:
    files: list[Path] = []
    for name in ("chapter_groups.snbt", "data.snbt"):
        path = book / name
        if path.is_file():
            files.append(path)
    for sub in ("chapters", "lang", "reward_tables"):
        d = book / sub
        if d.is_dir():
            files.extend(sorted(d.glob("*.snbt")))
    return files


def restamp_book(book: Path, out: Path, key: str) -> dict:
    """Copy `book` to `out` with every id restamped. Returns provenance."""
    if not (book / "chapters").is_dir():
        raise SystemExit(f"error: {book} has no chapters/ dir")
    files = snbt_files(book)
    if not files:
        raise SystemExit(f"error: no .snbt files under {book}")
    texts = {f: f.read_text(encoding="utf-8", errors="replace") for f in files}
    remap = build_remap(collect_old_ids(texts.values()), key)
    if out.exists():
        raise SystemExit(f"error: output dir already exists: {out}")
    shutil.copytree(book, out)
    for path, text in texts.items():
        rel = path.relative_to(book)
        (out / rel).write_text(restamp_text(text, remap), encoding="utf-8")
    return {
        "key": key,
        "ids_restamped": len(remap),
        "files": len(files),
    }


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Restamp a book's ids deterministically")
    ap.add_argument("book", help="book dir (chapters/, lang/, ...)")
    ap.add_argument("--seed", required=True, help="restamping key (per donor mod)")
    ap.add_argument("--out", required=True, help="output dir (a full copy)")
    args = ap.parse_args(argv[1:])

    info = restamp_book(Path(args.book), Path(args.out), args.seed)
    print(
        f"restamped {info['ids_restamped']} id(s) across {info['files']} file(s) "
        f"(seed {args.seed!r}) -> {args.out}"
    )
    print(f"provenance: {info}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
