"""Measures how well docproc reads files, against text that is known exactly.

Usage: python score_ocr.py <folder for the pages and results> [judgment|table|hindi ...] [unseen]
It needs Chrome. All the pages take about five minutes; naming kinds reads only those.
"unseen" uses other pages, for checking a rule that was tuned on the usual ones.

Each page's true text is known: it is invented here, or it is the typed text of a
recent public judgment in data/sc-full, which is drawn as an image and read back.
The images are then spoiled on purpose, always the same way, and read by the
code that reads a lawyer's file. Only scores are printed, never a page's text.
"""

import html
import io
import json
import random
import re
import subprocess
import sys
import time
import unicodedata
from collections import Counter
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

import numpy as np

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "services/docproc"))
CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
JUDGMENTS, TABLES, HINDI, MIXED = 12, 8, 8, 4
UNSEEN = 1000 if "unseen" in sys.argv else 0
QUALITIES = ("clean", "office scan", "poor photocopy", "phone photo")

ENGLISH = [
    "The supply agreement dated {d} was signed at Jaipur by both parties.",
    "Our client paid Rs. {a} by cheque no. {n} on {d}.",
    "The looms were to be delivered within {k} days of the advance.",
    "Interest at {p}% per annum is claimed on the sum of Rs. {a} from {d}.",
    "Invoice no. {n} for Rs. {a} remains unpaid despite two reminders.",
    "The notice was sent by registered post and received on {d}.",
    "The supplier says the delay was caused by a strike at its works.",
]
HINDI_LINES = [
    "वादी ने दिनांक {d} को प्रतिवादी के साथ आपूर्ति अनुबंध पर हस्ताक्षर किए।",
    "प्रतिवादी को {a} रुपये की राशि चेक संख्या {n} द्वारा दी गई।",
    "अनुबंध के अनुसार माल {k} दिनों के भीतर पहुँचाया जाना था।",
    "वादी ने न्यायालय से निवेदन किया है कि उसे {p}% वार्षिक ब्याज दिलाया जाए।",
    "गवाह ने अपने बयान में कहा कि सूचना पंजीकृत डाक से भेजी गई थी।",
    "प्रतिवादी ने दिनांक {d} के नोटिस का कोई उत्तर नहीं दिया।",
    "किरायेदार ने मकान का कब्जा छोड़ने से इनकार कर दिया।",
    "अभियुक्त को जमानत पर रिहा करने का आदेश पारित किया गया।",
    "दोनों पक्षों की दलीलें सुनने के बाद मामला {d} तक स्थगित किया गया।",
    "बकाया किराया {a} रुपये है, जिसका भुगतान अभी तक नहीं हुआ।",
]
FONTS = ["Kohinoor Devanagari", "Devanagari Sangam MN", "ITF Devanagari"]


# The pages -----------------------------------------------------------------


def money(r: random.Random) -> str:
    whole = str(r.randint(10_000, 99_99_999))
    head, tail = whole[:-3], whole[-3:]
    parts = []
    while head:
        parts.insert(0, head[-2:])
        head = head[:-2]
    return ",".join([*parts, tail]) + r.choice(["", ".00", f".{r.randint(10, 99)}"])


def day(r: random.Random) -> str:
    return f"{r.randint(1, 28):02}{r.choice('/.')}{r.randint(1, 12):02}/{r.randint(2015, 2026)}".replace(".", "/")


def fill(line: str, r: random.Random) -> str:
    return line.format(d=day(r), a=money(r), n=r.randint(100_000, 999_999), k=r.randint(10, 90), p=r.randint(6, 24))


def invented() -> list[dict]:
    pages = []
    for i in range(TABLES):
        r = random.Random(100 + i + UNSEEN)
        rows = [["No.", "Date", "Particulars", "Invoice", "Amount (Rs.)"]]
        what = [
            "Loom spare parts",
            "Transport to Jaipur",
            "Bearing sets",
            "Advance paid",
            "Repair charges",
            "Cotton yarn",
        ]
        rows += [[str(n), day(r), r.choice(what), str(r.randint(10_000, 99_999)), money(r)] for n in range(1, 15)]
        pages.append({"kind": "table", "rows": rows, "ruled": i % 2 == 0, "before": [fill(ENGLISH[4], r)]})
    for i in range(HINDI):
        r = random.Random(200 + i + UNSEEN)
        pages.append(
            {
                "kind": "hindi",
                "lines": [fill(x, r) for x in r.sample(HINDI_LINES, 10) + r.sample(HINDI_LINES, 5)],
                "font": FONTS[i % 3],
            }
        )
    for i in range(MIXED):
        r = random.Random(300 + i + UNSEEN)
        both = [x for pair in zip(r.sample(HINDI_LINES, 6), r.sample(ENGLISH, 6), strict=True) for x in pair]
        pages.append({"kind": "hindi and english", "lines": [fill(x, r) for x in both], "font": FONTS[i % 3]})
    for p in pages:
        lines = p.get("before", []) + p.get("lines", []) + [" ".join(row) for row in p.get("rows", [])]
        p["truth"] = "\n".join(lines)
    return pages


