"""What a PDF's own text says about the page: where it stands, and where it lies.

A text layer gives letters and figures exactly, but not always the whole page. A
scan can carry one typed stamp, and a Hindi page can have a space after almost
every letter, because the program that made the file left its spaces to be guessed.
"""

import ctypes
import difflib
import unicodedata

import numpy as np
import pypdfium2 as pdfium

from docproc.ocr import Line, Piece, devanagari

raw = pdfium.raw
MOST_LETTERS = 20_000  # a page with more is not a page of words, and comparing it would take too long
PICTURE = 0.5  # the share of a page that pictures cover on a scan


def pictured(page: pdfium.PdfPage) -> bool:
    width, height = page.get_size()
    covered = 0.0
    for shape in page.get_objects(filter=[raw.FPDF_PAGEOBJ_IMAGE], max_depth=3):
        left, bottom, right, top = shape.get_bounds()
        covered += max(right - left, 0) * max(top - bottom, 0)
    return covered > PICTURE * width * height


def broken_spaces(text: str) -> bool:
    """Hindi words are about four or five characters long. Half that means that
    the spaces stand inside the words."""
    parts = [w for w in text.split() if devanagari(w) == 1.0]
    return len(parts) >= 20 and sum(map(len, parts)) / len(parts) < 3.2


class Layer:
    """The characters of a page, with their places on the page as it is drawn."""

    def __init__(self, page: pdfium.PdfPage) -> None:
        self.page = page
        self.text = page.get_textpage()
        width, height = page.get_size()
        from docproc.extract import MAX_SIDE, OCR_DPI

        self.scale = min(OCR_DPI / 72, MAX_SIDE / max(width, height, 1))
        self.size = (round(width * self.scale), round(height * self.scale))

    def _spot(self, x: float, y: float) -> tuple[float, float]:
        """A place in the file as a pixel of the drawn page, however the page is turned."""
        across, down = ctypes.c_int(), ctypes.c_int()
        raw.FPDF_PageToDevice(self.page, 0, 0, *self.size, 0, x, y, across, down)
        return across.value, down.value

    def _box(self, n: int) -> tuple[float, float, float, float]:
        left, bottom, right, top = self.text.get_charbox(n)
        (a, b), (c, d) = self._spot(left, bottom), self._spot(right, top)
        return min(a, c), min(b, d), max(a, c), max(b, d)

    def _characters(self) -> list[str]:
        return [chr(raw.FPDFText_GetUnicode(self.text, n)) for n in range(self.text.count_chars())]

    def missing(self, boxes: list[np.ndarray]) -> float:
        """The share of the text seen on the page that the text layer does not hold."""
        spots = np.array([self._box(n) for n, c in enumerate(self._characters()) if c.isalnum()] or [(-1, -1, -1, -1)])
        middle = np.stack([(spots[:, 0] + spots[:, 2]) / 2, (spots[:, 1] + spots[:, 3]) / 2])
        size = gone = 0.0
        for b in boxes:
            left, top, right, bottom = b[:, 0].min(), b[:, 1].min(), b[:, 0].max(), b[:, 1].max()
            wide = max(right - left, bottom - top)
            inside = (middle[0] >= left) & (middle[0] <= right) & (middle[1] >= top) & (middle[1] <= bottom)
            size += wide
            gone += 0 if inside.any() else wide
        return gone / size if size else 0.0

    def respaced(self, seen: str) -> str:
        """The page's own letters, with a space only where the page shows one. The
        spaces come from reading the page as a picture; no letter does."""
        kept, spaces = [], set()  # a space before kept[n] that the program guessed
        for n, c in enumerate(self._characters()):
            if c == " " and raw.FPDFText_IsGenerated(self.text, n) == 1:
                spaces.add(len(kept))
            elif c not in "\r\x00":
                kept.append(c)
        solid = [n for n, c in enumerate(kept) if not c.isspace()]
        shown, breaks = [], set()
        for c in unicodedata.normalize("NFC", seen):
            if c.isspace():
                breaks.add(len(shown))
            else:
                shown.append(c)
        match = difflib.SequenceMatcher(None, [kept[n] for n in solid], shown, autojunk=False)
        at = {}  # where each letter was seen; one letter read as another still shows its place
        for _, a0, a1, b0, b1 in match.get_opcodes():
            if a1 - a0 == b1 - b0:
                at |= {a0 + k: b0 + k for k in range(a1 - a0)}
        # The letters that the page shows close to the one before. Where the page was
        # not read, nothing is known and the space stays.
        close = {solid[a] for a, b in at.items() if at.get(a - 1) == b - 1 and b not in breaks}
        hindi = lambda c: "\u0900" <= c <= "\u097f"
        out = []
        for n, c in enumerate(kept):
            if n in spaces and not (n and hindi(kept[n - 1]) and hindi(c) and n in close):
                out.append(" ")
            out.append(c)
        return unicodedata.normalize("NFC", "".join(out))

    def lines(self, text: str) -> tuple[Line, ...]:
        """Each line of the text with the places of its words, for finding tables.
        The words are those of the text given, whose spaces may have been repaired."""
        rows: list[list[tuple[str, tuple]]] = [[]]
        for n, c in enumerate(self._characters()):
            if c == "\n":
                rows.append([])
            elif not c.isspace() and c != "\x00":
                rows[-1].append((c, self._box(n)))
        said = text.split("\n")
        if len(rows) != len(said):
            return ()  # the two do not agree, so nothing is worked out from them
        out = []
        for row, line in zip(rows, said, strict=True):
            if "".join(c for c, _ in row) != "".join(line.split()):
                return ()
            pieces, at = [], 0
            for word in line.split():
                b = np.array([box for _, box in row[at : at + len(word)]])
                at += len(word)
                pieces.append(Piece(word, 1.0, *map(float, (*b[:, :2].min(axis=0), *b[:, 2:].max(axis=0)))))
            out.append(Line(tuple(pieces), said=line))
        return tuple(out)
