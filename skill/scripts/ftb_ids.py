#!/usr/bin/env python3
"""FTB Quests object ids — mint, validate and repair.

FTB Quests stores every object id as a **signed 64-bit long**: it parses the
16-hex string with `Long.parseLong(s, 16)`, which throws for anything >= 2^63.
An id whose first hex digit is `8`-`F` is therefore silently discarded and
**regenerated** when the game loads the book. A regenerated chapter loses its
`group:`, a regenerated quest orphans every `quest.<id>.*` lang key (blank
title in the UI), and any saved progress detaches.

AutoQuestGen already masks the sign bit (see `ftb_id` in its autoquestgen.py);
every id minted by this skill must do the same. Never use
`random.choices("0123456789ABCDEF")`.

usage:
  python ftb_ids.py mint [n]                # print n fresh ids (n=1 default)
  python ftb_ids.py check <path>...         # exit 1 if any id is unloadable

Determinism: set QUESTGEN_ID_SEED to make unseeded new_id() calls
reproducible (see questenv.py).
"""

from __future__ import annotations

import hashlib
import os
import re
import secrets
import sys
from pathlib import Path

SIGN_BIT = 63
MASK = (1 << SIGN_BIT) - 1

# Base seed applied by new_id() when the caller passes none; a per-process
# counter keeps repeated calls distinct while staying reproducible.
ENV_SEED = "QUESTGEN_ID_SEED"
_counter = 0

QUOTED_ID = re.compile(r'"([0-9A-Fa-f]{16})"')
LANG_ID = re.compile(r"^\s*(?:chapter|quest|chapter_group)\.([0-9A-Fa-f]{16})\.", re.M)


def is_loadable(value: str) -> bool:
    """True when FTB Quests can parse this id as a signed 64-bit long."""
    if not re.fullmatch(r"[0-9A-F]{16}", value):
        return False
    return int(value, 16) < (1 << SIGN_BIT)


def safe_hexid(value: str) -> str:
    """Clear the sign bit on an existing id so FTB's parser accepts it.

    Ids with the top bit set were never loadable, so nothing can be attached
    to them; masking is lossless in practice.
    """
    val = int(value, 16) & MASK
    return format(val or 1, "016X")


def new_id(seed: str | None = None) -> str:
    """A fresh loadable id, or a deterministic one derived from `seed`.

    With no seed argument, QUESTGEN_ID_SEED is honoured when set (ids are
    derived as "<env seed>#<n>" with a per-process counter, so they stay
    distinct across calls and reproducible across runs).
    """
    global _counter
    if seed is None:
        base = os.environ.get(ENV_SEED, "").strip()
        if base:
            seed = f"{base}#{_counter}"
            _counter += 1
    if seed is None:
        return format(secrets.randbits(SIGN_BIT) or 1, "016X")
    digest = hashlib.sha256(seed.encode("utf-8")).hexdigest()[:16]
    return format((int(digest, 16) & MASK) or 1, "016X")


def find_unloadable(text: str) -> list[str]:
    """Every high-bit id mentioned in `text` (quoted ids and lang keys)."""
    found = [m.group(1) for m in QUOTED_ID.finditer(text)] + [
        m.group(1) for m in LANG_ID.finditer(text)
    ]
    return sorted({i for i in found if int(i, 16) >= (1 << SIGN_BIT)})


def main(argv: list[str]) -> int:
    if len(argv) < 2:
        print(__doc__)
        return 2
    cmd, rest = argv[1], argv[2:]
    if cmd == "mint":
        n = int(rest[0]) if rest else 1
        print("\n".join(new_id() for _ in range(n)))
        return 0
    if cmd == "check":
        if not rest:
            print(__doc__)
            return 2
        bad = 0
        for target in map(Path, rest):
            files = [target] if target.is_file() else sorted(target.rglob("*"))
            for path in files:
                if not path.is_file() or path.suffix not in (".snbt", ".json"):
                    continue
                text = path.read_text(encoding="utf-8", errors="replace")
                for value in find_unloadable(text):
                    line = text[: text.index(value)].count("\n") + 1
                    print(f"{path}:{line}: unloadable id {value} (>= 2^63)")
                    bad += 1
        print(f"{bad} unloadable id(s)")
        return 1 if bad else 0
    print(f"unknown command: {cmd}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
