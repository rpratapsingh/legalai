"""Finds the tables on a page and says which cell each word belongs to.

Docling's two models are used for this one question: where is a table, and what
are its rows and columns? They never read a letter. The words are the ones our
reader or the file's own text layer gave, so a table cannot change a figure. If
a word would be lost or used twice, the page keeps its plain lines instead.
"""

import os
from collections import Counter
from dataclasses import dataclass
from functools import lru_cache
from pathlib import Path

import numpy as np

from docproc import ocr
from docproc.ocr import Line, Piece

MODELS = Path(os.environ.get("TABLE_MODELS") or Path(__file__).resolve().parents[3] / "data/docling-models")
LAYOUT = "docling-project--docling-layout-heron-onnx"
CELLS = "docling-project--docling-models/model_artifacts/tableformer/accurate"
TABLES = (8, 11)  # what the layout model calls a table, and a table of contents
SURE = 0.35  # low, because a page is only looked at when its lines have gaps, and a grid must hold every word
SIDE = 640  # the layout model looks at a page of this size
HEIGHT = 1024  # and the other one at a page of this height


@dataclass(frozen=True)
class Table:
    line: int  # the line of the page's text it starts on, from 0
    rows: int  # each row is one line, with its cells between " | "


def available() -> bool:
    return (MODELS / LAYOUT / "model.onnx").exists() and (MODELS / CELLS / "tm_config.json").exists()


def likely(lines: tuple[Line, ...]) -> bool:
    """A cheap look first: at least three lines with a wide gap between words."""

    def gap(line: Line) -> bool:
        return any(
            b.left - a.right > 1.5 * (a.bottom - a.top) for a, b in zip(line.pieces, line.pieces[1:], strict=False)
        )

    return sum(gap(line) for line in lines) >= 3


@lru_cache(maxsize=1)
def _layout():
    import onnxruntime

    options = onnxruntime.SessionOptions()
    options.intra_op_num_threads = ocr.THREADS
    return onnxruntime.InferenceSession(
        str(MODELS / LAYOUT / "model.onnx"), options, providers=["CPUExecutionProvider"]
    )


@lru_cache(maxsize=1)
def _structure():
    import docling_ibm_models.tableformer.common as common
    from docling_ibm_models.tableformer.data_management.tf_predictor import TFPredictor

    config = common.read_config(str(MODELS / CELLS / "tm_config.json"))
    config["model"]["save_dir"] = str(MODELS / CELLS)
    return TFPredictor(config, "cpu", ocr.THREADS)


def load() -> None:
    _layout()
    _structure()


def find(image: np.ndarray) -> list[tuple[float, float, float, float]]:
    """The boxes of the tables on a page, from the top down."""
    from PIL import Image

    small = Image.fromarray(image).resize((SIDE, SIDE), Image.Resampling.BILINEAR)
    height, width = image.shape[:2]
    labels, boxes, scores = _layout().run(
        None,
        {
            "images": np.asarray(small, dtype=np.uint8).transpose(2, 0, 1)[None],
            "orig_target_sizes": np.array([[width, height]], dtype=np.int64),
        },
    )[:3]
    found: list[tuple[float, float, float, float]] = []
    for label, box, score in sorted(zip(labels[0], boxes[0], scores[0], strict=True), key=lambda x: -float(x[2])):
        if int(label) in TABLES and score >= SURE and not any(_shared(box, other) > 0.3 for other in found):
            found.append(tuple(map(float, box)))
    return sorted(found, key=lambda b: b[1])


def _shared(a, b) -> float:
    """How much of the smaller box lies in the other."""
    wide, high = min(a[2], b[2]) - max(a[0], b[0]), min(a[3], b[3]) - max(a[1], b[1])
    size = min((a[2] - a[0]) * (a[3] - a[1]), (b[2] - b[0]) * (b[3] - b[1]))
    return max(wide, 0) * max(high, 0) / max(size, 1)


