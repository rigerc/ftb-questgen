#!/usr/bin/env python3
"""Slim selftest for the questgen skill's KEPT Python tiers.

The Go binary (go/ftb-questgen) is the tool; its test suite is the
regression gate (`cd go/ftb-questgen && go test ./...`). This script checks
only what the retired Python pipeline left behind and what still has to
work: the vendored FUQ engine under work/, the two kept tiers
(testbed_gate.py — the live check; verify_load.py — the bridge cross-check
kept for one release of Go-primary use per PLAN §12), the SNBT I/O wrapper
they share, and the skill's reference material.

Exit 0 = all checks pass. Failures print `FAIL <name>: <detail>`.
"""

from __future__ import annotations

import importlib.util
import io
import sys
import contextlib
from pathlib import Path

HERE = Path(__file__).resolve().parent
SKILL = HERE.parent

sys.path.insert(0, str(HERE))
import questenv  # noqa: E402

results: list[tuple[str, bool, str]] = []


def check(name: str, fn) -> None:
    try:
        detail = fn()
        results.append((name, True, detail or "ok"))
    except Exception as exc:  # noqa: BLE001 — a failing check IS the report
        results.append((name, False, f"{type(exc).__name__}: {exc}"))


def module_ok(name: str) -> bool:
    """True when a module file parses and imports without side effects."""
    spec = importlib.util.spec_from_file_location(name, HERE / f"{name}.py")
    mod = importlib.util.module_from_spec(spec)
    with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
        spec.loader.exec_module(mod)
    return True


def fuq_engine_importable() -> str:
    tools = Path(questenv.fuq_tools_dir())
    if not tools.is_dir():
        raise FileNotFoundError(f"{tools} missing — run scripts/bootstrap.sh (or set QUESTGEN_FUQ)")
    sys.path.insert(0, str(tools))
    import testbed  # noqa: F401 — the FUQ testbed module testbed_gate drives

    return f"vendored engine: {tools}"


def snbtio_roundtrip() -> str:
    import tempfile

    import snbtio

    text = '{\n\tfilename: "smoke"\n\tid: "1B1B1B1B1B1B1B1B"\n\tquests: [ ]\n}\n'
    doc, nl = None, None
    with tempfile.TemporaryDirectory() as td:
        p = Path(td) / "smoke.snbt"
        snbtio.write_file(p, snbtio.loads(text), newline="\r\n")
        doc, nl = snbtio.read_file(p)
        raw = p.read_bytes().decode("utf-8")
    if doc != snbtio.loads(text) or nl != "\r\n" or not raw.endswith("\r\n"):
        raise AssertionError(f"write/read round-trip changed the data: nl={nl!r}")
    return "snbtio write/read round-trip preserves doc + newline"


def kept_tiers_importable() -> str:
    module_ok("verify_load")
    module_ok("testbed_gate")
    return "verify_load.py and testbed_gate.py import cleanly"


def references_present() -> str:
    refs = ["snbt-format.md", "tasks-and-rewards.md", "styling.md"]
    missing = [r for r in refs if not (SKILL / "references" / r).is_file()]
    if missing:
        raise FileNotFoundError(f"missing references: {missing}")
    return f"references/ complete ({len(refs)} files)"


def skill_doc_present() -> str:
    md = (SKILL / "SKILL.md").read_text(encoding="utf-8")
    if "ftb-questgen doctor" not in md:
        raise AssertionError("SKILL.md does not describe the Go CLI")
    if "testbed_gate.py" not in md:
        raise AssertionError("SKILL.md does not name the live-check tier")
    return "SKILL.md is the Go-binary-first skill doc"


def go_suite_pointer() -> str:
    go_tree = SKILL.parent / "go" / "ftb-questgen"
    if not (go_tree / "go.mod").is_file():
        raise FileNotFoundError("go/ftb-questgen/go.mod missing")
    return "regression gate: cd go/ftb-questgen && go test ./..."


def main() -> int:
    check("questenv-importable", lambda: (questenv.now(), "ok")[1])
    check("fuq-engine-importable", fuq_engine_importable)
    check("snbtio-roundtrip", snbtio_roundtrip)
    check("kept-tiers-importable", kept_tiers_importable)
    check("references-present", references_present)
    check("skill-doc-present", skill_doc_present)
    check("go-suite-pointer", go_suite_pointer)

    failed = [r for r in results if not r[1]]
    for name, ok, detail in results:
        print(f"{'ok  ' if ok else 'FAIL'} {name}: {detail}")
    passed = len(results) - len(failed)
    print(f"\n{passed} passed, {len(failed)} failed")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
