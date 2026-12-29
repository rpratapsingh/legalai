"""Figures on a scanned page are read twice, and a difference is marked."""

import io

import numpy as np
from PIL import Image, ImageDraw, ImageFont

from docproc import extract, figures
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
