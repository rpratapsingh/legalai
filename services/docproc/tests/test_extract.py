import numpy as np

from docproc.extract import usable, well_read
from docproc.ocr import (
    TALL,
    EnglishAndHindi,
    Piece,
    Reading,
    devanagari,
    foreign,
    in_lines,
    level,
    tilt,
    without_foreign,
)


def test_real_text_is_usable():
    assert usable("The appellant was dismissed from service after an inquiry into his conduct.")
    assert usable("अपीलकर्ता को जांच के बाद सेवा से बर्खास्त कर दिया गया था और उसने अपील दायर की।")


def test_empty_and_garbled_pages_go_to_ocr():
    assert not usable("")
    assert not usable("  12  ")
    assert not usable("~ .. | ^ 1 ; , . - _ = + * # @ ! ? / \\ 0 9 8 7 6 5 4 3 2 1 ; : , . - ~ ~ | | . . ,")
    assert not usable("\ufffd\ue000\ue001" * 40 + "some words among broken characters here")


SCHEDULE = "\n".join(f"Item {n}: seals {n * 12} at Rs. {n + 3},34,192 due 9.0{n}.2025" for n in range(1, 9))
STATEMENT = "\n".join(f"0{n}.04.2024 {n}1,250.00 ₹{n},32,000/- 18%" for n in range(1, 9))


def test_a_page_of_amounts_is_usable():
    assert usable(SCHEDULE)
    assert usable(STATEMENT)


def test_a_broken_text_layer_full_of_digits_goes_to_ocr():
    assert not usable(SCHEDULE + "\ufffd\ue000" * 10)
    assert not usable("4 1 7 0 3 9 2 8 5 6 " * 10)  # loose digits are not figures
    # A font that numbers its letters from "!" on, in the order they were first used.
    words = "The appellant was dismissed from service after an inquiry into his conduct. " * 3
    order = {c: chr(33 + n) for n, c in enumerate(dict.fromkeys(words.replace(" ", "")))}
    assert not usable("".join(order.get(c, " ") for c in words))


def test_a_page_of_amounts_must_be_read_with_confidence():
    assert well_read(Reading(SCHEDULE, 0.98)) and well_read(Reading(STATEMENT, 0.98))
    assert not well_read(Reading(SCHEDULE, 0.78)) and not well_read(Reading(STATEMENT, 0.78))
    # Symbols are noise however sure the engine is. Words may be doubtful: they get a warning.
    assert not well_read(Reading("}!_>?[:-}.?/_>=;*:~1+#}*;[=+-. *@/-/!+^^.@,}}/{" * 4, 0.99))
    assert well_read(Reading("The appellant was dismissed from service after an inquiry.", 0.7))


class Models(EnglishAndHindi):
    """The real way of choosing, with two models whose readings the test sets."""

    def __init__(self, english: list, hindi: list):
        self._english, self._hindi, self.asked = "english", "hindi", 0
        self.readings = {"english": english, "hindi": hindi}

    def _as_hindi(self):
        return self._hindi

    def _words(self, model, images):
        if model == "hindi":
            self.asked += len(images)
        return [self.readings[model][int(i[0, 0, 0])] for i in images]


def line(number: int) -> np.ndarray:
    """A picture that carries the number of its reading, and is as wide as a line."""
    return np.full((TALL, TALL * 20, 3), number, np.uint8)


def test_each_piece_is_read_in_the_language_that_fits():
    english = ("The appeal is allowed and the order is set aside.", 0.97)
    hindi = ("अपील स्वीकार की जाती है और आदेश रद्द किया जाता है।", 0.96)
    nonsense = ("市政可前即市师阿 1013 HR.THT 市市灭浙意前即市师阿可守", 0.92)
    both = Models([english, nonsense], [("The appeal is a lowed", 0.99), hindi])
    assert both._best([line(0), line(1)]) == [english, hindi]
    assert both.asked == 1  # a piece that is good in English is not read again
    assert foreign(hindi[0]) == 0 and foreign(nonsense[0]) > 0.5
    assert devanagari(hindi[0]) == 1 and devanagari(english[0]) == 0


def test_a_hindi_line_of_which_only_the_digits_were_read_is_tried_again():
    hindi = ("प्रतिवादी को 90,94,828 रुपये की राशि चेक संख्या 757688 द्वारा दी गई।", 0.96)
    assert Models([("90,94,828 757688", 0.98)], [hindi])._best([line(0)]) == [hindi]


def piece(text: str, left: float, top: float, right: float, bottom: float) -> Piece:
    return Piece(text, 0.99, left, top, right, bottom)


def test_pieces_at_one_height_make_a_line():
    lines = in_lines([piece("2", 10, 60, 30, 80), piece("paid", 200, 11, 260, 31), piece("1", 10, 10, 30, 30)])
    assert [x.text for x in lines] == ["1 paid", "2"]


def test_a_page_that_lies_askew_is_straightened():
    drop = 0.03
    boxes = []
    for row in range(12):
        for left in (100, 500, 900):
            top = 100 + row * 60 + drop * left
            boxes.append(
                np.float32(
                    [[left, top], [left + 200, top + 200 * drop], [left + 200, top + 30 + 200 * drop], [left, top + 30]]
                )
            )
    assert abs(tilt(boxes) - drop) < 0.003
    _, straight = level(np.full((1000, 1200, 3), 255, np.uint8), boxes)
    assert abs(tilt(straight)) < 0.003
    image = np.zeros((50, 50, 3), np.uint8)
    assert level(image, straight[:1])[0] is image  # one piece says nothing about the page


def test_a_figure_below_its_label_stays_on_its_own_line():
    flat = lambda x, y, w: np.float32([[x, y], [x + w, y], [x + w, y + 30], [x, y + 30]])
    for boxes in (
        [flat(100, 100, 150), flat(1100, 160, 150)],
        [flat(100, 100 + 60 * n, 1200) for n in range(8)]
        + [flat(100, 600, 150), flat(1100, 640, 150), flat(100, 700, 150), flat(1100, 740, 150)],
    ):
        assert abs(tilt(boxes)) < 0.002


def test_one_stray_sign_does_not_cost_the_line():
    assert without_foreign("Paid 元 4,34,192 on 15/05/2017") == "Paid  4,34,192 on 15/05/2017"
    assert without_foreign("市政可前即市师阿 1013 HR") == ""


def test_a_hindi_reading_too_poor_to_use_does_not_replace_an_english_one():
    english = ("Paid 700", 0.55)
    longer = ("क ख ग घ च छ ज झ ट ठ ड ढ त थ द ध न प फ ब भ म", 0.45)
    assert Models([english], [longer])._best([line(0)]) == [english]
