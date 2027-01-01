"""Turns a PDF into plain text by page, using the text already in the file.

A page whose text is missing or garbled is read by OCR. If that fails too, it is
marked `unreadable`. It is never passed on as if it were good.
"""

import hashlib
import json
import re
import sys
import unicodedata
from concurrent.futures import ProcessPoolExecutor
from dataclasses import asdict, replace
from pathlib import Path

import numpy as np
import pypdfium2 as pdfium

from docproc import figures, ocr, tables, textlayer

FORMAT_VERSION = 1
OCR_DPI = 200
DOUBTFUL = 0.85  # below this a page that is mostly figures is not used at all
# When a lawyer is asked to check a whole page. The reader is sure of itself even
# where it is wrong: a poor photocopy with one word in five wrong still gives 0.97.
# So these limits come from measuring (infra/local/score_ocr.py), not from what the
# number seems to say. The Hindi model gives lower numbers for work as good.
SURE_ENGLISH, SURE_HINDI = 0.987, 0.952
MOST_LOST = 0.01  # share of the text on the page that could not be read at all: less than one line
MANY_DOUBTS = 0.4  # share of the lines with figures that were marked
MAX_SIDE = 5000  # pixels; a page can claim any size


# An amount, a date or a count of two digits or more, with the marks that belong to
# it: ₹4,34,192.50/- or 14/10/2024 or 18%. Loose digits and stray marks are not figures.
WHOLE_FIGURE = re.compile(r"[₹$€£]?(?=\d[,./:-]?\d)\d+(?:[,./:-]\d+)*(?:/-|%)?")


def usable(text: str) -> bool:
    """True when a page's text reads like real words in any script, or like a
    schedule or an account: words and whole figures, with little else."""
    visible = [c for c in text if not c.isspace()]
    if len(visible) < 40:
        return False
    broken = sum(c == "\ufffd" or unicodedata.category(c) in ("Co", "Cn", "Cc") for c in visible)
    if broken / len(visible) >= 0.02:
        return False
    return _words(text) / len(visible) > 0.55 or _words_and_figures(text) / len(visible) > 0.75


def _words(text: str) -> int:
    return sum(unicodedata.category(c)[0] in "LM" for c in text)


def _words_and_figures(text: str) -> int:
    return _words(text) + sum(len(f) for f in WHOLE_FIGURE.findall(text))


def well_read(reading: ocr.Reading) -> bool:
    """True when an OCR result may be used. A wrong word shows itself to a reader
    and a wrong figure does not, so a page that passes only because of its figures
    must also have been read with confidence."""
    if not usable(reading.text):
        return False
    visible = sum(not c.isspace() for c in reading.text)
    return _words(reading.text) / visible > 0.55 or reading.confidence >= DOUBTFUL


def drawn(page: pdfium.PdfPage) -> np.ndarray:
    width, height = page.get_size()
    scale = min(OCR_DPI / 72, MAX_SIDE / max(width, height, 1))
    return page.render(scale=scale).to_numpy()[:, :, :3]


def hard(reading: ocr.Reading, doubts: list[dict]) -> bool:
    """Whether a lawyer is asked to check the whole page, and not only single lines."""
    sure = SURE_ENGLISH + (SURE_HINDI - SURE_ENGLISH) * reading.hindi
    with_figures = sum(bool(figures.figures(line.text)) for line in reading.lines)
    many = len(doubts) >= 3 and len(doubts) >= MANY_DOUBTS * with_figures
    return reading.confidence < sure or reading.lost > MOST_LOST or many


def with_tables(
    image: np.ndarray, lines: tuple[ocr.Line, ...], number: int
) -> tuple[tuple[ocr.Line, ...], list[tables.Table], list[str]]:
    """The lines with their tables laid out. The words are already read by now, so
    a table that cannot be laid out must not cost the lawyer the page."""
    try:
        return *tables.place(image, lines), []
    except Exception as error:  # noqa: BLE001 - whatever stops the table models, the lines stay
        print("tables:", type(error).__name__, file=sys.stderr)  # the message may quote the file
        return lines, [], [f"page {number}: a table could not be laid out, so it is shown as plain lines"]


def read_image(image: np.ndarray, number: int) -> tuple[dict, list[str], list[dict]]:
    """Reads a scanned page or a photo: its words, then its tables, then its figures
    a second time. Gives the page, its warnings and the lines to check."""
    reading = ocr.engine().read(image)
    if not well_read(reading):
        return (
            {"number": number, "method": "unreadable", "text": ""},
            [f"page {number}: could not be read"],
            [],
        )
    page = image if reading.page is None else reading.page
    lines, found, warnings = with_tables(page, reading.lines, number)
    reading = replace(reading, lines=lines, text="\n".join(line.text for line in lines))
    state, doubts = figures.check(page, reading, ocr.engine(), number)
    out = {
        "number": number,
        "method": "ocr",
        "text": reading.text,
        "confidence": round(reading.confidence, 3),
        "figures": state,
    }
    if found:
        out["tables"] = [asdict(t) for t in found]
    if hard(reading, doubts):
        warnings.append(f"page {number}: hard to read, please check")
    return out, warnings, doubts


def exact(text: str) -> str:
    """A text layer gives each figure as it was typed, so there is nothing to doubt."""
    return "checked" if figures.figures(text) else ""


def read_typed(page: pdfium.PdfPage, number: int, text: str) -> tuple[dict, list[str], list[dict]]:
    """A page whose own text can be used, unless most of what it shows is a picture."""
    layer = textlayer.Layer(page)
    warnings = []
    if textlayer.pictured(page):  # such as a scan that a court's system stamped with one typed line
        missing = layer.missing(ocr.engine().find(drawn(page)))
        if missing > 0.5:
            return read_image(drawn(page), number)
        if missing > 0.2:
            warnings = [f"page {number}: part of this page is a picture, and its words were not read"]
    if textlayer.broken_spaces(text):
        if len(text) > textlayer.MOST_LETTERS:
            warnings.append(f"page {number}: spaces may stand inside its words")
        else:
            text = layer.respaced(ocr.engine().read(drawn(page)).text)
    out = {"number": number, "method": "text_layer", "text": text, "figures": exact(text)}
    lines = layer.lines(text)
    if lines and tables.likely(lines):
        placed, found, problems = with_tables(drawn(page), lines, number)
        warnings += problems
        if found:
            out |= {"text": "\n".join(line.text for line in placed), "tables": [asdict(t) for t in found]}
    return out, warnings, []


def extract(data: bytes, use_ocr: bool = True) -> dict:
    pages, warnings, doubts = [], [], []
    pdf = pdfium.PdfDocument(data)
    try:
        for number, page in enumerate(pdf, 1):
            text = page.get_textpage().get_text_range()
            text = unicodedata.normalize("NFC", text.replace("\r\n", "\n").replace("\x00", ""))
            if not use_ocr:
                good = usable(text)
                out = {"number": number, "method": "text_layer", "text": text, "figures": exact(text)}
                bad = {"number": number, "method": "unreadable", "text": ""}
                read = (out, [], []) if good else (bad, [f"page {number}: could not be read"], [])
            elif usable(text):
                read = read_typed(page, number, text)
            else:
                read = read_image(drawn(page), number)
            pages.append(read[0])
            warnings += read[1]
            doubts += read[2]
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
