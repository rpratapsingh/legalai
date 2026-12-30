"""A document written from a thread, through the real gateway: whose it is, how it is
changed, and what the Word files hold.

With MUST_PROPOSE=1 the model is the played one, so what it writes is known.
"""

import io
import os
import sys
import uuid
import zipfile

from checks import check, failures, wait
from person import BASE, Person
from samples import add, typed_pdf

new = lambda: str(uuid.uuid4())
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
played = bool(os.environ.get("MUST_PROPOSE"))
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Document Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Loom letter", "kind": "litigation"}
)
core, base = f"/api/core/v1/matters/{matter['id']}", f"/api/agents/v1/matters/{matter['id']}"
add(
    asha,
    core + "/files",
    "warranty.pdf",
    typed_pdf(["Invented paper.", "The warranty for the loom runs for eighteen months from the day of delivery."]),
)
wait("the file", lambda: all(f["status"] == "ready" for f in asha.call("GET", core + "/files")[1]["files"]) or None)
bilal_id = bilal.call("GET", "/api/core/v1/me")[1]["id"]
code, body = asha.call("PUT", f"{core}/members/{bilal_id}", {"role": "editor"})
check("a colleague joins the matter", code in (200, 204), (code, body))

ask = {
    "id": new(),
    "text": "Write a letter to the seller about the loom's warranty as a Word file",
    "confirmed": True,
    "kind": "document",
}
code, made = asha.call("POST", base + "/tasks", ask)
check("the work starts", code == 202, (code, made))
status = list(asha.stream(f"/api/agents/v1/tasks/{made['taskId']}/events"))[-1][1]["status"]
events = asha.call("GET", f"{base}/threads/{made['threadId']}/tasks")[1]["tasks"][-1]["events"]
ids = [e["writtenDocument"]["id"] for e in events if e["kind"] == "written_document"]
if not ids and not played:
    print("the small model wrote no document this time:", status)
    sys.exit(bool(failures))
check("it wrote one document", status == "answered" and len(ids) == 1, (status, [e["kind"] for e in events]))
path = f"/api/agents/v1/written-documents/{ids[0]}"
look = lambda who=asha, query="": who.call("GET", path + query)
_, d = look()
text = lambda b: "".join(r["text"] for r in b["runs"])
for b in d["blocks"]:
    print(f"        {b['state']}: {text(b)[:100]!r}")
check("it is for its author only", not d["summary"]["added"] and d["summary"]["mine"], d["summary"])
check("a sourced paragraph has a source", all(b["sources"] for b in d["blocks"] if b["state"] == "sourced"))
check("the thread does not repeat its words", not any(e["kind"] == "paragraph" for e in events))

listed = lambda who: [x["id"] for x in who.call("GET", base + "/written-documents")[1].get("documents", [])]
hidden = lambda who: [
    look(who)[0],
    who.call("GET", path + "/versions")[0],
    who.call("GET", path + "/export")[0],
    who.call("POST", path + "/add")[0],
    who.call("PUT", path + "/ready", {"ready": True, "version": 1})[0],
    who.call("POST", path + "/versions", {"id": new(), "basedOn": 1, "title": "Mine", "blocks": []})[0],
]
check("a colleague on the matter finds nothing", hidden(bilal) == [404] * 6 and not listed(bilal), hidden(bilal))
check("nor does an admin", hidden(admin) == [404] * 6, hidden(admin))
calls = lambda who: [
    c["work"] for c in who.call("GET", f"/api/research/v1/matters/{matter['id']}/model-calls")[1].get("calls", [])
]
check("nor is its writing in their AI record", not [w for w in calls(bilal) if w.endswith("/written")], calls(bilal))

if d["summary"]["open"]:
    code, _ = asha.call("PUT", path + "/ready", {"ready": True, "version": 1})
    check("what is open blocks ready", code == 400, code)


def as_word(query):
    with zipfile.ZipFile(io.BytesIO(asha.web.open(BASE + path + "/export" + query).read())) as z:
        return "".join(z.read(n).decode() for n in z.namelist() if n.endswith(".xml"))


clean, working = as_word("?sources=false"), as_word("?sources=true")
check("a file that is not ready says so", "Draft, not ready." in clean and "Draft, not ready." in working)
if played:
    check("the working copy shows marks and sources", "[Check this]" in working and "warranty.pdf" in working)
check("the download shows neither", "[Check this]" not in clean and "warranty.pdf" not in clean)


def edit(b, **more):
    return {k: b[k] for k in ("id", "kind", "level", "runs")} | more


kept = next((b for b in d["blocks"] if b["state"] == "sourced"), None)
blocks = [
    edit(b, runs=[{"text": "This letter is sent to you by post.", "bold": True}])
    if "[[" in text(b)
    else edit(b, confirmed=b["state"] == "check")
    for b in d["blocks"]
]
blocks += [{"kind": "numbered", "level": 1, "runs": [{"text": "Repair the loom."}]}]
save = {"id": new(), "basedOn": 1, "title": "Warranty letter", "blocks": blocks}
check("a save counts once", [asha.call("POST", path + "/versions", save)[0] for _ in range(2)] == [204, 204])
_, d2 = look()
check("it is version 2 and nothing is open", (d2["latest"], d2["summary"]["open"]) == (2, 0), d2["summary"])
if kept:
    now = next(b for b in d2["blocks"] if b["id"] == kept["id"])
    check("words left alone keep their source", now["sources"] == kept["sources"], now)
check("the lawyer's words have none", d2["blocks"][-1]["state"] == "lawyer" and not d2["blocks"][-1]["sources"])
check("a save on an old version is refused", asha.call("POST", path + "/versions", save | {"id": new()})[0] == 409)
check("it can be ready", asha.call("PUT", path + "/ready", {"ready": True, "version": 2})[0] == 204)
clean = as_word("?sources=false")
check("then the file no longer warns", "not ready" not in clean and "Repair the loom." in clean)

back = {"id": new(), "basedOn": 2, "bringBack": 1}
check("the first version is brought back", asha.call("POST", path + "/versions", back)[0] == 204)
_, d3 = look()
check(
    "as a new version, not ready, with the old one kept",
    (d3["latest"], d3["summary"]["ready"], d3["blocks"]) == (3, False, d["blocks"])
    and look(query="?version=2")[1]["blocks"] == d2["blocks"],
    d3["summary"],
)

check("it is added once", [asha.call("POST", path + "/add")[0] for _ in range(2)] == [204, 204])
check(
    "now the colleague has it", look(bilal)[0] == 200 and listed(bilal) == ids and not look(bilal)[1]["summary"]["mine"]
)
check("an admin still does not", look(admin)[0] == 404)
_, log = asha.call("GET", core + "/activity?kind=decisions")
check(
    "the log tells it without a word of the letter",
    "document" in str(log["entries"][0]["what"])
    and "Warranty letter" not in str(log)
    and "loom" not in str(log).lower().replace("loom letter", ""),
    log["entries"][:3],
)
sys.exit(bool(failures))