def as_pdf(pages: list[dict], folder: Path) -> bytes:
    body = []
    for p in pages:
        parts = [f"<p>{html.escape(x)}</p>" for x in p.get("before", []) + p.get("lines", [])]
        if rows := p.get("rows"):
            cells = "".join("<tr>" + "".join(f"<td>{html.escape(c)}</td>" for c in row) + "</tr>" for row in rows)
            parts.append(f"<table class={'ruled' if p['ruled'] else 'plain'}>{cells}</table>")
        body.append(
            f"<section style=\"font-family:'Times New Roman','{p.get('font', '')}'\">{''.join(parts)}</section>"
        )
    style = "@page{size:A4;margin:22mm}body{margin:0;font-size:13pt;line-height:1.5}section{break-after:page}section:last-child{break-after:auto}p{margin:0 0 9pt}table{border-collapse:collapse;width:100%;font-size:11.5pt}td{padding:3pt 6pt}.ruled td{border:1px solid #000}td:last-child{text-align:right}"
    (folder / "pages.html").write_text(f"<!doctype html><meta charset=utf-8><style>{style}</style>{''.join(body)}")
    subprocess.run(
        [CHROME, "--headless", "--disable-gpu", "--no-pdf-header-footer", f"--user-data-dir={folder / 'chrome'}", f"--print-to-pdf={folder / 'pages.pdf'}", (folder / "pages.html").as_uri()],
        check=True, capture_output=True, timeout=60,
    )  # fmt: skip
    return (folder / "pages.pdf").read_bytes()


def judgments() -> list[tuple[str, int, str]]:
    """Pages of recent judgments, whose typed text is exact."""
    import pypdfium2 as pdfium

    files = sorted(p for y in (2023, 2024) for p in (ROOT / "data/sc-full").glob(f"{y}_*.pdf"))
    random.Random(7 + UNSEEN).shuffle(files)
    found = []
    for path in files:
        pdf = pdfium.PdfDocument(path)
        if len(pdf) > 8:
            number = len(pdf) // 2
            text = pdf[number].get_textpage().get_text_range()
            if 250 < len(text.split()) and text.isprintable() is False and "\ufffd" not in text:
                found.append((str(path), number, text))
        pdf.close()
        if len(found) == JUDGMENTS:
            break
    return found


def spoil(image, quality: str, seed: int):
    """Makes a clean page look as it comes from a scanner, a copier or a phone."""
    import cv2

    r = np.random.default_rng(seed)
    height, width = image.shape[:2]
    if quality == "typed stamp":  # the stamp itself is added to the file
        return spoil(image, "office scan", seed)
    if quality == "upside down":
        return np.ascontiguousarray(image[::-1, ::-1])
    if quality == "sideways":
        return np.ascontiguousarray(np.rot90(image))
    if quality == "clean":
        return image
    tilt, small, blur, noise, jpeg = {
        "office scan": (0.7, 0.9, 0.6, 5, 70),
        "poor photocopy": (1.8, 0.5, 0.9, 16, 35),
        "phone photo": (1.2, 0.75, 1.0, 7, 60),
    }[quality]
    gray = cv2.cvtColor(image, cv2.COLOR_RGB2GRAY)
    turn = cv2.getRotationMatrix2D((width / 2, height / 2), float(r.uniform(-tilt, tilt)), 1)
    gray = cv2.warpAffine(gray, turn, (width, height), borderValue=255)
    if quality == "phone photo":
        corners = np.float32([[0, 0], [width, 0], [width, height], [0, height]])
        moved = corners + r.uniform(-0.03, 0.03, (4, 2)).astype(np.float32) * np.float32([width, height])
        gray = cv2.warpPerspective(gray, cv2.getPerspectiveTransform(corners, moved), (width, height), borderValue=120)
        light = np.linspace(0.55, 1.0, width)[None, :] * np.linspace(1.0, 0.85, height)[:, None]
        gray = (gray * light).astype(np.uint8)
    gray = cv2.resize(cv2.resize(gray, None, fx=small, fy=small, interpolation=cv2.INTER_AREA), (width, height))
    gray = cv2.GaussianBlur(gray, (0, 0), blur).astype(np.float32) + r.normal(0, noise, gray.shape)
    if quality == "poor photocopy":  # faint in places and too dark in others, with specks
        gray = (gray - 128) * 1.7 + 150
        gray[r.random(gray.shape) < 0.0015] = 0
    _, packed = cv2.imencode(".jpg", np.clip(gray, 0, 255).astype(np.uint8), [cv2.IMWRITE_JPEG_QUALITY, jpeg])
    return cv2.cvtColor(cv2.imdecode(packed, cv2.IMREAD_GRAYSCALE), cv2.COLOR_GRAY2RGB)


