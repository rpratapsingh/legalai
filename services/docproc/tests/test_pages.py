"""Pages that used to be lost or read in the wrong order, all invented."""

import io

import numpy as np
import pypdfium2 as pdfium
import pytest
from PIL import Image, ImageDraw, ImageFont
from test_figures import saved, typed

from docproc import extract, tables, textlayer
from docproc.ocr import Line, Piece

WORDS = [
    "LEGAL NOTICE",
    "To: Sample Looms, Jaipur",
    "The supply agreement was signed at Jaipur by both parties on 15/05/2017.",
    "Our client paid Rs. 6,96,117 by cheque for the first twelve looms.",
    "The looms were to be delivered within eighteen days of the advance.",
    "The supplier says the delay was caused by a strike at its works.",
]


def drawn(lines: list[str], step: int = 80) -> Image.Image:
    page = Image.new("L", (1654, 2339), 250)
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=36)
    for n, line in enumerate(lines):
        draw.text((140, 200 + n * step), line, fill=25, font=font)
    return page


@pytest.mark.parametrize("turned", [0, 90, 180, 270])
def test_a_page_is_read_in_order_whichever_way_it_was_scanned(turned: int):
    doc = extract.extract(saved(drawn(WORDS).rotate(turned, expand=True), "PDF"))
    page = doc["pages"][0]
    lines = page["text"].split("\n")
    assert lines[0].startswith("LEGAL") and "Sample Looms" in lines[1] and "strike" in lines[-1]
    assert "6,96,117" in page["text"].replace(" ", "") and "15/05/2017" in page["text"]
    assert "6,96,117" in page["text"] or doc["doubts"]  # an amount cut by a space is marked


def stamped(picture: Image.Image, share: float = 1.0) -> bytes:
    """A typed page with one long line, and a scan that covers a share of it."""
    pdf = pdfium.PdfDocument(typed(["Digitally filed before the Example Court on the fourteenth of June, page one"]))
    page = pdf[0]
    width, height = page.get_size()
    held = io.BytesIO()
    picture.convert("RGB").save(held, "JPEG", quality=90)
    shape = pdfium.PdfImage.new(pdf)
    shape.load_jpeg(held)
    shape.set_matrix(pdfium.PdfMatrix().scale(width, height * share * 0.9))
    page.insert_obj(shape)
    page.gen_content()
    out = io.BytesIO()
    pdf.save(out)
    return out.getvalue()


def test_a_typed_stamp_does_not_hide_the_scan_below_it():
    page = extract.extract(stamped(drawn(WORDS)))["pages"][0]
    assert page["method"] == "ocr" and "strike" in page["text"]


def test_a_small_picture_leaves_a_typed_page_exact():
    page = extract.extract(stamped(drawn(WORDS), share=0.3))["pages"][0]
    assert page["method"] == "text_layer"


def test_spaces_inside_hindi_words_are_noticed():
    assert textlayer.broken_spaces("वा दी ने दि नां क को प्रति वा दी के सा थ आपूर्ति अनुबंध पर हस्ता क्षर कि ए और का म")
    assert not textlayer.broken_spaces("वादी ने दिनांक को प्रतिवादी के साथ आपूर्ति अनुबंध पर हस्ताक्षर किए " * 3)
    assert not textlayer.broken_spaces("of it is in to be or by an at " * 5)


def test_guessed_spaces_go_and_every_letter_stays(monkeypatch):
    guessed = "वा दी ने 90,94,828 दि ए"  # what the program made of it
    layer = object.__new__(textlayer.Layer)
    monkeypatch.setattr(layer, "_characters", lambda: list(guessed), raising=False)
    monkeypatch.setattr(textlayer.raw, "FPDFText_IsGenerated", lambda _t, n: guessed[n] == " ")
    layer.text = None
    # The picture's one wrong letter must not reach the text, nor join two words.
    assert layer.respaced("वादी मे 90,94,828 दिए") == "वादी ने 90,94,828 दिए"
    assert layer.respaced("") == guessed  # nothing was read, so nothing is known
    assert layer.respaced("वादी ने 90,94,628 दिए") == "वादी ने 90,94,828 दिए"


