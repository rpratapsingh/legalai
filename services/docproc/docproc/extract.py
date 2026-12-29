"""Turns a PDF into plain text by page, using the text already in the file.

A page whose text is missing or garbled is read by OCR. If that fails too, it is
marked `unreadable`. It is never passed on as if it were good.
"""

import hashlib
import json
import sys
import unicodedata
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

import pypdfium2 as pdfium

from docproc import figures, ocr

FORMAT_VERSION = 1
OCR_DPI = 200
DOUBTFUL = 0.85  # below this a lawyer is asked to check the page
MAX_SIDE = 5000  # pixels; a page can claim any size


def usable(text: str) -> bool:
    """True when a page's text reads like real words in any script."""
    visible = [c for c in text if not c.isspace()]
    if len(visible) < 40:
        return False
    letters = sum(unicodedata.category(c)[0] in "LM" for c in visible)
    broken = sum(c == "\ufffd" or unicodedata.category(c) in ("Co", "Cn", "Cc") for c in visible)
    return letters / len(visible) > 0.55 and broken / len(visible) < 0.02


def scan(page: pdfium.PdfPage, number: int = 0) -> tuple[ocr.Reading, str, list[dict]]:
    """Reads a page by OCR, then its figures a second time (see figures.py)."""
    width, height = page.get_size()
    scale = min(OCR_DPI / 72, MAX_SIDE / max(width, height, 1))
    image = page.render(scale=scale).to_numpy()[:, :, :3]
    reading = ocr.engine().read(image)
    if not usable(reading.text):
        return reading, "", []
    state, doubts = figures.check(image, reading, ocr.engine(), number)
    return reading, state, doubts


def exact(text: str) -> str:
    """A text layer gives each figure as it was typed, so there is nothing to doubt."""
    return "checked" if figures.figures(text) else ""


def extract(data: bytes, use_ocr: bool = True) -> dict:
    pages, warnings, doubts = [], [], []
    pdf = pdfium.PdfDocument(data)
    try:
        for number, page in enumerate(pdf, 1):
            text = page.get_textpage().get_text_range()
            text = unicodedata.normalize("NFC", text.replace("\r\n", "\n").replace("\x00", ""))
            if usable(text):
                pages.append({"number": number, "method": "text_layer", "text": text, "figures": exact(text)})
                continue
            reading, checked, doubted = scan(page, number) if use_ocr else (ocr.Reading("", 0.0), "", [])
            if usable(reading.text):
                pages.append(
                    {
                        "number": number,
                        "method": "ocr",
                        "text": reading.text,
                        "confidence": round(reading.confidence, 3),
                        "figures": checked,
                    }
                )
                doubts += doubted
                # The Hindi engine claims far more confidence than it earns: on public
                # judgments it matched 38% of words while reporting about 0.9.
                if reading.hindi or reading.confidence < DOUBTFUL:
                    warnings.append(f"page {number}: hard to read, please check")
            else:
                pages.append({"number": number, "method": "unreadable", "text": ""})
                warnings.append(f"page {number}: could not be read")
    finally:
        pdf.close()
    return {
        "format_version": FORMAT_VERSION,
        "source_sha256": hashlib.sha256(data).hexdigest(),
        "pages": pages,
        "warnings": warnings,
        "doubts": doubts,
    }


def _one(paths: tuple[Path, Path]) -> tuple[str, int, int, str]:
    source, target = paths
    if target.exists():  # a stopped run carries on where it was
        return source.name, 0, 0, ""
    try:
        doc = extract(source.read_bytes(), use_ocr=False)  # the law library uses text layers only
    except pdfium.PdfiumError as error:
        return source.name, 0, 0, str(error)
    part = target.with_suffix(".part")
    part.write_text(json.dumps(doc, ensure_ascii=False))
    part.rename(target)
    return source.name, len(doc["pages"]), len(doc["warnings"]), ""


def main(source: str, target: str) -> int:
    out = Path(target)
    out.mkdir(parents=True, exist_ok=True)
    jobs = [(p, out / f"{p.stem}.json") for p in sorted(Path(source).glob("*.pdf"))]
    with ProcessPoolExecutor(6) as pool:
        results = list(pool.map(_one, jobs, chunksize=8))
    failed = [(name, error) for name, _, _, error in results if error]
    print(
        f"{len(results)} files, {sum(r[1] for r in results)} pages, "
        f"{sum(r[2] for r in results)} need OCR, {len(failed)} failed {failed[:5]}"
    )
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:3]))