# The scores ----------------------------------------------------------------


def distance(a, b) -> int:
    """Fewest changes that turn a into b (Myers, on whole numbers as bits)."""
    if not a:
        return len(b)
    where: dict = {}
    for i, x in enumerate(a):
        where[x] = where.get(x, 0) | 1 << i
    full, last = (1 << len(a)) - 1, 1 << (len(a) - 1)
    up, down, score = full, 0, len(a)
    for x in b:
        match = where.get(x, 0)
        diagonal = (((match & up) + up) ^ up) | match | down
        plus, minus = down | ~(diagonal | up) & full, up & diagonal
        score += bool(plus & last) - bool(minus & last)
        plus, minus = (plus << 1 | 1) & full, minus << 1 & full
        up, down = minus | ~(diagonal | plus) & full, plus & diagonal
    return score


SAME = str.maketrans(
    {"“": '"', "”": '"', "‘": "'", "’": "'", "–": "-", "—": "-", "\ufffe": "-", "\x02": "-", "|": "।", "₹": ""}
)
FIGURE = re.compile(r"\d[\d,./:-]*\d")


def tidy(text: str) -> str:
    return unicodedata.normalize("NFC", text).translate(SAME).replace("\u200c", "").replace("\u200d", "")


def words(text: str) -> list[str]:
    return [w for w in (x.strip(".,;:!?()[]{}'\"।-") for x in tidy(text).split()) if w]


def numbers(text: str) -> Counter:
    plain = "".join(str(unicodedata.digit(c)) if c.isdigit() and not c.isascii() else c for c in tidy(text))
    return Counter(FIGURE.findall(plain))


def score(truth: str, page: dict, doc: dict, rows: list | None) -> dict:
    got = page["text"].replace("|", " ") if page.get("tables") else page["text"]
    true_words, got_words = words(truth), words(got)
    a, b = "".join(true_words), "".join(got_words)
    known, seen = numbers(truth), numbers(got)
    warned = bool(doc["warnings"])
    marked = Counter()
    for d in doc["doubts"]:
        marked += numbers(d["read_as"])
    invented_figures = seen - known
    out = {
        "words": len(true_words),
        "letters_right": max(0, 1 - distance(a, b) / max(len(a), 1)),
        "words_right": max(0, 1 - distance(true_words, got_words) / max(len(true_words), 1)),
        "words_found": sum((Counter(true_words) & Counter(got_words)).values()) / max(len(true_words), 1),
        "numbers": known.total(),
        "numbers_right": (known & seen).total(),
        "numbers_wrong": invented_figures.total(),
        "wrong_unmarked": 0 if warned else (invented_figures - marked).total(),
        "right_but_marked": ((seen & known) & marked).total(),
        "confidence": page.get("confidence", 0),
        "method": page["method"],
        "warned": warned,
        "marked": len(doc["doubts"]) / max(sum(bool(FIGURE.search(x)) for x in got.split("\n")), 1),
    }
    if rows:
        squeeze = lambda x: re.sub(r"\s", "", tidy(x))
        lines = {squeeze(x) for x in got.split("\n")}
        out |= {"cells": sum(map(len, rows)), "cells_right": cells(rows, page)}
        out |= {"rows": len(rows), "rows_right": sum(squeeze("".join(row)) in lines for row in rows)}
    return out


def draw(pdf: bytes | str, number: int):
    import pypdfium2 as pdfium

    from docproc.extract import OCR_DPI

    return pdfium.PdfDocument(pdf)[number].render(scale=OCR_DPI / 72).to_numpy()[:, :, :3].copy()