ROWS = [
    ["No.", "Date", "Particulars", "Invoice", "Amount"],
    ["1", "05/08/2017", "Cotton yarn", "61515", "58,77,610.65"],
    ["2", "26/09/2016", "Loom spare parts", "69761", "44,29,392.16"],
    ["3", "21/06/2018", "Bearing sets", "36721", "30,04,074.00"],
    ["4", "12/11/2021", "Repair charges", "62830", "77,46,124.00"],
]
PLACES = (150, 260, 560, 950, 1180)


def ledger() -> Image.Image:
    page = drawn(["Invented account of the supplier"])
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=34)
    for y, row in enumerate(ROWS):
        for x, cell in zip(PLACES, row, strict=True):
            draw.text((x, 330 + y * 60), cell, fill=25, font=font)
        draw.line((140, 320 + y * 60, 1480, 320 + y * 60), fill=60, width=2)
    draw.line((140, 320 + len(ROWS) * 60, 1480, 320 + len(ROWS) * 60), fill=60, width=2)
    return page


def pieces(rows: list[list[str]]) -> tuple[Line, ...]:
    return tuple(
        Line(tuple(Piece(c, 0.99, x, 330 + y * 60, x + 100, 365 + y * 60) for x, c in zip(PLACES, row, strict=True)))
        for y, row in enumerate(rows)
    )


@pytest.mark.skipif(not tables.available(), reason="the table models are not here; make table-models fetches them")
def test_a_table_on_a_scan_keeps_its_rows_and_columns():
    page = extract.extract(saved(ledger(), "PDF"))["pages"][0]
    (table,) = page["tables"]
    rows = page["text"].split("\n")[table["line"] : table["line"] + table["rows"]]
    assert [[c.strip() for c in row.split("|")] for row in rows] == ROWS
    assert page["text"].startswith("Invented account of the supplier")


def grids(monkeypatch, grid) -> None:
    monkeypatch.setattr(tables, "available", lambda: True)
    monkeypatch.setattr(tables, "find", lambda _image: [(100, 300, 1500, 700)])
    monkeypatch.setattr(tables, "_grid", lambda _image, _box, words: grid(words))


def test_a_line_is_never_cut_into_two_rows(monkeypatch):
    lines = pieces(ROWS)

    def slipped(words):  # the last column stands one row too low
        rows = [[[] for _ in PLACES] for _ in range(len(ROWS) + 1)]
        for i, w in enumerate(words):
            x = max(n for n, place in enumerate(PLACES) if w.left >= place)
            rows[round((w.top - 330) / 60) + (x == 4)][x].append(i)
        return rows

    grids(monkeypatch, slipped)
    placed, (found,) = tables.place(np.zeros((800, 1600, 3), np.uint8), lines)
    assert [list(line.cells) for line in placed] == ROWS and found == tables.Table(0, len(ROWS))


def test_a_table_that_would_lose_a_word_is_left_as_lines(monkeypatch):
    lines = pieces(ROWS)
    grids(monkeypatch, lambda _words: None)
    assert tables.place(np.zeros((800, 1600, 3), np.uint8), lines) == (lines, [])


def test_a_broken_table_model_does_not_cost_the_page(monkeypatch):
    def broken(_image, _lines):
        raise RuntimeError("words of the file")

    monkeypatch.setattr(tables, "place", broken)
    doc = extract.extract(saved(ledger(), "PDF"))
    assert "58,77,610.65" in doc["pages"][0]["text"] and "tables" not in doc["pages"][0]
    assert doc["warnings"] == ["page 1: a table could not be laid out, so it is shown as plain lines"]


def test_plain_text_is_not_searched_for_tables():
    lines = tuple(Line((Piece("One long line of a letter", 0.99, 100, 50 * n, 1400, 50 * n + 30),)) for n in range(20))
    assert not tables.likely(lines)
