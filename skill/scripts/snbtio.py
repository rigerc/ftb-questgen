#!/usr/bin/env python3
"""The single SNBT I/O path for the questgen scripts.

Every script parses and emits through the vendored ftb-universal-questbook
(FUQ) engine (``tools/snbt.py``), so the FTB dialect has exactly one
implementation here: round-trip preservation of number-type suffixes,
alphabetical key order on write (FTB re-serialises alphabetically whenever a
book is edited in game, so writing that order pre-empts a whole-file diff on
first edit), and newline-separated members.

Newline policy is the one thing FUQ does not carry: FTB Quests writes CRLF,
FUQ dumps LF, and a book with mixed endings gets rewritten line-by-line by
FTB on its next save (verify_load --check-endings flags it). So writers here
remember the source's dominant ending and keep it.

usage:
    from snbtio import loads, dumps, load_file, write_file, SNBTError
"""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import questenv  # noqa: E402

sys.path.insert(0, questenv.fuq_tools_dir())
from snbt import (  # noqa: E402,F401  (re-exported engine API)
    SNBTError,
    dumps,
    loads,
)


def detect_newline(text: str) -> str:
    """The dominant line ending of an SNBT text (FTB writes CRLF)."""
    return "\r\n" if "\r\n" in text else "\n"


def read_file(path: Path) -> tuple[dict, str]:
    """Parse an SNBT file; return (data, newline) for a stable write-back.

    Reads BYTES and decodes: read_text's universal-newline mode would
    translate CRLF to LF before detect_newline ever ran, silently
    converting every FTB CRLF file to LF on write-back.
    """
    text = path.read_bytes().decode("utf-8")
    return loads(text), detect_newline(text)


def write_file(path: Path, data: dict, newline: str = "\n") -> None:
    """Serialise and write, keeping the file's original line ending.

    A final newline is appended because FTB Quests itself ends every .snbt
    file with one; a dump without it produces a spurious missing-newline
    diff on the game's next save.
    """
    text = dumps(data)
    if not text.endswith("\n"):
        text += "\n"
    if newline != "\n":
        text = text.replace("\n", newline)
    path.write_bytes(text.encode("utf-8"))
