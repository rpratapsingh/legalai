"""Reads scanned pages. The engine is chosen by configuration, not by callers.

A page is read in steps: find the pieces of text, turn the page if it lies on its
side or upside down, read every piece as English, and read the pieces that came
out badly as Hindi. The better reading of each piece is kept, so a page may mix both.
"""

import os
import re
from dataclasses import dataclass, field
from functools import lru_cache
from typing import Protocol

import numpy as np


FEWEST = 0.9  # letters in a piece for each time its height fits in its width; print has about two
THREADS = 4  # processors one page may use at once
ROOM = 0.14  # of a line's height
LONG = 8  # times as wide as high: four words or so
STRAY = 0.3  # with more foreign letters than this a piece is nonsense, not a line with a slip
NEAR = 0.006  # how far the slope of the edges may be corrected; a third of a line across a page
MOST_TILT = 0.07  # four degrees; a page put down by hand is rarely further off
TALL = 48  # pixels: the height of a line in the engine's models


@dataclass(frozen=True)
class Piece:
    """Words the engine found together, and the box around them in pixels."""

    text: str
    score: float
    left: float
    top: float
    right: float
    bottom: float


@dataclass(frozen=True)
class Line:
    pieces: tuple[Piece, ...]
    cells: tuple[str, ...] = ()  # for a row of a table
    said: str = ""  # the exact words, when the file itself gave them

    @property
    def text(self) -> str:
        if self.cells:
            return re.sub(" +", " ", " | ".join(self.cells)).strip()
        return self.said or " ".join(p.text for p in self.pieces)


@dataclass(frozen=True)
class Reading:
    text: str
    confidence: float  # 0 to 1, weighted by the length of each piece
    lines: tuple[Line, ...] = ()
    hindi: float = 0.0  # the share of its letters that are Devanagari
    lost: float = 0.0  # share of the text seen on the page that could not be read and was left out
    page: np.ndarray | None = field(default=None, compare=False, repr=False)  # upright and level; the boxes are on it


class Engine(Protocol):
    def read(self, image: np.ndarray) -> Reading: ...

    def read_pieces(self, images: list[np.ndarray]) -> list[str]: ...

    def find(self, image: np.ndarray) -> list[np.ndarray]: ...


def foreign(text: str) -> float:
    """Share of letters from scripts that Indian case files do not use. An
    engine given a script it does not know answers in these, with confidence."""
    letters = [c for c in text if c.isalpha()]
    odd = sum(0x2E80 <= ord(c) <= 0x9FFF or 0xAC00 <= ord(c) <= 0xD7AF or 0xF900 <= ord(c) <= 0xFFEF for c in letters)
    return odd / len(letters) if letters else 0.0


def without_foreign(text: str) -> str:
    """The text without letters of such scripts. One stray sign, such as a rupee
    sign read as Chinese, must not cost the line it stands in."""
    return "".join(c for c in text if not foreign(c)) if foreign(text) <= STRAY else ""


def devanagari(text: str) -> float:
    letters = [c for c in text if c.isalpha() or "\u0900" <= c <= "\u097f"]
    return sum("\u0900" <= c <= "\u097f" for c in letters) / len(letters) if letters else 0.0


def worth(text: str, score: float, image: np.ndarray) -> float:
    """How far a reading can be believed. The English model reads the digits of a
    Hindi line with confidence and leaves out the words, so a reading that is far
    too short for its piece counts for less."""
    height, width = image.shape[:2]
    return score * (1 - foreign(text)) * min(1.0, len(text) / max(FEWEST * width / height, 1))


def roomy(image: np.ndarray) -> np.ndarray:
    """A long piece with a little room above and below. Cut close to its letters,
    a line of print loses about one space in twenty: "Learned senior" becomes one
    word, which no search finds. A short piece, such as a cell of a table, is read
    better as it is."""
    height, width = image.shape[:2]
    room = round(height * ROOM) if width > LONG * height else 0
    return np.pad(image, ((room, room), (0, 0), (0, 0)), mode="edge") if room else image


def sized(image: np.ndarray, stretch: float = 1.0) -> np.ndarray:
    """A piece at the height the models read. Shrinking it smoothly keeps the thin
    spaces between words, which the engine's own quick way of shrinking loses."""
    import cv2

    height, width = image.shape[:2]
    size = (max(int(width * TALL / height * stretch), 1), TALL)
    return cv2.resize(image, size, interpolation=cv2.INTER_AREA if height > TALL else cv2.INTER_CUBIC)


