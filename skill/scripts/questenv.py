#!/usr/bin/env python3
"""Shared determinism knobs for the questgen scripts.

Two environment variables make every artefact this skill writes
byte-reproducible:

  QUESTGEN_ID_SEED   base seed for ``ftb_ids.new_id()`` when a caller passes
                     no seed of its own. Ids are derived as "<seed>#<n>"
                     with a per-process counter, so repeated calls still
                     mint distinct ids while staying reproducible.
  QUESTGEN_NOW       frozen wall clock for anything written to disk
                     (backup dir names, provenance stamps). Accepts an ISO
                     datetime ("2026-01-02T03:04:05"), a date
                     ("2026-01-02") or epoch seconds.

The test runner also sets PYTHONHASHSEED=0 for subprocesses so set/dict
iteration order cannot leak into output.
"""

from __future__ import annotations

import os
from datetime import datetime, timezone
from pathlib import Path


def fuq_tools_dir() -> str:
    """Directory of the vendored ftb-universal-questbook (FUQ) engine tools.

    Engine primitives (snbt round-trip parser, computed ids, validator,
    item manifests) are imported from there. Override with QUESTGEN_FUQ;
    bootstrap.sh clones the pinned checkout into the skill's work/ dir.
    """
    return os.environ.get("QUESTGEN_FUQ") or str(
        Path(__file__).resolve().parent.parent
        / "work"
        / "ftb-universal-questbook"
        / "tools"
    )


def now() -> datetime:
    """The wall clock, or QUESTGEN_NOW when set."""
    raw = os.environ.get("QUESTGEN_NOW", "").strip()
    if raw:
        try:
            return datetime.fromisoformat(raw)
        except ValueError:
            pass
        try:
            return datetime.fromtimestamp(float(raw), tz=timezone.utc)
        except (ValueError, OSError):
            pass
    return datetime.now(timezone.utc)


def now_stamp() -> str:
    """Compact timestamp for directory names, honouring QUESTGEN_NOW."""
    return now().strftime("%Y%m%d-%H%M%S")


def now_iso() -> str:
    """ISO timestamp for provenance fields, honouring QUESTGEN_NOW."""
    return now().isoformat(timespec="seconds")
