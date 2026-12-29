"""An answer with sums, a table and how it came about, through the real gateway.

The test model asks for both. A small real model may not, so what it must do is
checked only where it did: our code does each sum, and each cell has a source.
"""

import os
import re
import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Answer Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Two invoices", "kind": "litigation"}
)
files = f"/api/core/v1/matters/{matter['id']}/files"
base = f"/api/research/v1/matters/{matter['id']}"
add(
    asha,
    files,
    "pump invoice.pdf",
    typed_pdf(["Invented invoice.", "Amount due for the pump set Rs. 2,00,000 in all."]),
)
add(
    asha,
    files,
    "fitting invoice.pdf",
    typed_pdf(["Invented invoice.", "Amount due for the fitting Rs. 3,50,000 in all."]),
)
wait("the files", lambda: all(f["status"] == "ready" for f in asha.call("GET", files)[1]["files"]) or None)

_, started = asha.call(
    "POST",
    base + "/questions",
    {
        "id": str(uuid.uuid4()),
        "text": "Add up the amounts due on the two invoices in our case, and show them in a table.",
        "confirmed": True,
        "lookIn": "files",
    },
)
events = list(asha.stream(f"/api/research/v1/questions/{started['questionId']}/events"))
streamed = [d for e, d in events if e == "paragraph"]
code, thread = asha.call("GET", f"/api/research/v1/threads/{started['threadId']}")
question = thread["questions"][0]
saved = question["paragraphs"]
check("the answer finishes", question["status"] in ("answered", "nothing_found"), question["status"])
check("what was streamed is what was saved", streamed == saved, (streamed, saved))
check("it says what was read", {s["kind"] for s in question["sourcesRead"]} == {"file"}, question["sourcesRead"])
check("it says where it looked", question["lookIn"] == "files", question["lookIn"])
check(
    "confidence comes with an answer, and only then",
    bool(saved) == ("confidence" in question),
    question.get("confidence"),
)
check(
    "every point left out has a reason",
    sum(r["points"] for r in question["removedWhy"]) == question["removed"],
    question["removedWhy"],
)
check("at most three questions to go on with", len(question["askNext"]) <= 3, question["askNext"])


def paise(text):
    return round(float(re.sub(r"[^\d.]", "", re.sub(r"(?i)rs\.?", "", text))) * 100)


sums = [p for p in saved if "calculation" in p]
tables = [p for p in saved if "table" in p]
if os.environ.get("MUST_PROPOSE"):
    check("the sum and the table are there", len(sums) == 1 and len(tables) == 1, saved)
    check("the conclusion has its heading", saved[0].get("section") == "conclusion", saved[0])
for p in sums:
    c = p["calculation"]
    check("each figure has a source", all(1 <= f["source"] <= len(p["sources"]) for f in c["figures"]), c)
    if all("Rs." in f["written"] for f in c["figures"]) and "+" in c["working"]:
        check("the sum is right", paise(c["result"]) == sum(paise(f["written"]) for f in c["figures"]), c)
for p in tables:
    cells = [c for row in p["table"]["rows"] for c in row if c["text"]]
    check("each cell has a source", all(1 <= c["source"] <= len(p["sources"]) for c in cells), p["table"])
    if total := p["table"].get("total"):
        column = [paise(row[total["column"] - 1]["text"]) for row in p["table"]["rows"]]
        check("the total is right", paise(total["result"]) == sum(column), p["table"])
check(
    "a colleague sees none of it",
    bilal.call("GET", f"/api/research/v1/threads/{started['threadId']}")[0] == 404,
)
finish()