class EnglishAndHindi:
    """RapidOCR, with its English model and its Hindi model.

    Its own step that turns single lines is left off: it turned correct Hindi
    lines upside down, which spoiled two thirds of the words on a Hindi page. The
    direction is worked out for the whole page here instead.
    """

    GOOD = 0.9  # a piece read as English below this is tried as Hindi as well
    LEAST = 0.5  # a piece read worse than this by both is left out
    SAMPLE = 12  # pieces that decide which way up a page is
    CLEARLY = 0.08  # how much better the other way up must read
    WIDER = 1.1  # the Hindi model drops fewer vowel signs when a line is a little wider

    def __init__(self) -> None:
        self._find = self._model(**{"Global.use_rec": False})
        self._english = self._model(**{"Global.use_det": False})
        self._hindi = None

    @staticmethod
    def _model(**params):
        from rapidocr import RapidOCR

        fixed = {
            "Global.log_level": "error",
            "Global.use_cls": False,
            "EngineConfig.onnxruntime.intra_op_num_threads": THREADS,
        }
        return RapidOCR(params=fixed | params)

    def _as_hindi(self):
        if self._hindi is None:
            from rapidocr.utils.typings import LangRec, ModelType, OCRVersion

            # The newest engine has no Hindi model, so this part uses the one before it.
            self._hindi = self._model(
                **{
                    "Global.use_det": False,
                    "Rec.lang_type": LangRec.DEVANAGARI,
                    "Rec.ocr_version": OCRVersion.PPOCRV5,
                    "Rec.model_type": ModelType.MOBILE,
                }
            )
        return self._hindi

    def load(self) -> None:
        """Loads every model, so that a missing one shows before a file is opened."""
        for model in (self._english, self._as_hindi()):
            model.recognize_txt([np.full((32, 64, 3), 255, np.uint8)])
        self._find(np.full((64, 64, 3), 255, np.uint8))

    def _words(self, model, images: list[np.ndarray]) -> list[tuple[str, float]]:
        if not images:
            return []
        out = model.recognize_txt(images)
        return [(text.strip(), float(score)) for text, score in zip(out.txts, out.scores, strict=True)]

    def _best(self, images: list[np.ndarray]) -> list[tuple[str, float]]:
        """Each piece as English, or as Hindi where that reads better."""
        best = self._words(self._english, [sized(roomy(i)) for i in images])
        sure = [worth(*read, image) for read, image in zip(best, images, strict=True)]
        weak = [i for i, w in enumerate(sure) if w < self.GOOD]
        again = self._words(self._as_hindi(), [sized(images[i], self.WIDER) for i in weak]) if weak else []
        for i, read in zip(weak, again, strict=True):
            usable = read[1] >= self.LEAST or best[i][1] < self.LEAST
            if usable and worth(*read, images[i]) > sure[i]:
                best[i] = read
        return best

    def find(self, image: np.ndarray) -> list[np.ndarray]:
        """The corners of each piece of text, without reading it."""
        found = self._find(image).boxes
        return [] if found is None else list(found)

    def read_pieces(self, images: list[np.ndarray]) -> list[str]:
        """Reads images that are each already cut to one piece."""
        return [text for text, _ in self._best(images)]

    def read(self, image: np.ndarray) -> Reading:
        from rapidocr.utils.process_img import get_rotate_crop_image

        boxes = self.find(image)
        if not boxes:
            return Reading("", 0.0)
        longer = [np.linalg.norm(b[1] - b[0]) - np.linalg.norm(b[3] - b[0]) for b in boxes]
        if sum(longer) < 0:  # most of the text runs up or down the page
            image = np.ascontiguousarray(np.rot90(image))
            boxes = self.find(image)
        cuts = [get_rotate_crop_image(image, np.float32(b)) for b in boxes]
        flip = lambda i: np.ascontiguousarray(i[::-1, ::-1])
        # A few long pieces show whether the page is upside down.
        longest = sorted(cuts, key=lambda c: -c.shape[1])[: self.SAMPLE]
        known = lambda some: np.mean([worth(*r, i) for r, i in zip(self._best(some), some, strict=True)] or [0])
        sure = known(longest)
        if sure < self.GOOD and known([flip(c) for c in longest]) > sure + self.CLEARLY:
            height, width = image.shape[:2]
            image, cuts = flip(image), [flip(c) for c in cuts]
            boxes = [np.float32([width, height]) - b[[2, 3, 0, 1]] for b in boxes]
        words = self._best(cuts)
        image, boxes = level(image, boxes)
        pieces, lost, seen = [], 0.0, 0.0
        for b, (text, score) in zip(boxes, words, strict=True):
            text = without_foreign(text)
            piece = Piece(text, score, *map(float, (*b.min(axis=0), *b.max(axis=0))))
            seen += piece.right - piece.left
            if text and score >= self.LEAST:
                pieces.append(piece)
            else:
                lost += piece.right - piece.left
        weight = sum(len(p.text) for p in pieces)
        if not weight:
            return Reading("", 0.0)
        lines = in_lines(pieces)
        text = "\n".join(line.text for line in lines)
        sure = sum(p.score * len(p.text) for p in pieces) / weight
        return Reading(text, sure, lines, devanagari(text), lost / max(seen, 1), image)


