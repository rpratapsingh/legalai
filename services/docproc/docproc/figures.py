"""Reads the figures on a scanned page a second time.

OCR misreads digits more than words, and a wrong amount or date costs more than a
wrong word. So each piece of a scanned page that holds a figure is cut out again, a
little wider, and read a second time. Where the two readings differ, or a figure has a
shape that nobody writes, its line is marked for a lawyer to look at the page and
say which is right. Nothing is corrected here: the first reading stays the text of
the page.
"""

import re

import numpy as np

FIGURE = re.compile(r"\d[\d,./:-]*\d|\d")
PAD = 5  # pixels around a piece, so the second look is not the same picture


def figures(text: str) -> list[str]:
    """The figures in a line, with the marks that join them, such as 1,32,000.00."""
    return [f.replace(" ", "") for f in FIGURE.findall(text)]


AMOUNT = re.compile(r"(\d{1,2}(,\d{2})*,\d{3}|\d{1,3}(,\d{3})+)(\.\d{1,2})?")
DATE = re.compile(r"(\d{1,2})([./-])(\d{1,2})\2(\d{4}|\d{2})")


# An amount with a space inside it, such as 6,96, 117 for 6,96,117.
SPLIT = re.compile(r"(?<![\d,.])\d{1,3}(,\d{2,3})*(, ?| ,?)\d{2,3}(,\d{2,3})*(?![\d,/:-])")


def split(text: str) -> bool:
    """Whether a line holds an amount that a space cut in two. Only a piece that is
    no amount by itself, but is one with what follows, counts."""
    for m in SPLIT.finditer(text):
        first = m[0].split()[0].rstrip(",")
        if "," in first and not AMOUNT.fullmatch(first) and AMOUNT.fullmatch(re.sub(r",? ,?", ",", m[0])):
            return True
    return False


def possible(figure: str) -> bool:
    """Whether a figure has a shape that people write. A bad copy turns 84,57,669.37
    into 84.57.669.37 and 04/11/2019 into 0411/2019, the same way both times."""
    if date := DATE.fullmatch(figure):
        day, month = int(date[1]), int(date[3])
        if min(day, month) >= 1 and min(day, month) <= 12 and max(day, month) <= 31:
            return True
        if date[2] != ".":  # 45.13.20 can still be a clause
            return False
    if "," in figure:
        parts = figure.split(",")
        return bool(AMOUNT.fullmatch(figure)) or all(len(p) <= 2 and p.isdigit() for p in parts)
    if "/" in figure:  # a case number, a year or a flat, but not a date that lost a mark
        first = re.split("[/-]", figure)
        return not any(len(p) > 2 and p.startswith("0") for p in first[:1]) and not DATE.fullmatch(figure)
    if figure.count(".") >= 2:  # a clause such as 12.3.1
        return all(len(p) <= 2 for p in figure.split("."))
    return True


def odd(text: str) -> bool:
    return split(text) or not all(possible(f) for f in figures(text))


def same(first: str, second: str) -> bool:
    """Whether two readings give the same figures. The second look often runs two
    figures of a table together, or loses a mark and gives 23300 for 233.00. With
    the same digits that says nothing against a first reading that is well formed.
    The other way round it does: the first may have joined what stands apart."""
    a, b = figures(first), figures(second)
    if a == b:
        return True
    digits = lambda some: re.sub(r"\D", "", "".join(some))
    return digits(a) == digits(b) and (
        (len(a) > len(b) and "".join(a) == "".join(b)) or (odd(second) and not odd(first))
    )


def check(image: np.ndarray, reading, engine, page: int) -> tuple[str, list[dict]]:
    """Says whether the page's figures were read the same twice, and which were not.

    Gives "checked" when every figure was read the same twice, "partly" when some
    were not, and "" when the page has no figures to check. The image is the page
    as it was read, so already upright.
    """
    height, width = image.shape[:2]
    lines = [line for line in reading.lines if figures(line.text)]
    if not lines:
        return "", []
    held, crops = [], []
    for n, line in enumerate(lines):
        for piece in line.pieces:
            if not figures(piece.text):
                continue
            x0, y0 = max(int(piece.left) - PAD, 0), max(int(piece.top) - PAD, 0)
            x1, y1 = min(int(piece.right) + PAD, width), min(int(piece.bottom) + PAD, height)
            if x1 > x0 and y1 > y0:
                held.append((n, piece))
                crops.append(image[y0:y1, x0:x1])
    again: dict[int, dict[int, str]] = {}
    for (n, piece), second in zip(held, engine.read_pieces(crops) if crops else [], strict=True):
        if not same(piece.text, second) or odd(piece.text):
            again.setdefault(n, {})[id(piece)] = second
    doubts = [
        {
            "page": page,
            "read_as": lines[n].text,
            "second": " ".join(changed.get(id(p), p.text) for p in lines[n].pieces),
            "figures": figures(lines[n].text),
        }
        for n, changed in again.items()
    ]
    return ("partly" if doubts else "checked"), doubts
