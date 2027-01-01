"""Reads one file and stops. A hostile file can harm only this process.

Usage: python -m docproc.one <input> <output>
Exit codes: 0 read, 3 needs a password, 4 damaged or too big. Any other code,
such as 1 for an exception, is a fault of ours or of this machine, and the
worker tries again: a missing model must never be blamed on the lawyer's file.
"""

import io
import json
import os
import resource
import sys
import zipfile
from pathlib import Path

PASSWORD, DAMAGED = 3, 4
CPU_SECONDS = 11 * 3600
# Below the pod's 5 GiB, so a file that needs more ends this process, not the
# worker and the other file it may be reading. Linux counts memory that was asked
# for and not yet used: a scan with tables counts 3.3 GiB while it uses 1.6.
MEMORY_BYTES = 4 << 30
# The same limits as ingest's check (services/ingest/internal/reading).
MAX_UNPACKED, MAX_ENTRIES, MAX_RATIO = 1 << 30, 10_000, 200


def zip_fits(data: bytes) -> bool:
    try:
        entries = zipfile.ZipFile(io.BytesIO(data)).infolist()
    except zipfile.BadZipFile:
        return False
    total = sum(e.file_size for e in entries)
    too_dense = total > 1 << 20 and total / max(len(data), 1) > MAX_RATIO
    return len(entries) <= MAX_ENTRIES and total <= MAX_UNPACKED and not too_dense


def office_kind(data: bytes) -> str:
    """Which Office file a zip is, from the part that only that kind has."""
    try:
        names = set(zipfile.ZipFile(io.BytesIO(data)).namelist())
    except zipfile.BadZipFile:
        return ""
    for part, kind in (
        ("word/document.xml", "word"),
        ("xl/workbook.xml", "excel"),
        ("ppt/presentation.xml", "powerpoint"),
    ):
        if part in names:
            return kind
    return ""


def is_image(data: bytes) -> bool:
    return data.startswith(b"\xff\xd8\xff") or data.startswith(b"\x89PNG\r\n\x1a\n")


def main(source: str, target: str) -> int:
    resource.setrlimit(resource.RLIMIT_CPU, (CPU_SECONDS, CPU_SECONDS))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))  # a crash must not write the file's text to disk
    if sys.platform == "linux":  # macOS does not enforce it
        resource.setrlimit(resource.RLIMIT_DATA, (MEMORY_BYTES, MEMORY_BYTES))
    data = Path(source).read_bytes()
    # Our own code loads before the file is touched, so a failure up to here is
    # ours and ends as an ordinary exception, which the worker tries again.
    if data.startswith(b"PK\x03\x04"):
        from docling.exceptions import ConversionError

        from docproc import word

        from docproc import office

        if not zip_fits(data):
            return DAMAGED
        kind = office_kind(data)
        read = {"word": word.extract, "excel": office.excel, "powerpoint": office.powerpoint}.get(kind)
        if read is None:
            return DAMAGED  # ingest lets no other zip through
        try:
            doc = read(data)
        except (ConversionError, zipfile.BadZipFile, MemoryError, KeyError, ValueError) as error:
            print(type(error).__name__, file=sys.stderr)  # the message may quote the file
            return DAMAGED
    elif is_image(data):
        from PIL import Image, UnidentifiedImageError

        from docproc import ocr, office

        if os.environ.get("OCR_ENGINE", "rapidocr") not in ocr.ENGINES:
            print("unknown OCR engine", file=sys.stderr)
            return 1
        try:
            doc = office.image(data)
        except (
            UnidentifiedImageError,
            Image.DecompressionBombError,
            Image.DecompressionBombWarning,
            OSError,
            MemoryError,
        ) as error:
            print(type(error).__name__, file=sys.stderr)
            return DAMAGED
    else:
        import pypdfium2 as pdfium

        from docproc import extract, ocr

        if os.environ.get("OCR_ENGINE", "rapidocr") not in ocr.ENGINES:
            print("unknown OCR engine", file=sys.stderr)
            return 1
        try:
            doc = extract.extract(data)
        except pdfium.PdfiumError as error:
            print(type(error).__name__, file=sys.stderr)
            return PASSWORD if error.err_code == pdfium.raw.FPDF_ERR_PASSWORD else DAMAGED
        except MemoryError:
            print("MemoryError", file=sys.stderr)
            return DAMAGED
    Path(target).write_text(json.dumps(doc, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:3]))