def tilt(boxes: list[np.ndarray]) -> float:
    """How far the lines drop for each pixel to the right. The long pieces' own
    edges say roughly how far. Which slope then puts the ends of most pieces at the
    same heights is asked only close to that: a figure below its label would
    otherwise make a straight page look askew, and move to the label's line."""
    along = np.array([b[1] - b[0] for b in boxes])
    talls = np.array([max(float(np.linalg.norm(b[3] - b[0])), 1.0) for b in boxes])
    long = along[:, 0] > 4 * talls
    if not long.any():
        return 0.0
    slopes, weights = along[long, 1] / along[long, 0], along[long, 0]
    order = np.argsort(slopes)
    middle = np.searchsorted(np.cumsum(weights[order]), weights.sum() / 2)
    rough = float(slopes[order][middle])
    if abs(rough) > MOST_TILT:
        return 0.0
    ends = np.array([((b[i] + b[j]) / 2) for b in boxes for i, j in ((0, 3), (1, 2))])
    size = max(float(np.median(talls)) / 4, 1)

    def together(slope: float) -> float:
        heights = (ends[:, 1] - slope * ends[:, 0]) / size
        counts = np.bincount((heights - heights.min()).round().astype(int))
        return float((np.convolve(counts, [0.5, 1, 0.5]) ** 2).sum())

    near = np.linspace(rough - NEAR, rough + NEAR, 13)
    found = np.array([together(x) for x in near])
    best = near[found >= found.max() * 0.98]
    return float(best[np.abs(best - rough).argmin()])  # when several fit as well, the one the edges show


def level(image: np.ndarray, boxes: list[np.ndarray]) -> tuple[np.ndarray, list[np.ndarray]]:
    """Straightens a page that lies askew, so that its lines and tables line up."""
    import cv2

    slope = tilt(boxes) if len(boxes) > 1 else 0.0
    if abs(slope) < 0.002:
        return image, boxes
    height, width = image.shape[:2]
    turn = cv2.getRotationMatrix2D((width / 2, height / 2), float(np.degrees(np.arctan(slope))), 1)
    image = cv2.warpAffine(image, turn, (width, height), borderMode=cv2.BORDER_REPLICATE)
    return image, [np.float32(b) @ turn[:, :2].T.astype(np.float32) + turn[:, 2].astype(np.float32) for b in boxes]


def in_lines(pieces: list[Piece]) -> tuple[Line, ...]:
    """Puts pieces at about the same height on one line, read left to right."""
    height = lambda p: (p.top + p.bottom) / 2
    lines: list[list[Piece]] = []
    for piece in sorted(pieces, key=height):
        first = lines[-1][0] if lines else piece
        if lines and height(piece) - height(first) < 0.5 * min(piece.bottom - piece.top, first.bottom - first.top):
            lines[-1].append(piece)
        else:
            lines.append([piece])
    return tuple(Line(tuple(sorted(line, key=lambda p: p.left))) for line in lines)


ENGINES = {"rapidocr": EnglishAndHindi}


@lru_cache(maxsize=1)
def engine() -> Engine:
    name = os.environ.get("OCR_ENGINE", "rapidocr")
    if name not in ENGINES:
        raise ValueError(f"unknown OCR engine {name!r}; choose one of {sorted(ENGINES)}")
    return ENGINES[name]()
