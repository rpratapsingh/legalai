"""Reads the figures on a scanned page a second time.

OCR misreads digits more than words, and a wrong amount or date costs more than a
wrong word. So each line of a scanned page that holds a figure is cut out and read
again, larger. Where the two readings give different figures, the line is marked
for a lawyer to look at the page and say which is right. Nothing is corrected
here: the first reading stays the text of the page.
"""

import re

import numpy as np

FIGURE = re.compile(r"\d[\d,./:-]*\d|\d")
PAD, SCALE = 6, 2  # pixels around a line, and how much larger it is read again
MOST_LINES = 200  # lines past this are not read again, so one page cannot take all the time


def figures(text: str) -> list[str]:
    """The figures in a line, with the marks that join them, such as 1,32,000.00."""
    return [f.replace(" ", "") for f in FIGURE.findall(text)]


def check(image: np.ndarray, reading, engine, page: int) -> tuple[str, list[dict]]:
    """Says whether the page's figures were read the same twice, and which were not.

    Gives "checked" when every figure was read the same twice, "partly" when some
    were not, and "" when the page has no figures to check.
    """
    lines = [line for line in reading.lines if figures(line[0])][:MOST_LINES]
    if not lines:
        return "", []
    height, width = image.shape[:2]
    doubts = []
    for text, left, top, right, bottom in lines:
        x0, y0 = max(int(left) - PAD, 0), max(int(top) - PAD, 0)
        x1, y1 = min(int(right) + PAD, width), min(int(bottom) + PAD, height)
        if x1 <= x0 or y1 <= y0:
            continue
        crop = image[y0:y1, x0:x1]
        larger = np.repeat(np.repeat(crop, SCALE, axis=0), SCALE, axis=1)
        # Only the line is read, so finding where text is would be wasted time.
        line = getattr(engine, "read_line", None)
        second = (line(larger) if line else engine.read(larger).text).replace("\n", " ").strip()
        if figures(second) != figures(text):
            doubts.append({"page": page, "read_as": text, "second": second, "figures": figures(text)})
    return ("partly" if doubts else "checked"), doubts
