"""Settles what needs a lawyer's eye, through the real gateway.

A blurred scan has figures that read differently the second time. A lawyer
corrects one: search then finds the corrected words, not the old ones, and
taking the correction back brings the old ones back.
"""

import io
import sys

from checks import check, failures, wait
from person import Person
from PIL import Image, ImageDraw, ImageFilter, ImageFont
from samples import add, scanned_pdf


def blurred(lines, size, by):
    """The same page, scanned badly: small, soft and grey."""
    pages = io.BytesIO()
    page = Image.new("L", (1240, 1754), 235)
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=size)
    for n, line in enumerate(lines):
        draw.text((60, 120 + n * size * 1.9), line, fill=95, font=font)
    page.rotate(0.9, fillcolor=235).filter(ImageFilter.GaussianBlur(by)).save(pages, "PDF", resolution=150)
    return pages.getvalue()


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Review Test Client"})
_, matter = asha.call(
    "POST",
    "/api/core/v1/matters",
    {"clientId": client["id"], "name": "Hard to read", "kind": "litigation"},
)
base = f"/api/core/v1/matters/{matter['id']}"
PARTS = [
    "mechanical seals for the main pump",
    "bronze impellers for the second pump",
    "drive shafts with their couplings",
    "ball bearings for the motor housing",
    "rubber gaskets for the delivery line",
    "non return valves for the suction side",
]
LINES = ["Invented schedule of spare parts for the pump sets."] + [
    f"Item {n}: {part}, {n * 7 + 5} pieces at Rs. {n + 3},{n * 13 + 21:02},{n * 87 + 105} due {n + 8}.0{n}.2025"
    for n, part in enumerate(PARTS, 1)
]
for size, by in ((17, 1.2), (19, 1.6)):
    add(asha, f"{base}/files", f"schedule {size}.pdf", blurred(LINES, size, by))
add(asha, f"{base}/files", "clear.pdf", scanned_pdf(LINES[:3]))
wait(
    "the files",
    lambda: all(f["status"] in ("ready", "failed") for f in asha.call("GET", f"{base}/files")[1]["files"]) or None,
)


def readings():
    return asha.call("GET", f"{base}/readings")[1]


def figures(file_id):
    return next(f for f in asha.call("GET", f"{base}/files")[1]["files"] if f["id"] == file_id)["figures"]


listed = readings()
print(f"        {listed['open']} lines wait")
for r in listed["readings"][:6]:
    print(f"        {r['fileName']}: {r['readAs']!r} / {r['second']!r}")
check("a bad scan leaves lines for a lawyer", listed["open"] > 0, listed)
check(
    "a colleague outside the matter sees none",
    bilal.call("GET", f"{base}/readings")[0] == 404,
)
if listed["open"]:
    one = listed["readings"][0]
    path = f"{base}/readings/{one['id']}"
    check("nor decides", bilal.call("PUT", path, {"decision": "right"})[0] == 404)
    check(
        "the file says its figures are partly checked",
        figures(one["fileId"]) == "partly",
    )
    check(
        "a lawyer corrects a line",
        asha.call(
            "PUT",
            path,
            {
                "decision": "corrected",
                "corrected": "Item 1: zirconium washers 4747 pieces",
            },
        )[0]
        == 204,
    )
    kept = next(r for r in readings()["readings"] if r["id"] == one["id"])
    check(
        "the line had one place on its page",
        kept["decision"] == "corrected" and kept["used"],
        kept,
    )

    def found(words):
        code, body = asha.call("POST", f"{base}/files/search", {"query": words})
        assert code == 200, (code, body)
        return [h["text"] for h in body["hits"]]

    check(
        "search finds the corrected words",
        any("zirconium washers 4747" in t for t in found("zirconium washers")),
    )
    check("taking it back works", asha.call("PUT", path, {"decision": "open"})[0] == 204)
    again = found("spare parts")
    check(
        "and brings the first reading back",
        not any("zirconium" in t for t in again) and any(one["readAs"] in t for t in again),
        again,
    )
    mine = [r for r in readings()["readings"] if r["fileId"] == one["fileId"]]
    check(
        "every line of the file is said to be right",
        all(asha.call("PUT", f"{base}/readings/{r['id']}", {"decision": "right"})[0] == 204 for r in mine),
    )
    check("then its figures are checked", figures(one["fileId"]) == "checked")
    log = [e["what"] for e in asha.call("GET", f"{base}/activity?kind=decisions")[1]["entries"]]
    check(
        "the decisions are in the activity log",
        "Corrected a line read from a scan" in log,
        log,
    )
print(f"\n{len(failures)} failed; matter {matter['id']}")
sys.exit(1 if failures else 0)
