"""Reads scanned pages. The engine is chosen by configuration, not by callers."""

import os
from dataclasses import dataclass, replace
from functools import lru_cache
from typing import Protocol

import numpy as np


@dataclass(frozen=True)
class Reading:
    text: str
    confidence: float  # 0 to 1, weighted by the length of each line
    hindi: bool = False
    # Each line with where it is on the image: (text, left, top, right, bottom).
    lines: tuple[tuple[str, float, float, float, float], ...] = ()


class Engine(Protocol):
    def read(self, image: np.ndarray) -> Reading: ...


class Rapid:
    def __init__(self, hindi: bool = False) -> None:
        from rapidocr import RapidOCR
        from rapidocr.utils.typings import LangRec, ModelType, OCRVersion

        params: dict = {"Global.log_level": "error"}
        if hindi:
            # The newest engine has no Hindi model, so this part uses the one before it.
            params |= {
                "Rec.lang_type": LangRec.DEVANAGARI,
                "Rec.ocr_version": OCRVersion.PPOCRV5,
                "Rec.model_type": ModelType.MOBILE,
            }
        self._engine = RapidOCR(params=params)
        self._params = params
        self._lines = None

    def read_line(self, image: np.ndarray) -> str:
        """Reads an image already cut to one line, without looking for text first."""
        # An engine of its own: asking the page engine not to look for text changes
        # it for every later page too.
        if self._lines is None:
            from rapidocr import RapidOCR

            self._lines = RapidOCR(params=self._params | {"Global.use_det": False, "Global.use_cls": False})
        out = self._lines(image)
        return " ".join(out.txts or ())

    def read(self, image: np.ndarray) -> Reading:
        out = self._engine(image)
        if out.txts is None or len(out.txts) == 0:
            return Reading("", 0.0)
        rows = [
            (box[:, 1].mean(), box[:, 0].min(), box[:, 1].max() - box[:, 1].min(), text, score, box)
            for box, text, score in zip(out.boxes, out.txts, out.scores, strict=False)
        ]
        rows.sort(key=lambda r: r[0])
        # Pieces at about the same height belong to one line, read left to right.
        lines: list[list] = []
        for row in rows:
            if lines and row[0] - lines[-1][0][0] < 0.5 * min(row[2], lines[-1][0][2]):
                lines[-1].append(row)
            else:
                lines.append([row])
        lines = [sorted(line, key=lambda r: r[1]) for line in lines]
        placed = tuple(
            (
                " ".join(r[3] for r in line),
                float(min(r[5][:, 0].min() for r in line)),
                float(min(r[5][:, 1].min() for r in line)),
                float(max(r[5][:, 0].max() for r in line)),
                float(max(r[5][:, 1].max() for r in line)),
            )
            for line in lines
        )
        weight = sum(len(r[3]) for r in rows) or 1
        return Reading(
            "\n".join(p[0] for p in placed), float(sum(r[4] * len(r[3]) for r in rows) / weight), lines=placed
        )


def foreign(text: str) -> float:
    """Share of letters from scripts that Indian case files do not use. An
    engine given a script it does not know answers in these, with confidence."""
    letters = [c for c in text if c.isalpha()]
    odd = sum(0x2E80 <= ord(c) <= 0x9FFF or 0xAC00 <= ord(c) <= 0xD7AF or 0xF900 <= ord(c) <= 0xFFEF for c in letters)
    return odd / len(letters) if letters else 0.0


class EnglishAndHindi:
    """Tries English, and Hindi when that reads badly. Keeps the better one."""

    GOOD = 0.9

    def __init__(self) -> None:
        self._english = Rapid()
        self._hindi: Rapid | None = None

    def read_line(self, image: np.ndarray) -> str:
        return self._english.read_line(image)  # figures are the same in both scripts here

    def read(self, image: np.ndarray) -> Reading:
        first = self._english.read(image)
        if first.confidence >= self.GOOD and foreign(first.text) < 0.01:
            return first
        if self._hindi is None:
            self._hindi = Rapid(hindi=True)
        second = self._hindi.read(image)
        worth = lambda r: r.confidence * (1 - foreign(r.text)) * min(1.0, len(r.text) / 40)
        best = max(first, second, key=worth)
        if foreign(best.text) > 0.02:
            return Reading("", 0.0)
        return replace(best, hindi=best is second)


ENGINES = {"rapidocr": EnglishAndHindi}


@lru_cache(maxsize=1)
def engine() -> Engine:
    name = os.environ.get("OCR_ENGINE", "rapidocr")
    if name not in ENGINES:
        raise ValueError(f"unknown OCR engine {name!r}; choose one of {sorted(ENGINES)}")
    return ENGINES[name]()
