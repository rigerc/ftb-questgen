#!/usr/bin/env python3
"""Restamp every object id in an FTB Quests book, deterministically.

AutoQuestGen reuses the same chapter ids in every book it generates (the
`ch4` chapter is `7C2B54A950662844` in all of them), so two donor books
always collide on merge. Restamping re-ids every object, and every id stays
loadable (< 2^63 — a high-bit id is silently discarded and regenerated on
load, which detaches groups and orphans lang keys).

Two schemes:

`--seed KEY` (the original, byte-surgical)   new id = ftb_ids.new_id(seed=
    "<key>:<old id>"). The same book + key always yields the same ids, two
    books restamped with different keys never collide, and every other byte
    of every file is preserved — only the id tokens are substituted.

`--module N` (computed, FUQ scheme)          ids are *computed* from where
    the object sits: `7B MM CC TT AAAA BBBB` (see fuqids.py). Chapters get
    module numbers in file order, reward tables become module-wide ids, and
    `table_id` longs are rewritten to match. Conservative like FUQ's
    import_chapter.py: an id that is already correct for its slot is kept.
    Use 0x70–0x7F — the block reserved for generated content.

Covers quoted 16-hex ids in every .snbt file (chapters/, lang/,
chapter_groups.snbt, reward_tables/, data.snbt) and the unquoted lang-key
prefixes `quest.<id>.`, `chapter.<id>.`, `chapter_group.<id>.` (seeded path)
— the computed path walks the parsed trees and re-keys lang dicts instead.

usage:
  python restamp_book.py <book_dir> --seed KEY --out DIR
  python restamp_book.py <book_dir> --module 0x70 --out DIR

The output is a full copy of the book with every id restamped; provenance
(counts, key/module) is printed, not written.
"""

from __future__ import annotations

import argparse
import re
import shutil
import sys
from pathlib import Path
from typing import Iterable

sys.path.insert(0, str(Path(__file__).resolve().parent))
import fuqids  # noqa: E402
import ftb_ids  # noqa: E402
import questenv  # noqa: E402
import snbtio  # noqa: E402

sys.path.insert(0, questenv.fuq_tools_dir())
from snbt import Num  # noqa: E402

# lang keys carry the same ids unquoted; chapter_group must be tried before
# chapter or the regex would need to backtrack out of `chapter`
LANG_ID_KEY = re.compile(
    r"^(\s*)((?:chapter_group|chapter|quest)\.)([0-9A-Fa-f]{16})(\.)", re.M
)
QUOTED = re.compile(r'"([0-9A-Fa-f]{16})"')
LANG_KEY_RE = re.compile(r"^(chapter_group|chapter|quest)\.([0-9A-Fa-f]{16})\.(.+)$")


def table_long(hex_id: str) -> int:
    """The signed 64-bit value FTB Quests stores for a reward table id."""
    value = int(hex_id, 16)
    return value - 2**64 if value >= 2**63 else value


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


# --- the computed path (FUQ qid scheme) -------------------------------------


def _rewrite_table_ids(node, long_remap: dict[int, int]) -> int:
    """Point every `table_id` long at its restamped table. Returns count."""
    hits = 0
    if isinstance(node, dict):
        tid = node.get("table_id")
        if tid is not None:
            value = int(getattr(tid, "value", tid))
            if value in long_remap:
                node["table_id"] = Num(long_remap[value], "L")
                hits += 1
        for v in node.values():
            hits += _rewrite_table_ids(v, long_remap)
    elif isinstance(node, list):
        for v in node:
            hits += _rewrite_table_ids(v, long_remap)
    return hits


def rekey_lang(lang: dict, remap: dict[str, str]) -> dict:
    """Re-key `chapter.<id>.…` / `quest.<id>.…` / `chapter_group.<id>.…`."""
    out: dict = {}
    for key, value in lang.items():
        m = LANG_KEY_RE.match(key)
        new_key = key
        if m and m.group(2) in remap:
            new_key = f"{m.group(1)}.{remap[m.group(2)]}.{m.group(3)}"
        if new_key in out and new_key != key:
            print(f"WARN lang key collision after re-key: {new_key}", file=sys.stderr)
            continue  # the earlier (already-correct) key wins
        out[new_key] = value
    return out


