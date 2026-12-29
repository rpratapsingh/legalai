"""Adds every kind of file through the real gateway, storage and readers.

A workbook, a deck, a photo of a page, an e-mail with an attachment, and a zip of
folders with a zip inside, all invented. Each must be read for what it really is,
and the parts of a zip or an e-mail must join the matter as files of their own.
"""

import io
import json
import sys
import time
import urllib.request
import zipfile
from email.message import EmailMessage

from openpyxl import Workbook
from PIL import Image, ImageDraw, ImageFont
from pptx import Presentation

from person import Person
from samples import TYPED, add, typed_pdf, word

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


def workbook():
    book = Workbook()
    sheet = book.active
    sheet.title = "Payments"
    sheet.append(["Date", "For", "Amount"])
    sheet.append(["19 February 2024", "Zanthorpe loom advance", 432000])
    book.create_sheet("Notes").append(["Invented ledger for a made-up matter"])
    out = io.BytesIO()
    book.save(out)
    return out.getvalue()


def deck():
    show = Presentation()
    slide = show.slides.add_slide(show.slide_layouts[1])
    slide.shapes.title.text = "Invented case plan"
    slide.placeholders[1].text = "The Quillmere looms came late"
    out = io.BytesIO()
    show.save(out)
    return out.getvalue()


def photo():
    page = Image.new("L", (1400, 700), 250)
    draw, font = ImageDraw.Draw(page), ImageFont.load_default(size=44)
    for n, line in enumerate(["Invented delivery challan", "Forty pump sets received at Kelwada", "on 29 July 2024"]):
        draw.text((80, 120 + n * 90), line, fill=20, font=font)
    out = io.BytesIO()
    page.save(out, "PNG")
    return out.getvalue()


def mail():
    m = EmailMessage()
    m["From"], m["To"] = "Meera Example <meera@example.test>", "Invented Seller <seller@example.test>"
    m["Subject"], m["Date"] = "Flood certificate for the Brindlecourt foundry", "Mon, 2 Dec 2024 10:00:00 +0530"
    m.set_content("The foundry was shut by the flood from 28 August. The certificate is attached.")
    m.add_attachment(
        typed_pdf(["Invented flood certificate", "The Brindlecourt foundry was closed."]),
        maintype="application",
        subtype="pdf",
        filename="certificate.pdf",
    )
    return m.as_bytes()


def box():
    inner = io.BytesIO()
    with zipfile.ZipFile(inner, "w") as z:
        z.writestr(
            "receipt.pdf", typed_pdf(["Invented goods receipt for lot B of the pump sets, received at Kelwada."])
        )
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        z.writestr("Invented papers/02 Letters/claim.docx", word(["Invented claim letter about the late looms."]))
        z.writestr("Invented papers/01 Contract/agreement.pdf", typed_pdf(TYPED))
        z.writestr("Invented papers/03 Deliveries/more.zip", inner.getvalue())
        z.writestr("__MACOSX/Invented papers/._claim.docx", b"junk")
        z.writestr("../escape.pdf", typed_pdf(["must not come out"]))
    return out.getvalue()


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Kinds Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Every kind", "kind": "litigation"}
)
docs = f"/api/core/v1/matters/{matter['id']}/files"
sent = {
    "ledger.xlsx": workbook(),
    "plan.pptx": deck(),
    "challan.png": photo(),
    "flood mail.eml": mail(),
    "papers.zip": box(),
}
ids = {name: add(asha, docs, name, data) for name, data in sent.items()}

# A file from a folder keeps the folders it came in.
old_notice = typed_pdf(["Invented old notice about the late delivery of the second lot of looms."])
code, up = asha.call("POST", docs, {"name": "notice.pdf", "bytes": len(old_notice), "path": "Inbox/Old"})
check("a file added with its folder is accepted", code == 201, (code, up))
check("a program is refused by its name", asha.call("POST", docs, {"name": "run.exe", "bytes": 5})[0] == 400)
urllib.request.urlopen(urllib.request.Request(up["uploadUrl"], old_notice, method="PUT"), timeout=30).close()
asha.call("POST", f"{docs}/{up['id']}/uploaded")

