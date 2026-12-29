"""Excel, PowerPoint and photos, made here from invented content."""

import io
import subprocess
import sys
from pathlib import Path

import pytest

from docproc import office, one


def workbook() -> bytes:
    from openpyxl import Workbook

    book = Workbook()
    first = book.active
    first.title = "Payments"
    first.append(["Date", "For", "Amount"])
    first.append(["19 February 2024", "Lot A advance", 432000])
    first.append(["30 October 2024", "Lot A on delivery", "=C2*3"])  # a formula stays as saved
    book.create_sheet("Empty")
    out = io.BytesIO()
    book.save(out)
    return out.getvalue()


def deck() -> bytes:
    from pptx import Presentation

    show = Presentation()
    slide = show.slides.add_slide(show.slide_layouts[1])
    slide.shapes.title.text = "Invented supply of looms"
    slide.placeholders[1].text = "Delivery due on 1 March 2027"
    slide.notes_slide.notes_text_frame.text = "Ask about the late lot"
    show.slides.add_slide(show.slide_layouts[6])  # blank
    out = io.BytesIO()
    show.save(out)
    return out.getvalue()


def test_a_workbook_gives_one_page_for_each_sheet():
    doc = office.excel(workbook())
    first, empty = doc["pages"]
    assert first["sheet"] == "Payments" and first["number"] == 1
    assert first["rows"][1] == ["19 February 2024", "Lot A advance", "432000"]
    assert "Lot A advance\t432000" in first["text"]
    assert empty["method"] == "unreadable" and "page 2: the sheet is empty" in doc["warnings"]


def test_a_formula_is_never_worked_out_here():
    rows = office.excel(workbook())["pages"][0]["rows"]
    assert rows[2][2:] in ([], ["=C2*3"])  # what the file saved, or nothing; never a sum of ours


def test_a_deck_gives_one_page_for_each_slide_with_its_notes():
    doc = office.powerpoint(deck())
    first, blank = doc["pages"]
    assert "Invented supply of looms" in first["text"] and "Notes: Ask about the late lot" in first["text"]
    assert blank["method"] == "unreadable"


def test_one_reads_each_kind_by_its_contents_not_its_name(tmp_path: Path):
    for data, has in ((workbook(), "Lot A advance"), (deck(), "Invented supply of looms")):
        source, target = tmp_path / "upload.pdf", tmp_path / "out.json"  # the name lies
        source.write_bytes(data)
        assert one.main(str(source), str(target)) == 0
        assert has in target.read_text()


def test_a_zip_that_is_no_office_file_is_refused(tmp_path: Path):
    import zipfile

    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        z.writestr("notes.txt", "invented")
    source = tmp_path / "in"
    source.write_bytes(out.getvalue())
    assert one.main(str(source), str(tmp_path / "out.json")) == one.DAMAGED


@pytest.mark.parametrize("header", [b"\xff\xd8\xff\xe0", b"\x89PNG\r\n\x1a\n"])
def test_images_are_known_by_their_first_bytes(header: bytes):
    assert one.is_image(header + b"rest")
    assert not one.is_image(b"%PDF-1.7" + header)


def test_a_broken_image_is_damaged_not_a_crash(tmp_path: Path):
    source = tmp_path / "in"
    source.write_bytes(b"\xff\xd8\xff\xe0" + b"\x00" * 64)
    done = subprocess.run(
        [sys.executable, "-m", "docproc.one", str(source), str(tmp_path / "o")], cwd=Path(__file__).parents[1]
    )
    assert done.returncode == one.DAMAGED