def stamped(scan: bytes) -> bytes:
    """A scan with one line of typed text, as a court's filing system adds it."""
    import ctypes

    import pypdfium2 as pdfium

    raw = pdfium.raw
    pdf = pdfium.PdfDocument(scan)
    page, words = pdf[0], "Digitally filed before the Example Court on fourteenth June, page one\0"
    line = raw.FPDFPageObj_NewTextObj(pdf.raw, b"Helvetica", 9.0)
    held = ctypes.create_string_buffer(words.encode("utf-16-le"))
    raw.FPDFText_SetText(line, ctypes.cast(held, raw.FPDF_WIDESTRING))
    raw.FPDFPageObj_Transform(line, 1, 0, 0, 1, 40, page.get_size()[1] - 14)
    raw.FPDFPage_InsertObject(page.raw, line)
    raw.FPDFPage_GenerateContent(page.raw)
    out = io.BytesIO()
    pdf.save(out)
    return out.getvalue()


def cells(true: list, page: dict) -> int:
    """How many cells of the true table hold the right words in the right place. A
    table that lost its first row or column still keeps the others."""
    bare = lambda x: re.sub(r"[\s|।]", "", tidy(x))
    lines, best = page["text"].split("\n"), 0
    for t in page.get("tables", []):
        grid = [[bare(c) for c in line.split("|")] for line in lines[t["line"] : t["line"] + t["rows"]]]
        at = lambda y, x, g=grid: g[y][x] if 0 <= y < len(g) and 0 <= x < len(g[y]) else None
        for down in (-1, 0, 1):
            for across in (-1, 0, 1):
                hits = sum(at(y + down, x + across) == bare(c) for y, row in enumerate(true) for x, c in enumerate(row))
                best = max(best, hits)
    return best


def few_threads() -> None:
    """Several pages are read at once here, so each one gets fewer processors."""
    from docproc import ocr

    ocr.THREADS = 2


def read(job: dict) -> dict:
    from PIL import Image

    from docproc import extract, office

    image = Image.fromarray(spoil(draw(job["pdf"], job["page"]), job["quality"], job["seed"]))
    held = io.BytesIO()
    phone = job["quality"] == "phone photo"
    if phone:
        image.save(held, "JPEG", quality=85)
    else:
        image.save(held, "PDF", resolution=200)
    data = stamped(held.getvalue()) if job["quality"] == "typed stamp" else held.getvalue()
    began = time.monotonic()
    doc = (office.image if phone else extract.extract)(data)
    took = time.monotonic() - began
    truth, page = job["truth"], doc["pages"][0]
    if job["kind"] == "judgment":  # the letters printed down the margin are not text
        margin = lambda x: re.sub(r"(?<!\S)[A-H](?!\S)", " ", x)
        truth, page = margin(truth), page | {"text": margin(page["text"])}
    return {"kind": job["kind"], "quality": job["quality"], "seconds": took} | score(truth, page, doc, job.get("rows"))


def typed(pages: list[dict], pdf: bytes) -> list[dict]:
    """The same pages with their typed text, and as Word files."""
    import docx

    from docproc import extract, word

    out = []
    whole = extract.extract(pdf)
    for i, p in enumerate(pages):
        page = whole["pages"][i]
        doc = {"warnings": [w for w in whole["warnings"] if w.startswith(f"page {i + 1}:")], "doubts": []}
        out.append({"kind": p["kind"], "quality": "typed PDF"} | score(p["truth"], page, doc, p.get("rows")))
        d = docx.Document()
        for line in p.get("before", []) + p.get("lines", []):
            d.add_paragraph(line)
        if rows := p.get("rows"):
            t = d.add_table(len(rows), len(rows[0]))
            for y, row in enumerate(rows):
                for x, cell in enumerate(row):
                    t.cell(y, x).text = cell
        held = io.BytesIO()
        d.save(held)
        doc = word.extract(held.getvalue())
        doc["pages"][0]["text"] = (
            re.sub(r"(?m)^[|\s:-]+$|\|", " ", doc["pages"][0]["text"]) if p.get("rows") else doc["pages"][0]["text"]
        )
        out.append({"kind": p["kind"], "quality": "Word"} | score(p["truth"], doc["pages"][0], doc, p.get("rows")))
    return out


# The report ----------------------------------------------------------------


