"""Reads Excel workbooks, PowerPoint decks and photos of paper.

A workbook gives one page for each sheet, and a deck one for each slide, so a
cited page opens the right sheet or slide. A sheet keeps its rows as a table as
well as text, so the viewer can show it as cells. Cell values are read as they
were last saved, never as formulas, so nothing in the file is worked out here.
"""

import hashlib
import io
import unicodedata

from docproc.extract import DOUBTFUL, FORMAT_VERSION, MAX_SIDE, exact, well_read

MAX_ROWS, MAX_COLUMNS = 5_000, 60  # a sheet can claim a million rows


def _clean(value) -> str:
    if value is None:
        return ""
    text = unicodedata.normalize("NFC", str(value)).replace("\r\n", "\n").replace("\x00", "")
    return text.strip()


def _done(data: bytes, pages: list[dict], warnings: list[str], doubts: list[dict] | None = None) -> dict:
    for page in pages:
        page.setdefault("figures", exact(page["text"]))
    return {
        "format_version": FORMAT_VERSION,
        "source_sha256": hashlib.sha256(data).hexdigest(),
        "pages": pages,
        "warnings": warnings,
        "doubts": doubts or [],
    }


def excel(data: bytes) -> dict:
    from openpyxl import load_workbook

    book = load_workbook(io.BytesIO(data), read_only=True, data_only=True)
    pages, warnings = [], []
    try:
        for number, sheet in enumerate(book.worksheets, 1):
            rows, cut = [], False
            for i, row in enumerate(sheet.iter_rows(values_only=True)):
                if i >= MAX_ROWS:
                    cut = True
                    break
                cells = [_clean(v) for v in row[:MAX_COLUMNS]]
                while cells and not cells[-1]:
                    cells.pop()
                rows.append(cells)
            while rows and not any(rows[-1]):
                rows.pop()
            text = "\n".join("\t".join(r) for r in rows if any(r))
            page = {"number": number, "method": "text_layer" if text else "unreadable", "text": text}
            page.update(sheet=_clean(sheet.title) or f"Sheet {number}", rows=rows)
            pages.append(page)
            if cut:
                warnings.append(f"page {number}: only the first {MAX_ROWS} rows were read")
            if not text:
                warnings.append(f"page {number}: the sheet is empty")
    finally:
        book.close()
    return _done(data, pages, warnings)


def powerpoint(data: bytes) -> dict:
    from pptx import Presentation

    deck = Presentation(io.BytesIO(data))
    pages, warnings = [], []
    for number, slide in enumerate(deck.slides, 1):
        lines = []
        for shape in slide.shapes:
            if shape.has_text_frame:
                lines += [_clean(p.text) for p in shape.text_frame.paragraphs]
            if getattr(shape, "has_table", False) and shape.has_table:
                for row in shape.table.rows:
                    lines.append("\t".join(_clean(c.text) for c in row.cells))
        if slide.has_notes_slide:
            notes = _clean(slide.notes_slide.notes_text_frame.text)
            if notes:
                lines.append("Notes: " + notes)
        text = "\n".join(line for line in lines if line)
        pages.append({"number": number, "method": "text_layer" if text else "unreadable", "text": text})
        if not text:
            warnings.append(f"page {number}: the slide has no text")
    return _done(data, pages, warnings)


def image(data: bytes) -> dict:
    import warnings as pil

    import numpy as np
    from PIL import Image, ImageOps

    from docproc import figures, ocr

    Image.MAX_IMAGE_PIXELS = MAX_SIDE * MAX_SIDE  # a small file can claim any size
    pil.simplefilter("error", Image.DecompressionBombWarning)
    picture = ImageOps.exif_transpose(Image.open(io.BytesIO(data))).convert("RGB")
    if max(picture.size) > MAX_SIDE:
        picture.thumbnail((MAX_SIDE, MAX_SIDE))
    image = np.asarray(picture)
    reading = ocr.engine().read(image)
    warnings, doubts = [], []
    if well_read(reading):
        checked, doubts = figures.check(image, reading, ocr.engine(), 1)
        page = {"number": 1, "method": "ocr", "text": reading.text, "confidence": round(reading.confidence, 3)}
        page["figures"] = checked
        if reading.hindi or reading.confidence < DOUBTFUL:
            warnings.append("page 1: hard to read, please check")
    else:
        page = {"number": 1, "method": "unreadable", "text": ""}
        warnings.append("page 1: could not be read")
    return _done(data, [page], warnings, doubts)
