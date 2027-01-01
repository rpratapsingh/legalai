"""Figures on a scanned page are read twice, and a difference is marked."""

import io

import numpy as np
from PIL import Image, ImageDraw, ImageFont

from docproc import extract, figures, office
from docproc.ocr import Line, Piece, Reading


class Twice:
    """An engine whose second reading of every piece is set by the test."""

    def __init__(self, second: str):
        self.second = second

    def read_pieces(self, images):
        return [self.second for _ in images]


def lines(*texts: str) -> tuple[Line, ...]:
    return tuple(Line((Piece(t, 0.9, 10, 10 + 50 * n, 600, 40 + 50 * n),)) for n, t in enumerate(texts))


PAGE = np.full((400, 900, 3), 250, dtype=np.uint8)
READ = Reading("", 0.9, lines=lines("Invented schedule of spare parts", "Bearing sets 40 5,1 100", "Total 29,92,850"))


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
        def read_pieces(self, images):
            # Each piece is cut out, so it is never the whole page.
            assert all(i.shape[0] < PAGE.shape[0] for i in images)
            return ["Total 29,92,850"]

    assert figures.check(PAGE, Reading("", 0.9, lines=lines("Total 29,92,850")), Same(), page=1) == ("checked", [])


def test_a_page_without_figures_has_nothing_to_check():
    assert figures.check(PAGE, Reading("", 0.9, lines=lines("Only words")), Twice("1 2 3"), page=1) == ("", [])


def test_figures_run_together_the_second_time_are_no_doubt_but_the_first_time_they_are():
    assert figures.same("1 05/08/2017", "105/08/2017")
    assert not figures.same("105/08/2017", "1 05/08/2017")
    assert not figures.same("5,100", "5,700")
    # The second look lost a mark; it is no doubt while the digits agree and the first is well formed.
    assert figures.same("Rs. 70,58,233.00", "Rs. 70,58,23300")
    assert not figures.same("Rs. 70,58,23300", "Rs. 70,58,233.00")
    assert not figures.same("Rs. 1,250", "Rs. 12.50")


def test_only_the_piece_that_differs_changes_in_a_row_of_a_table():
    row = Line(
        (Piece("4", 0.9, 10, 10, 30, 40), Piece("Yarn", 0.9, 60, 10, 200, 40), Piece("8,100", 0.9, 300, 10, 400, 40)),
        cells=("4", "Yarn", "8,100"),
    )

    class Last:
        def read_pieces(self, images):
            assert len(images) == 2  # the words hold no figure
            return ["4", "8,700"]

    _, doubts = figures.check(PAGE, Reading("", 0.9, lines=(row,)), Last(), page=2)
    assert [(d["read_as"], d["second"]) for d in doubts] == [("4 | Yarn | 8,100", "4 Yarn 8,700")]


def test_a_figure_of_a_form_nobody_writes_is_marked_even_when_read_the_same_twice():
    good = "1,32,000.00 1,250 12,500,000 05/08/2017 14.10.24 1041/2012 2012-13 12.3.1 10:30 3,4,5 18 0.5"
    assert all(figures.possible(f) for f in good.split())
    assert not any(
        figures.possible(f)
        for f in "84.57.669.37 0411/2019 99/99/2020 38,5,953 15.98.799 45-13-2019 31/13/2019".split()
    )
    state, doubts = figures.check(
        PAGE, Reading("", 0.9, lines=lines("Paid 84.57.669.37")), Twice("Paid 84.57.669.37"), 1
    )
    assert state == "partly" and doubts[0]["read_as"] == doubts[0]["second"]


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


def test_an_amount_cut_by_a_space_is_marked():
    assert figures.split("paid Rs. 6,96, 117 by cheque") and figures.split("paid Rs. 6,96 117")
    for line in ("Rs. 6,96,117 and 200", "sections 12, 117", "4,34,192 200", "1,250, 300 of them", "clauses 4,5, 6"):
        assert not figures.split(line), line


def test_a_scanned_page_of_amounts_is_read_and_its_figures_are_read_twice(monkeypatch):
    again = []
    engine = extract.ocr.engine()
    read_pieces = engine.read_pieces
    monkeypatch.setattr(engine, "read_pieces", lambda images: again.append(1) or read_pieces(images))
    for doc in (extract.extract(saved(picture(AMOUNTS), "PDF")), office.image(saved(picture(AMOUNTS), "PNG"))):
        page = doc["pages"][0]
        assert page["method"] == "ocr" and page["figures"] in ("checked", "partly")
        assert "4,34,192" in page["text"].replace(" ", "")
        assert not any("could not be read" in w for w in doc["warnings"])
    assert len(again) == 2


def test_a_broken_text_layer_is_still_read_by_ocr(monkeypatch):
    class Page:
        def read(self, _image):
            return Reading("\n".join(AMOUNTS), 0.98, lines=lines(*AMOUNTS))

        def read_pieces(self, images):
            return ["" for _ in images]

        def find(self, _image):
            return []

    monkeypatch.setattr(extract.ocr, "engine", Page)
    doc = extract.extract(typed(["4 1 ; 7 , 0 | 3 9 # 2 = 8 5 ~ 6 *"] * 8))
    assert doc["pages"][0]["method"] == "ocr" and doc["pages"][0]["text"].startswith("Item 1")


def test_a_page_of_noise_is_still_unreadable():
    marks = "~.|^;,-_=+*#@!?/:<>[]{}%"
    noise = np.random.default_rng(1)
    doc = extract.extract(saved(picture(["".join(noise.choice(list(marks), 50)) for _ in range(12)]), "PDF"))
    assert doc["pages"][0] == {"number": 1, "method": "unreadable", "text": ""}
    assert doc["warnings"] == ["page 1: could not be read"] and doc["doubts"] == []