def between(results: list[dict], what) -> str:
    """A score with the range it would fall in 95 times of 100 on other such pages."""
    r = random.Random(1)
    tries = sorted(what(r.choices(results, k=len(results))) for _ in range(1000))
    return f"{what(results):6.1%} ({tries[25]:.0%} to {tries[975]:.0%})"


def average(key: str):
    return lambda rs: sum(x[key] * x["words"] for x in rs) / max(sum(x["words"] for x in rs), 1)


def share(part: str, whole: str):
    return lambda rs: sum(x.get(part, 0) for x in rs) / max(sum(x.get(whole, 0) for x in rs), 1)


def report(results: list[dict]) -> None:
    groups: dict = {}
    for x in results:
        groups.setdefault((x["kind"], x["quality"]), []).append(x)
    print(
        f"{'page':18}{'quality':16}{'n':>3} {'words in order':>22} {'numbers right':>22}  letters  found  rows  cells  conf  warned  wrong nos (unmarked)"
    )
    for (kind, quality), rs in groups.items():
        rows = "    -      -"
        if "rows" in rs[0]:
            rows = f"{share('rows_right', 'rows')(rs):5.0%}  {share('cells_right', 'cells')(rs):5.1%}"
        print(
            f"{kind:18}{quality:16}{len(rs):3} {between(rs, average('words_right')):>22} {between(rs, share('numbers_right', 'numbers')):>22}"
            f"  {average('letters_right')(rs):6.1%} {average('words_found')(rs):6.1%} {rows}  {sum(x['confidence'] for x in rs) / len(rs):.2f}"
            f"  {sum(x['warned'] for x in rs)}/{len(rs)}  {sum(x['numbers_wrong'] for x in rs)} ({sum(x['wrong_unmarked'] for x in rs)})"
        )
    print("\nWhat the reader's confidence is worth")
    scans = [x for x in results if x["method"] == "ocr" and x["quality"] in QUALITIES]
    for low, high in ((0, 0.85), (0.85, 0.9), (0.9, 0.95), (0.95, 0.98), (0.98, 1.01)):
        for name, some in (
            ("English", [x for x in scans if "hindi" not in x["kind"]]),
            ("Hindi", [x for x in scans if "hindi" in x["kind"]]),
        ):
            inside = [x for x in some if low <= x["confidence"] < high]
            if inside:
                print(
                    f"  {name:8} confidence {low:.2f} to {min(high, 1):.2f}: {len(inside):3} pages, words right {average('words_right')(inside):.1%}, worst page {min(x['words_right'] for x in inside):.1%}"
                )


def main(folder: Path, kinds: list[str]) -> None:
    folder.mkdir(parents=True, exist_ok=True)
    pages = invented()
    pdf = as_pdf(pages, folder)
    import pypdfium2 as pdfium

    if len(pdfium.PdfDocument(pdf)) != len(pages):
        raise SystemExit("an invented page does not fit on one sheet")
    real = judgments()
    jobs = []
    for quality in QUALITIES:
        jobs += [
            {"kind": "judgment", "pdf": path, "page": n, "truth": text, "quality": quality, "seed": i}
            for i, (path, n, text) in enumerate(real)
        ]
        jobs += [
            {
                "kind": p["kind"],
                "pdf": pdf,
                "page": i,
                "truth": p["truth"],
                "rows": p.get("rows"),
                "quality": quality,
                "seed": 50 + i,
            }
            for i, p in enumerate(pages)
        ]
    for quality in ("upside down", "sideways", "typed stamp"):
        jobs += [
            {"kind": "judgment", "pdf": path, "page": n, "truth": text, "quality": quality, "seed": i}
            for i, (path, n, text) in enumerate(real[:5])
        ]
    wanted = lambda x: not kinds or any(k in x["kind"] for k in kinds)
    jobs = [j for j in jobs if wanted(j)]
    began = time.monotonic()
    results = [x for x in typed(pages, pdf) if wanted(x)]
    with ProcessPoolExecutor(4, initializer=few_threads) as pool:
        results += pool.map(read, jobs)
    (folder / ("unseen.json" if UNSEEN else "results.json")).write_text(json.dumps(results, indent=1))
    report(results)
    read_pages = [x["seconds"] for x in results if "seconds" in x]
    print(
        f"\n{len(read_pages)} scanned pages in {time.monotonic() - began:.0f} s; {np.median(read_pages):.1f} s for a middling page, four at a time"
    )


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve(), [k for k in sys.argv[2:] if k != "unseen"])
