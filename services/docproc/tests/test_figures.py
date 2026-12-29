"""Figures on a scanned page are read twice, and a difference is marked."""

import io

import numpy as np
from PIL import Image, ImageDraw, ImageFont

from docproc import extract, figures, office
from docproc.ocr import Reading


class Twice:
    """An engine whose second reading of a line is set by the test."""

    def __init__(self, second: str):
        self.second = second

    def read(self, _image):
        return Reading(self.second, 0.9)


PAGE = np.full((400, 900, 3), 250, dtype=np.uint8)
READ = Reading(
    "Invented schedule of spare parts\nBearing sets 40 5,1 100\nTotal 29,92,850",
    0.9,
    lines=(
        ("Invented schedule of spare parts", 10, 10, 600, 40),
        ("Bearing sets 40 5,1 100", 10, 60, 600, 90),
        ("Total 29,92,850", 10, 110, 400, 140),
    ),
)


def test_figures_keep_the_marks_that_join_them():
    assert figures.figures("Rs. 1,32,00,000 on 14/10/2024 at 5%") == ["1,32,00,000", "14/10/2024", "5"]
    assert figures.figures("no figures here") == []


def test_a_figure_read_differently_is_marked_and_kept_as_first_read():
    state, doubts = figures.check(PAGE, READ, Twice("Bearing sets 40 5,100"), page=3)
    assert state == "partly"
    assert doubts[0]["page"] == 3 and doubts[0]["read_as"] == "Bearing sets 40 5,1 100"
    assert doubts[0]["second"] == "Bearing sets 40 5,100"


def test_figures_read_the_same_twice_are_checked():
    class Same:
        def read(self, image):
            # A line is cut out larger, so it is never the whole page.
            assert image.shape[0] < PAGE.shape[0]
            return Reading(self.text, 0.9)

    for line in READ.lines[1:]:
        same = Same()
        same.text = line[0]
        state, doubts = figures.check(PAGE, Reading(line[0], 0.9, lines=(line,)), same, page=1)
        assert (state, doubts) == ("checked", [])


def test_a_page_without_figures_has_nothing_to_check():
    words = Reading("Only words", 0.9, lines=(("Only words", 0, 0, 100, 20),))
    assert figures.check(PAGE, words, Twice("1 2 3"), page=1) == ("", [])


def test_a_typed_page_is_exact_and_a_real_scan_is_read_twice():
    page = Image.new("L", (1654, 2339), 250)
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=40)
    for n, line in enumerate(
        ["Invented invoice for pump sets delivered at Kelwada", "Amount due 4,32,000 by 30 October 2024"]
    ):
        draw.text((140, 200 + n * 70), line, fill=20, font=font)
    out = io.BytesIO()
    # Two pages: reading the first one's lines again must not change how the next page is read.
    page.save(out, "PDF", resolution=200, save_all=True, append_images=[page.copy()])
    doc = extract.extract(out.getvalue())
    first = doc["pages"][0]
    assert first["method"] == "ocr" and first["figures"] in ("checked", "partly")
    assert doc["pages"][1]["figures"] in ("checked", "partly") and "4,32,000" in doc["pages"][1]["text"]
    assert all(d["page"] == 1 for d in doc["doubts"])
    assert extract.exact("Payment falls due within 45 days") == "checked"
    assert extract.exact("no figures at all") == ""


AMOUNTS = [f"Item {n}: seals {n * 12} at Rs. {n + 3},34,192 due 9.0{n}.2025" for n in range(1, 9)]


def picture(lines: list[str]) -> Image.Image:
    page = Image.new("L", (1654, 2339), 250)
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=38)
    for n, line in enumerate(lines):
        draw.text((140, 200 + n * 62), line, fill=25, font=font)
    return page


def saved(page: Image.Image, kind: str) -> bytes:
    out = io.BytesIO()
    page.save(out, kind, resolution=200)
    return out.getvalue()


def typed(lines: list[str]) -> bytes:
    """A PDF with a text layer and nothing else."""
    body = "BT /F1 12 Tf 60 760 Td 16 TL " + " ".join(f"({line}) Tj T*" for line in lines) + " ET"
    parts = [
        "<< /Type /Catalog /Pages 2 0 R >>",
        "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R"
        " /Resources << /Font << /F1 5 0 R >> >> >>",
        f"<< /Length {len(body)} >>\nstream\n{body}\nendstream",
        "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ]
    out, places = b"%PDF-1.4\n", []
    for n, part in enumerate(parts, 1):
        places.append(len(out))
        out += f"{n} 0 obj\n{part}\nendobj\n".encode()
    table = len(out)
    out += b"xref\n0 6\n0000000000 65535 f \n" + b"".join(f"{p:010} 00000 n \n".encode() for p in places)
    return out + f"trailer << /Size 6 /Root 1 0 R >>\nstartxref\n{table}\n%%EOF".encode()


def test_a_typed_page_of_amounts_uses_its_text_layer():
    doc = extract.extract(typed(AMOUNTS), use_ocr=False)
    assert doc["pages"][0]["method"] == "text_layer" and doc["pages"][0]["figures"] == "checked"
    assert "4,34,192" in doc["pages"][0]["text"] and doc["warnings"] == []


def test_a_scanned_page_of_amounts_is_read_and_its_figures_are_read_twice(monkeypatch):
    again = []
    engine = extract.ocr.engine()
    read_line = engine.read_line
    monkeypatch.setattr(engine, "read_line", lambda image: again.append(1) or read_line(image))
    scanned = extract.extract(saved(picture(AMOUNTS), "PDF"))
    photo = office.image(saved(picture(AMOUNTS), "PNG"))
    for doc in (scanned, photo):
        page = doc["pages"][0]
        assert page["method"] == "ocr" and page["figures"] in ("checked", "partly")
        assert "4,34,192" in page["text"].replace(" ", "")
        assert not any("could not be read" in w for w in doc["warnings"])
    assert len(again) == 2 * len(AMOUNTS)


def test_a_broken_text_layer_is_still_read_by_ocr(monkeypatch):
    class Page:
        def read(self, _image):
            return Reading("\n".join(AMOUNTS), 0.98)

    monkeypatch.setattr(extract.ocr, "engine", Page)
    doc = extract.extract(typed(["4 1 ; 7 , 0 | 3 9 # 2 = 8 5 ~ 6 *"] * 8))
    assert doc["pages"][0]["method"] == "ocr" and doc["pages"][0]["text"].startswith("Item 1")


def test_a_page_of_noise_is_still_unreadable():
    marks = "~.|^;,-_=+*#@!?/:<>[]{}%"
    noise = np.random.default_rng(1)
    doc = extract.extract(saved(picture(["".join(noise.choice(list(marks), 50)) for _ in range(12)]), "PDF"))
    assert doc["pages"][0] == {"number": 1, "method": "unreadable", "text": ""}
    assert doc["warnings"] == ["page 1: could not be read"] and doc["doubts"] == []
