#!/usr/bin/env python3
"""Item-ID manifests for questgen, on the FUQ scheme.

A mistyped item id (`farmersdelight:rice_panicles`) loads "successfully" —
FTB Quests substitutes a barrier block and the book still reports a happy
quest count. The vendored FUQ engine solves this with committed manifests
built from the jars themselves (lang keys + recipe results, with the
dotted-namespace trap handled — see its tools/extract_item_ids.py).

Build a pack's manifest ONCE and validate against it everywhere, instead of
re-scanning every jar for every check:

    python manifest.py build <mods_dir> -o items.json   # shells FUQ
    python manifest.py check <book> --items items.json [--mods DIR]

Precedence for loaders: QUESTGEN_ITEMS_MANIFEST env, then --items, then the
live jar scan (missing_item_resolver.index_jars), which stays the fallback.
Unknown ids are always a WARNING-grade signal, never hard — a lang-key
manifest is a proxy, not the registry.
"""

from __future__ import annotations

import json
import os
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import questenv  # noqa: E402

VANILLA_MANIFEST = Path(questenv.fuq_tools_dir()) / "data" / "vanilla-items-1.21.1.json"

__all__ = ["build", "load", "known_ids"]


def _flatten(data: dict) -> set[str]:
    """Every item id in a FUQ manifest (built or committed)."""
    ids: set[str] = set()
    for ns in (data.get("namespaces") or {}).values():
        if isinstance(ns, dict):
            items = ns.get("items")
            if isinstance(items, list):
                ids.update(i for i in items if isinstance(i, str))
    return ids


def load(path: Path) -> set[str]:
    """A manifest file's item ids, plus the vendored vanilla snapshot."""
    data = json.loads(path.read_text(encoding="utf-8"))
    ids = _flatten(data)
    if VANILLA_MANIFEST.exists():
        ids |= _flatten(json.loads(VANILLA_MANIFEST.read_text(encoding="utf-8")))
    return ids


def build(mods_dir: Path, out: Path) -> Path:
    """Build a manifest from a mods dir via FUQ's extract_item_ids."""
    sys.path.insert(0, questenv.fuq_tools_dir())
    import extract_item_ids

    out.parent.mkdir(parents=True, exist_ok=True)
    code = extract_item_ids.main([str(mods_dir), "-o", str(out), "--quiet"])
    if code != 0:
        raise SystemExit(f"error: manifest build failed for {mods_dir}")
    return out


def known_ids(mods_dir: Path, manifest: Path | None = None) -> tuple[set[str], str]:
    """(item ids, source) for validation, preferring a manifest.

    source is "manifest:<path>" or "jars:<mods_dir>" so callers can say
    which check ran.
    """
    candidates = []
    env = os.environ.get("QUESTGEN_ITEMS_MANIFEST", "").strip()
    if env:
        candidates.append(Path(env))
    if manifest is not None:
        candidates.append(manifest)
    for cand in candidates:
        if cand.is_file():
            return load(cand), f"manifest:{cand}"
    import missing_item_resolver

    ids, _craftable = missing_item_resolver.index_jars(mods_dir)
    return ids, f"jars:{mods_dir}"


def main(argv: list[str]) -> int:
    usage = __doc__
    if len(argv) >= 2 and argv[1] == "build":
        if len(argv) not in (4, 5) or "-o" not in argv:
            print("usage: manifest.py build <mods_dir> -o <out.json>", file=sys.stderr)
            return 2
        out = Path(argv[-1])
        build(Path(argv[2]), out)
        print(f"manifest written: {out} ({len(load(out))} ids incl. vanilla)")
        return 0
    if len(argv) >= 2 and argv[1] == "check":
        print(usage)
        return 2
    print(usage)
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