began, give_up = time.time(), time.time() + 300
while True:
    _, listed = asha.call("GET", docs)
    files = listed["files"]
    busy = [f for f in files if f["status"] not in ("ready", "failed", "unpacked", "duplicate")]
    if (not busy and len(files) >= 10) or time.time() > give_up:
        break
    time.sleep(0.5)
by = {f["name"]: f for f in files}
print(f"        settled in {time.time() - began:.0f}s: " + ", ".join(f"{f['name']} {f['status']}" for f in files))

for name, kind, pages in (
    ("ledger.xlsx", "excel", 2),
    ("plan.pptx", "powerpoint", 1),
    ("challan.png", "image", 1),
    ("flood mail.eml", "email", 1),
):
    f = by.get(name, {})
    check(
        f"{name} is read as {kind}: {f.get('status')} {f.get('kind')}",
        f.get("status") == "ready" and f.get("kind") == kind and f.get("pages") == pages,
        f,
    )

z = by.get("papers.zip", {})
check(
    f"the zip is opened, not read: {z.get('status')}", z.get("status") == "unpacked" and z.get("kind") == "archive", z
)
for name, path in (
    ("claim.docx", "Invented papers/02 Letters"),
    ("agreement.pdf", "Invented papers/01 Contract"),
    ("more.zip", "Invented papers/03 Deliveries"),
):
    f = by.get(name, {})
    check(f"{name} came out of the zip into {path}", f.get("partOf") == z.get("id") and f.get("path") == path, f)
check("the zip in the zip is opened too", by.get("more.zip", {}).get("status") == "unpacked", by.get("more.zip"))
check(
    "its file is read",
    by.get("receipt.pdf", {}).get("status") == "ready"
    and by["receipt.pdf"].get("partOf") == by.get("more.zip", {}).get("id"),
    by.get("receipt.pdf"),
)
check("junk and climbing names stay out", not any(n in by for n in ("._claim.docx", "escape.pdf")), sorted(by))
att = by.get("certificate.pdf", {})
check(
    "the e-mail's attachment is a file of its own",
    att.get("status") == "ready" and att.get("partOf") == ids["flood mail.eml"],
    att,
)
check(
    "a file from a folder keeps its path",
    by.get("notice.pdf", {}).get("path") == "Inbox/Old" and by["notice.pdf"]["status"] == "ready",
    by.get("notice.pdf"),
)

for words, name in (
    ("Zanthorpe loom advance", "ledger.xlsx"),
    ("Quillmere looms", "plan.pptx"),
    ("Brindlecourt foundry", "flood mail.eml"),
    ("pump sets received", "challan.png"),
):
    code, hits = asha.call("POST", docs + "/search", {"query": words})
    names = {h["name"] for h in hits.get("hits", [])}
    check(f"searching inside files finds {name}", code == 200 and name in names, (code, names))

_, sheet = asha.call("POST", f"{docs}/{ids['ledger.xlsx']}/link")
check("a workbook opens as its sheets", sheet.get("kind") == "sheet", sheet)
with urllib.request.urlopen(sheet["url"], timeout=30) as r:
    pages = json.loads(r.read())["pages"]
check(
    "each sheet keeps its name and cells",
    [p.get("sheet") for p in pages] == ["Payments", "Notes"] and pages[0]["rows"][1][1] == "Zanthorpe loom advance",
    pages[:1],
)
_, pic = asha.call("POST", f"{docs}/{ids['challan.png']}/link")
check("a photo opens as the picture", pic.get("kind") == "image", pic)
_, saved = asha.call("POST", f"{docs}/{ids['ledger.xlsx']}/link?save=true")
with urllib.request.urlopen(saved["url"], timeout=30) as r:
    check("a download is the file as it came", r.read() == sent["ledger.xlsx"])

for name in ("claim.docx", "certificate.pdf"):
    check(
        f"a colleague not on the matter can't open {name}",
        bilal.call("POST", f"{docs}/{by[name]['id']}/link")[0] == 404,
    )
check("nor list the matter's files", bilal.call("GET", docs)[0] == 404)

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
