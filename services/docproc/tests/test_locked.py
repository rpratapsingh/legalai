"""A locked file must be named as one, because the app then asks for its password."""

import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "infra/local"))

from docproc import one  # noqa: E402
from samples import LOCKED  # noqa: E402


def read(data: bytes, folder: Path) -> int:
    source = folder / "in"
    source.write_bytes(data)
    # In a process of its own, as the worker runs it.
    return subprocess.run(
        [sys.executable, "-m", "docproc.one", str(source), str(folder / "out.json")],
        cwd=ROOT / "services/docproc",
        capture_output=True,
    ).returncode


def test_a_locked_file_is_not_called_damaged(tmp_path):
    assert read(LOCKED, tmp_path) == one.PASSWORD
    assert read(b"%PDF-1.7 nothing else here at all", tmp_path) == one.DAMAGED
    assert not (tmp_path / "out.json").exists()
