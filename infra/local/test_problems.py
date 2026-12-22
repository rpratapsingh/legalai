"""Looks for problems in a matter through the real gateway, with a crash on the way.

With the small local model this proves behaviour, not that it finds what matters.
"""

import sys
import uuid

from checks import back, check, crash, failures, wait
from person import Person
from samples import LETTER, SCAN, TYPED, add, scanned_pdf, typed_pdf, word

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Problems Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Loom quarrel", "kind": "litigation"}
)
docs, path = f"/api/core/v1/matters/{matter['id']}/files", f"/api/agents/v1/matters/{matter['id']}/problems"


def look():
    code, body = asha.call("GET", path)
    assert code == 200 or code >= 500, (code, body)
    return body if code == 200 else None


def start():
    run = {"id": str(uuid.uuid4())}
    return asha.call("POST", path, run)[0], run


def over():
    return wait("the search", lambda: (b := look()) and b["run"]["status"] != "working" and b or None, 420)


start()
check("an empty matter says why nothing happens", "no files" in over()["run"]["problem"])
add(asha, docs, "notice scan.pdf", scanned_pdf(SCAN))
add(asha, docs, "letter.docx", word(LETTER))
add(asha, docs, "agreement.pdf", typed_pdf(TYPED))
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["files"]) or None)
check("a colleague cannot look for problems here", bilal.call("POST", path, {"id": str(uuid.uuid4())})[0] == 404)
code, run = start()
check("a search starts, and sending it twice starts it once", code == 202 and asha.call("POST", path, run)[0] == 202)
wait("the first file", lambda: (b := look()) and b["run"]["files"] == 3 or None)
crash("agents")
found = over()
back(asha, "/api/agents/v1/waiting")  # one killed copy may still be starting
check(
    "it finishes after a crash in the middle",
    found["run"]["status"] == "done" and found["run"]["filesDone"] == 3 and not found["run"]["notRead"],
    found["run"],
)
squash = lambda s: "".join(c for c in s.lower() if c.isalnum())
bad = []
for i in found["problems"]:
    print(f"        {i['kind']}, {i['serious']}: {i['title'][:110]}")
    if len(i["sources"]) < (2 if i["kind"] == "contradiction" else 1):
        bad.append(i)
    for s in i["sources"]:
        code, view = asha.call("GET", f"/api/research/v1/matters/{matter['id']}/file-passages/{s['passageId']}")
        if (
            code != 200
            or view["title"] != s["title"]
            or not any(p["id"] == s["passageId"] and squash(s["quote"]) in squash(p["text"]) for p in view["passages"])
        ):
            bad.append(s)
check("every finding opens at its exact words", not bad, bad)
check("everything waits for a lawyer", all(i["review"] == "open" for i in found["problems"]))
check("a colleague sees none of it", bilal.call("GET", path)[0] == 404)
if found["problems"]:
    one = found["problems"][0]["id"]
    check(
        "a colleague cannot decide",
        bilal.call("PUT", f"/api/agents/v1/problems/{one}/review", {"review": "accepted"})[0] == 404,
    )
    check(
        "a lawyer dismisses one",
        asha.call("PUT", f"/api/agents/v1/problems/{one}/review", {"review": "dismissed"})[0] == 204,
    )
    check(
        "the dismissal is in the activity log",
        [
            e["what"]
            for e in asha.call("GET", f"/api/core/v1/matters/{matter['id']}/activity?kind=decisions")[1]["entries"]
        ][:1]
        == ["Dismissed a problem the AI found"],
    )
    start()
    again = over()
    check(
        "looking again keeps the decision",
        next(i for i in again["problems"] if i["id"] == one)["review"] == "dismissed",
    )
print(f"\n{len(failures)} failed; matter {matter['id']}")
sys.exit(1 if failures else 0)
