"""A locked file must be named as one, because the app then asks for its password."""

import io
import os
import subprocess
import zipfile
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "infra/local"))

from docproc import one  # noqa: E402
from samples import LOCKED, word  # noqa: E402


def read(data: bytes, folder: Path, **env: str) -> int:
    source = folder / "in"
    source.write_bytes(data)
    # In a process of its own, as the worker runs it.
    return subprocess.run(
        [sys.executable, "-m", "docproc.one", str(source), str(folder / "out.json")],
        cwd=ROOT / "services/docproc",
        capture_output=True,
        env={**os.environ, **env},
    ).returncode


def test_a_locked_file_is_not_called_damaged(tmp_path):
    assert read(LOCKED, tmp_path) == one.PASSWORD
    assert read(b"%PDF-1.7 nothing else here at all", tmp_path) == one.DAMAGED
    assert not (tmp_path / "out.json").exists()


def zipped(parts: dict[str, bytes]) -> bytes:
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for name, body in parts.items():
            z.writestr(name, body)
    return out.getvalue()


def test_a_word_file_too_big_to_unpack_is_refused_before_reading(tmp_path):
    bomb = zipped({"word/document.xml": b"0" * (64 << 20)})
    assert read(bomb, tmp_path) == one.DAMAGED


def test_a_broken_zip_is_damaged(tmp_path):
    assert read(b"PK\x03\x04 and nothing else", tmp_path) == one.DAMAGED


def test_our_own_fault_is_not_blamed_on_the_file(tmp_path):
    # The worker tries this again; a damaged file is never tried again.
    code = read(b"%PDF-1.7 nothing else here at all", tmp_path, OCR_ENGINE="no-such-engine")
    assert code not in (0, one.PASSWORD, one.DAMAGED)


def test_a_real_word_file_is_read(tmp_path):
    assert read(word(["Clause 1. The rent is due on the fifth."]), tmp_path) == 0
    assert "rent is due" in (tmp_path / "out.json").read_text()