def _words(piece: Piece) -> list[Piece]:
    """A piece can run over two cells when a figure stands close to its neighbour, so
    the words of a piece with a figure are placed one by one. Where each one stands
    is worked out from its share of the letters."""
    if not any(c.isdigit() for c in piece.text):
        return [piece]
    parts, wide = piece.text.split(), (piece.right - piece.left) / max(len(piece.text), 1)
    out, at = [], 0
    for part in parts:
        at = piece.text.index(part, at)
        left = piece.left + at * wide
        out.append(Piece(part, piece.score, left, piece.top, left + len(part) * wide, piece.bottom))
        at += len(part)
    return out


def _grid(image: np.ndarray, box, words: list[Piece]) -> list[list[list[int]]] | None:
    """Rows of cells, each with the numbers of its words, or nothing if the table
    does not hold every word exactly once."""
    height, width = image.shape[:2]
    tokens = [
        {"id": i, "text": str(i), "bbox": {"l": w.left, "t": w.top, "r": w.right, "b": w.bottom}}
        for i, w in enumerate(words)
    ]
    page = {"width": width, "height": height, "image": image, "tokens": tokens}
    cells = _structure().multi_table_predict(page, [list(box)], do_matching=True)[0]["tf_responses"]
    if not cells:
        return None
    rows = max(c["end_row_offset_idx"] for c in cells)
    columns = max(c["end_col_offset_idx"] for c in cells)
    grid: list[list[list[int]]] = [[[] for _ in range(columns)] for _ in range(rows)]
    for c in cells:  # a cell over several columns or rows is kept in its first
        held = sorted(int(t["token"]) for t in c["text_cell_bboxes"])
        grid[c["start_row_offset_idx"]][c["start_col_offset_idx"]] += held
    if (
        columns < 2
        or rows < 2
        or Counter(i for row in grid for cell in row for i in cell) != Counter(range(len(words)))
    ):
        return None
    return [row for row in grid if any(row)]


def _whole(grid: list[list[list[int]]], line_of: list[int]) -> list[list[list[int]]] | None:
    """The grid with no line of text cut into two rows. The right words in the
    wrong row would mislead, so where the model cut a line, each line becomes a row
    if the table has about as many of both, and otherwise there is no table."""
    rows_of: dict[int, set[int]] = {}
    for y, row in enumerate(grid):
        for i in (i for cell in row for i in cell):
            rows_of.setdefault(line_of[i], set()).add(y)
    if all(len(rows) == 1 for rows in rows_of.values()):
        return grid
    if abs(len(rows_of) - len(grid)) > 2:
        return None
    new = {n: [[] for _ in grid[0]] for n in sorted(rows_of)}
    for row in grid:
        for x, cell in enumerate(row):
            for i in cell:
                new[line_of[i]][x].append(i)
    return [[sorted(cell) for cell in row] for row in new.values()]


def place(image: np.ndarray, lines: tuple[Line, ...]) -> tuple[tuple[Line, ...], list[Table]]:
    """The lines of a page with each table's rows whole, and where the tables are."""
    if not likely(lines) or not available():
        return lines, []
    starts: list[list[Line]] = []
    for box in find(image):
        inside = lambda p, b=box: b[0] <= (p.left + p.right) / 2 <= b[2] and b[1] <= (p.top + p.bottom) / 2 <= b[3]
        held = [(p, n) for n, line in enumerate(lines) for p in line.pieces if not line.cells and inside(p)]
        words = [(w, p, n) for p, n in held for w in _words(p)]
        grid = _grid(image, box, [w[0] for w in words]) if words else None
        grid = _whole(grid, [n for _, _, n in words]) if grid else None
        if grid is None:
            continue
        rows = []
        for row in grid:
            cells = tuple(" ".join(words[i][0].text for i in cell).replace("|", "¦") for cell in row)
            rows.append(Line(tuple(dict.fromkeys(words[i][1] for cell in row for i in cell)), cells))
        out, at = [], None
        for line in lines:
            rest = line.pieces if line.cells else tuple(p for p in line.pieces if not inside(p))
            if len(rest) == len(line.pieces):
                out.append(line)
                continue
            at = len(out) if at is None else at
            if rest:
                out.append(Line(rest))
        at = at or 0
        lines = tuple(out[:at] + rows + out[at:])
        starts.append(rows)
    first = {id(line): n for n, line in enumerate(lines)}
    return lines, [Table(first[id(rows[0])], len(rows)) for rows in starts]
