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
# Below the pod's 4 GiB, so a file that needs more ends this process, not the
# worker and the other file it may be reading.
MEMORY_BYTES = 3 << 30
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

        if not zip_fits(data):
            return DAMAGED
        try:
            doc = word.extract(data)
        except (ConversionError, zipfile.BadZipFile, MemoryError) as error:
            print(type(error).__name__, file=sys.stderr)  # the message may quote the file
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
