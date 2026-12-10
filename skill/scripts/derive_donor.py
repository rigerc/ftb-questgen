#!/usr/bin/env python3
"""Draft a donor chapter from a mod's recipe graph and assemble a donor book.

The vendored FUQ engine can compute a chapter skeleton from a mod's own
recipes (`tools/derive_chapter.py`: result <- ingredients, tags resolved,
variant families collapsed, tiers ranked, dependencies wired, ids computed
from module + slot). Its output is a single chapter SNBT with inline text —
this wrapper assembles it into the donor book shape questgen's pipeline
expects (chapters/, chapter_groups.snbt, lang/) so the same tail applies:
upconvert → resolve placeholders → lint → merge with computed ids.

  python derive_donor.py <mods_dir> --mod <modid> --module 0x70 -o <out_book_dir>
                         [--chapter 1] [--max-quests 14] [--no-collapse]
                         [--tier-words WORD ...] [--analyse]

The output is a DRAFT: titles are item names and descriptions are stubs —
the structure is derived, the prose is yours. Run --analyse first; it warns
when a mod is tiered enough that variant-collapsing would hide its
progression (rerun with --no-collapse then). Non-item nodes (bees!) become
checkmark tasks so the structure survives — pick the real objective after.

Requires the mod's jar in <mods_dir>. Module numbers 0x70–0x7F are reserved
for generated content (fuqids.py).
"""

from __future__ import annotations

import argparse
import shutil
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import fuqids  # noqa: E402
import questenv  # noqa: E402
import snbtio  # noqa: E402

sys.path.insert(0, questenv.fuq_tools_dir())
import derive_chapter  # noqa: E402


def assemble(chapter_path: Path, out: Path) -> dict:
    """Wrap one derived chapter file into a donor book at `out`."""
    data, _nl = snbtio.read_file(chapter_path)
    filename = data.get("filename")
    if not isinstance(filename, str) or not filename:
        raise SystemExit("error: derived chapter has no `filename` field")
    gid = data.get("group")
    (out / "chapters").mkdir(parents=True, exist_ok=True)
    snbtio.write_file(out / "chapters" / f"{filename}.snbt", data)
    if isinstance(gid, str):
        snbtio.write_file(
            out / "chapter_groups.snbt", {"chapter_groups": [{"id": gid}]}
        )
    return data


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Draft a donor book from recipes")
    ap.add_argument("mods_dir", help="pack mods dir (searched for the jar)")
    ap.add_argument("--mod", required=True, help="mod id, e.g. oritech")
    ap.add_argument(
        "--module",
        default="0x70",
        help="module number for computed ids (default 0x70; reserved 0x70–0x7F)",
    )
    ap.add_argument("--chapter", type=int, default=1, help="chapter slot number")
    ap.add_argument("--max-quests", type=int, default=14)
    ap.add_argument("--no-collapse", action="store_true")
    ap.add_argument("--tier-words", nargs="*", default=None)
    ap.add_argument(
        "--analyse",
        action="store_true",
        help="report the recipe graph instead of writing a book",
    )
    ap.add_argument("-o", "--out", required=True, help="donor book dir to write")
    args = ap.parse_args(argv[1:])

    try:
        module = fuqids.parse_module(args.module)
    except ValueError as exc:
        ap.error(f"--module {args.module}: {exc}")
    if module not in fuqids.RESERVED_BLOCK:
        print(
            f"WARN --module 0x{module:02x} is outside the reserved block for "
            "generated content (0x70–0x7F); ids may collide with FUQ library "
            "modules",
            file=sys.stderr,
        )
    group = fuqids.group_id(module, args.chapter)

    common = [
        "--mods-dir",
        args.mods_dir,
        "--module",
        str(module),
        "--chapter",
        str(args.chapter),
        "--group",
        group,
    ]
    if args.max_quests:
        common += ["--max-quests", str(args.max_quests)]
    if args.no_collapse:
        common.append("--no-collapse")
    if args.tier_words:
        common += ["--tier-words", *args.tier_words]

    out = Path(args.out)
    if args.analyse:
        return derive_chapter.main(["--mod", args.mod, "--analyse", *common[:2]])

    # upstream advice: run --analyse first, always — the book path therefore
    # prints the graph before writing anything
    print("--- recipe graph ---", flush=True)
    derive_chapter.main(["--mod", args.mod, "--analyse", *common[:2]])

    if out.exists():
        ap.error(f"output dir already exists: {out}")
    with tempfile.TemporaryDirectory(prefix="questgen-derive-") as td:
        draft = Path(td) / "draft.snbt"
        code = derive_chapter.main(["--mod", args.mod, *common, "-o", str(draft)])
        if code != 0:
            return code
        chapter = assemble(draft, out)

    # the pipeline tail expects lang/ — snbt_upconvert moves the inline
    # title/subtitle/description fields there (same migration as 1.20.1 books)
    import snbt_upconvert

    snbt_upconvert.main(["snbt_upconvert.py", str(out)])

    # the group has no inline title to migrate; write the lang key directly
    lang_path = out / "lang" / "en_us.snbt"
    if lang_path.exists():
        lang, _nl = snbtio.read_file(lang_path)
    else:
        lang_path.parent.mkdir(parents=True, exist_ok=True)
        lang = {}
    title = str(chapter.get("title") or args.mod)
    if f"chapter_group.{group}.title" not in lang:
        lang[f"chapter_group.{group}.title"] = title.upper()
        snbtio.write_file(lang_path, lang, "\n")

    quests = chapter.get("quests")
    print(
        f"donor book: {out} ({len(quests) if isinstance(quests, list) else 0} "
        f"quests, module 0x{module:02x}, group {group})"
    )
    print(
        "This is a draft: titles are item names and descriptions are stubs — "
        "edit, then merge (merge_book.py --module) or polish in game."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
