from docproc.extract import usable, well_read
from docproc.ocr import EnglishAndHindi, Reading, foreign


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


def engine(english: Reading, hindi: Reading) -> EnglishAndHindi:
    class Says:
        def __init__(self, r):
            self.r = r

        def read(self, _):
            return self.r

    e = EnglishAndHindi.__new__(EnglishAndHindi)
    e._english, e._hindi = Says(english), Says(hindi)
    return e


def test_the_better_language_wins_and_nonsense_never_does():
    english = Reading("The appeal is allowed and the order of the High Court is set aside.", 0.97)
    hindi = Reading("अपील स्वीकार की जाती है और उच्च न्यायालय का आदेश रद्द किया जाता है।", 0.93)
    nonsense = Reading("市政可前即市师阿 1013 HR.THT 市市灭浙意前即市师阿可守", 0.66)
    assert engine(english, nonsense).read(None) == english
    chosen = engine(nonsense, hindi).read(None)
    assert chosen.text == hindi.text and chosen.hindi
    assert engine(nonsense, nonsense).read(None).text == ""
    assert foreign(hindi.text) == 0 and foreign(nonsense.text) > 0.5
