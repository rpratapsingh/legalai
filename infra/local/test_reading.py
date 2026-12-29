"""Reads invented files through the real gateway and checks what reading drew from them.

Each file gets a title, a kind and a summary whose sentences quote it; each step
of the reading is kept with its time; figures on a scan are read twice; and the
text of a page can be opened beside it.
"""

import json
import sys
import time
import urllib.request

from person import Person
from samples import TYPED, add, scanned_pdf, typed_pdf

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


asha, bilal, admin = Person().sign_in("asha"), Person().sign_in("bilal"), Person().sign_in("admin")
# Titles and summaries are work legalAI does by itself, so the firm lets it for this flow.
admin.call("PUT", "/api/core/v1/automatic-work", {"on": True})
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Reading Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Explained", "kind": "litigation"}
)
docs = f"/api/core/v1/matters/{matter['id']}/files"
SCHEDULE = [
    "Invented schedule of spare parts for the pump sets, dated 12 December 2024.",
    "Mechanical seals 40 at Rs. 4,86,000 due 20 January 2025.",
    "Impellers 12 at Rs. 7,32,500 due 3 February 2025.",
    "Total Rs. 29,92,850.",
]
ids = {
    "agreement.pdf": add(asha, docs, "agreement.pdf", typed_pdf(TYPED)),
    "schedule scan.pdf": add(asha, docs, "schedule scan.pdf", scanned_pdf(SCHEDULE)),
}

give_up = time.time() + 300
while True:
    _, listed = asha.call("GET", docs)
    by = {f["name"]: f for f in listed["files"]}
    if all(by[n]["status"] in ("ready", "failed") for n in ids) or time.time() > give_up:
        break
    time.sleep(0.5)

for name, file_id in ids.items():
    f = by[name]
    check(f"{name} is ready", f["status"] == "ready", f)
    _, steps = asha.call("GET", f"{docs}/{file_id}/steps")
    reached = [s["step"] for s in steps.get("steps", [])]
    check(
        f"{name}: each step is kept with its time {reached}",
        reached[:3] == ["checking", "reading", "indexing"] and "ready" in reached and "described" in reached,
        steps,
    )
    check(f"{name} has a title and a kind: {f['title']!r} {f['docType']!r}", bool(f["title"]) and f["docType"] != "", f)
    for s in f["summarySources"]:
        code, opened = asha.call("GET", f"/api/core/v1/matters/{matter['id']}/passages/{s['passageId']}")
        check(
            f"{name}: the summary's source is a passage of this file",
            code == 200 and opened.get("fileId") == file_id,
            (code, opened),
        )

check("a typed file's figures are exact", by["agreement.pdf"]["figures"] == "checked", by["agreement.pdf"])
check(
    f"a scan's figures were read twice: {by['schedule scan.pdf']['figures']!r}",
    by["schedule scan.pdf"]["figures"] in ("checked", "partly"),
    by["schedule scan.pdf"],
)

_, feed = asha.call("GET", f"/api/core/v1/matters/{matter['id']}/reading")
check(
    "what happened lists the steps, newest first",
    feed.get("items") and feed["items"][0]["at"] >= feed["items"][-1]["at"] and feed["reading"] == 0,
    feed,
)

_, link = asha.call("POST", f"{docs}/{ids['schedule scan.pdf']}/link?text=true")
with urllib.request.urlopen(link["url"], timeout=30) as r:
    pages = json.loads(r.read())["pages"]
check(
    "the text of a scanned page opens beside it",
    link["kind"] == "text" and "spare parts" in pages[0]["text"] and pages[0]["method"] == "ocr",
    (link["kind"], pages[:1]),
)

code, _ = asha.call(
    "PUT", f"{docs}/{ids['agreement.pdf']}/about", {"title": "Supply agreement (invented)", "docType": "contract"}
)
_, listed = asha.call("GET", docs)
mine = next(f for f in listed["files"] if f["id"] == ids["agreement.pdf"])
check(
    "a lawyer can put the title and kind right",
    code == 204 and mine["title"] == "Supply agreement (invented)" and mine["docType"] == "contract",
    (code, mine),
)
check("and the file keeps its own name", mine["name"] == "agreement.pdf", mine)

check(
    "a colleague not on the matter can't see its reading",
    bilal.call("GET", f"/api/core/v1/matters/{matter['id']}/reading")[0] == 404,
)
check("nor change a file", bilal.call("PUT", f"{docs}/{ids['agreement.pdf']}/about", {"title": "x"})[0] == 404)

admin.call("PUT", "/api/core/v1/automatic-work", {"on": False})
print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