def restamp_computed(book: Path, out: Path, module: int) -> dict:
    """Copy `book` to `out` with ids computed from module + slot."""
    if not (book / "chapters").is_dir():
        raise SystemExit(f"error: {book} has no chapters/ dir")
    files = snbt_files(book)
    if not files:
        raise SystemExit(f"error: no .snbt files under {book}")
    if out.exists():
        raise SystemExit(f"error: output dir already exists: {out}")

    remap: dict[str, str] = {}
    conflicts = 0
    for chapter_no, path in enumerate(sorted((book / "chapters").glob("*.snbt")), 1):
        data, _nl = snbtio.read_file(path)
        cmap = fuqids.chapter_remap(data, module, chapter_no)
        for old, new in cmap.items():
            if old in remap and remap[old] != new:
                conflicts += 1
                print(
                    f"WARN id {old} computed to {new} in {path.name} but was "
                    f"already mapped to {remap[old]} — keeping the first "
                    "(a shared group is normal; a shared quest id is a "
                    "broken donor)",
                    file=sys.stderr,
                )
                continue
            remap[old] = new

    # reward tables: module-wide ids, numbered in file order
    table_remap: dict[str, str] = {}
    long_remap: dict[int, int] = {}
    for k, tf in enumerate(sorted((book / "reward_tables").glob("*.snbt")), 1):
        data, _nl = snbtio.read_file(tf)
        old = data.get("id")
        if isinstance(old, str) and fuqids.HEX16.match(old):
            new = fuqids.qid_table(module, k)
            table_remap[old] = new
            long_remap[table_long(old)] = table_long(new)

    shutil.copytree(book, out)
    table_hits = 0
    for path in files:
        rel = path.relative_to(book)
        dest = out / rel
        data, newline = snbtio.read_file(path)
        name = path.name
        if path.parent.name == "chapters":
            fuqids.remap_tree(data, remap)
            table_hits += _rewrite_table_ids(data, long_remap)
        elif name == "chapter_groups.snbt":
            fuqids.remap_tree(data, remap)
        elif path.parent.name == "reward_tables":
            fuqids.remap_tree(data, table_remap)
        elif path.parent.name == "lang":
            data = rekey_lang(data, remap)
        # data.snbt carries no object ids — copied as parsed-and-back
        snbtio.write_file(dest, data, newline)
    return {
        "module": f"0x{module:02x}",
        "ids_restamped": len(remap) + len(table_remap),
        "table_ids_rewritten": table_hits,
        "files": len(files),
    }


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Restamp a book's ids deterministically")
    ap.add_argument("book", help="book dir (chapters/, lang/, ...)")
    ap.add_argument(
        "--seed",
        help="restamping key (per donor mod); byte-surgical substitution",
    )
    ap.add_argument(
        "--module",
        help="compute ids on the FUQ scheme for this module number "
        "(0-255, e.g. 0x70); chapters numbered in file order",
    )
    ap.add_argument("--out", required=True, help="output dir (a full copy)")
    args = ap.parse_args(argv[1:])

    if bool(args.seed) == bool(args.module):
        ap.error("exactly one of --seed / --module is required")

    if args.module:
        try:
            module = fuqids.parse_module(args.module)
        except ValueError as exc:
            ap.error(f"--module {args.module}: {exc}")
        if module not in fuqids.RESERVED_BLOCK:
            print(
                f"WARN --module 0x{module:02x} is outside the reserved block "
                "for generated content (0x70–0x7F); ids may collide with "
                "FUQ library modules",
                file=sys.stderr,
            )
        info = restamp_computed(Path(args.book), Path(args.out), module)
        label = f"module {info['module']}"
    else:
        info = restamp_book(Path(args.book), Path(args.out), args.seed)
        label = f"seed {args.seed!r}"

    print(
        f"restamped {info['ids_restamped']} id(s) across {info['files']} file(s) "
        f"({label}) -> {args.out}"
    )
    print(f"provenance: {info}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
