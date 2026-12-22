"""Fills a review table through the real gateway, and kills the service on the way.

With the small local model this proves behaviour, not that an answer is right.
"""

import io
import sys
import urllib.error
import urllib.request
import uuid
import zipfile

from docx import Document

from checks import back, check, crash, failures, wait
from person import BASE, Person
from samples import LETTER, SCAN, TYPED, add, scanned_pdf, typed_pdf, word

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Table Test Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Loom papers", "kind": "contract"}
)
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}/tables"
add(asha, docs, "notice scan.pdf", scanned_pdf(SCAN))
add(asha, docs, "letter.docx", word(LETTER))
add(asha, docs, "agreement.pdf", typed_pdf(TYPED))
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)

code, offered = asha.call("GET", "/api/agents/v1/table-suggestions")
check(
    "questions are suggested for this kind of matter",
    code == 200 and len(offered["byKind"]["contract"]) > 3,
    (code, offered),
)
DATE = {"title": "Date", "question": "What is the date of this document?", "kind": "date"}
NOTICE = {"title": "Notice", "question": "Does the document mention a notice?", "kind": "yes_no"}
table = str(uuid.uuid4())
new, path = {"id": table, "title": "Papers", "columns": [DATE, NOTICE]}, f"/api/agents/v1/tables/{table}"
check("a colleague cannot make a table here", bilal.call("POST", base, new)[0] == 404)
check("a table starts", asha.call("POST", base, new)[0] == 202)
check("sending it twice starts it once", asha.call("POST", base, new)[0] == 202)
OVER = ("found", "not_found", "check", "failed", "stopped")


def look():
    """The table, or nothing while a killed service is being replaced."""
    code, t = asha.call("GET", path)
    assert code == 200 or code >= 500, (code, t)
    return t if code == 200 else None


def filled():
    return wait("the table", lambda: (t := look()) and not t["working"] and t or None, 420)


wait("the first reading", lambda: (t := look()) and any(c["status"] != "queued" for c in t["cells"]) or None)
crash("agents")
t = filled()
back(asha, "/api/agents/v1/waiting")  # one killed copy may still be starting
check(
    "it fills up after a crash in the middle",
    len(t["cells"]) == 6 and all(c["status"] in OVER[:3] for c in t["cells"]),
    t["cells"],
)
names = {r["documentId"]: r["name"] for r in t["rows"]}
for c in t["cells"]:
    print(f"        {names[c['documentId']]}: {c['status']} {c['answer']!r}")
squash = lambda s: " ".join(s.lower().split())
bad = []
for c in t["cells"]:
    _, d = asha.call("GET", f"/api/agents/v1/cells/{c['id']}")
    if c["status"] == "found" and not d["points"]:
        bad.append(c)
    for p in d["points"]:
        code, view = asha.call("GET", f"/api/research/v1/projects/{project['id']}/file-passages/{p['passageId']}")
        words = [w for w in squash(p["quote"]).split() if w.isalnum()]
        if (
            code != 200
            or view["title"] != names[c["documentId"]]
            or not any(
                x["id"] == p["passageId"] and all(w in squash(x["text"]) for w in words) for x in view["passages"]
            )
        ):
            bad.append(p)
check("every answer opens at its words in the right file", not bad, bad)

one = t["cells"][0]["id"]
check(
    "a colleague sees no table and no cell",
    bilal.call("GET", path)[0] == 404
    and bilal.call("GET", f"/api/agents/v1/cells/{one}")[0] == 404
    and bilal.call("GET", base)[0] == 404,
)
check(
    "a colleague cannot correct a cell",
    bilal.call("PUT", f"/api/agents/v1/cells/{one}", {"action": "corrected", "text": "x"})[0] == 404,
)
check(
    "a lawyer corrects a cell",
    asha.call("PUT", f"/api/agents/v1/cells/{one}", {"action": "corrected", "text": "Not dated"})[0] == 204,
)
after = next(c for c in look()["cells"] if c["id"] == one)
check(
    "what was found is kept beside the correction",
    after["edited"] == "Not dated" and after["answer"] == t["cells"][0]["answer"] and after["confirmed"],
    after,
)
decided = [
    e["what"] for e in asha.call("GET", f"/api/core/v1/projects/{project['id']}/log?kind=decisions")[1]["entries"]
]
check(
    "the correction is in the activity log, without its words",
    decided[:1] == ["Corrected a cell of a table"] and "Not dated" not in str(decided),
    decided,
)


def export(person, kind):
    request = urllib.request.Request(f"{BASE}{path}/export?as={kind}")
    try:
        with person.web.open(request, timeout=30) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, b""


code, raw = export(asha, "word")
text = [c.text for t_ in Document(io.BytesIO(raw)).tables for row in t_.rows for c in row.cells] if code == 200 else []
check(
    "a Word file holds the answers and the correction",
    code == 200 and "Not dated" in text and "Corrected by a lawyer" in text,
    (code, text[:12]),
)
code, raw = export(asha, "excel")
sheets = zipfile.ZipFile(io.BytesIO(raw)).read("xl/workbook.xml").decode() if code == 200 else ""
check(
    "an Excel file holds the table and its sources",
    code == 200 and 'name="Table"' in sheets and 'name="Sources"' in sheets,
    (code, sheets[:200]),
)
check("a colleague cannot export it", export(bilal, "excel")[0] == 404)

WHO = {"title": "From", "question": "Who wrote this document?", "kind": "text"}
check(
    "a question can be added", asha.call("POST", path + "/fills", {"id": str(uuid.uuid4()), "columns": [WHO]})[0] == 202
)
grown = filled()
check(
    "only the new cells are read",
    len(grown["cells"]) == 9 and next(c for c in grown["cells"] if c["id"] == one)["edited"] == "Not dated",
    len(grown["cells"]),
)
asha.call(
    "POST",
    path + "/fills",
    {"id": str(uuid.uuid4()), "columns": [{**WHO, "title": "To", "question": "To whom was this document sent?"}]},
)
check("it can be stopped", asha.call("POST", path + "/stop")[0] == 202)
stopped = filled()
check(
    "nothing is left half done",
    len(stopped["cells"]) == 12 and all(c["status"] in OVER for c in stopped["cells"]),
    [c["status"] for c in stopped["cells"]],
)
print(f"\n{len(failures)} failed; project {project['id']}")
sys.exit(1 if failures else 0)
