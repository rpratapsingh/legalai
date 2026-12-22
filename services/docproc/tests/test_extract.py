from docproc.extract import usable
from docproc.ocr import EnglishAndHindi, Reading, foreign


def test_real_text_is_usable():
    assert usable("The appellant was dismissed from service after an inquiry into his conduct.")
    assert usable("अपीलकर्ता को जांच के बाद सेवा से बर्खास्त कर दिया गया था और उसने अपील दायर की।")


def test_empty_and_garbled_pages_go_to_ocr():
    assert not usable("")
    assert not usable("  12  ")
    assert not usable("~ .. | ^ 1 ; , . - _ = + * # @ ! ? / \\ 0 9 8 7 6 5 4 3 2 1 ; : , . - ~ ~ | | . . ,")
    assert not usable("\ufffd\ue000\ue001" * 40 + "some words among broken characters here")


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
