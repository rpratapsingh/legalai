"""Writes a draft through the real gateway, and kills the service on the way.

With the small local model this proves behaviour, not that a draft is good.
"""

import io
import sys
import uuid
import zipfile

from checks import back, check, crash, failures, wait
from person import BASE, Person
from samples import LETTER, TYPED, add, typed_pdf, word

NOTICE, PLAYBOOK = (f"aaaaaaaa-0000-4000-8000-00000000000{n}" for n in (1, 3))
new = lambda: str(uuid.uuid4())
asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Draft Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Rent papers", "kind": "contract"}
)
docs, base = f"/api/core/v1/matters/{matter['id']}/files", f"/api/agents/v1/matters/{matter['id']}/drafts"
add(asha, docs, "letter.docx", word(LETTER))
add(asha, docs, "agreement.pdf", typed_pdf(TYPED))
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["files"]) or None)

draft = new()
body, path = {"id": draft, "title": "Notice to the tenant", "templateId": NOTICE}, f"/api/agents/v1/drafts/{draft}"
check("a colleague cannot draft here", bilal.call("POST", base, body)[0] == 404)
check("a playbook is not a template", asha.call("POST", base, body | {"templateId": PLAYBOOK})[0] == 400)
check("wording nobody approved cannot be used", asha.call("POST", base, body | {"templateId": new()})[0] == 404)
check("the outline is made once", [asha.call("POST", base, body)[0] for _ in range(2)] == [204, 204])
_, d = asha.call("GET", path)
check(
    "it has the template's sections and nothing is written",
    len(d["sections"]) == 4 and not any(s["paragraphs"] for s in d["sections"]),
    d,
)
own = new()
outline = [{"id": s["id"], "heading": s["heading"], "ask": ""} for s in d["sections"]] + [
    {"id": own, "heading": "Background", "ask": "Say what the letter is about"}
]
check("the outline can grow", asha.call("PUT", path + "/outline", {"sections": outline})[0] == 204)
run = {"id": new()}
check("writing starts once", [asha.call("POST", path + "/write", run)[0] for _ in range(2)] == [202, 202])


def look():
    """The draft, or nothing while a killed service is being replaced."""
    code, d = asha.call("GET", path)
    assert code == 200 or code >= 500, (code, d)
    return d if code == 200 else None


def quiet():
    return wait("the draft", lambda: (d := look()) and not d["working"] and d or None, 420)


wait("the first section", lambda: (d := look()) and any(s["status"] != "queued" for s in d["sections"]) or None)
crash("agents")
d = quiet()
back(asha, "/api/agents/v1/waiting")  # one killed copy may still be starting
check(
    "it is written whole after a crash in the middle",
    [s["status"] for s in d["sections"]] == ["written"] * 5,
    [(s["status"], s["note"]) for s in d["sections"]],
)
paragraphs = [b for s in d["sections"] for b in s["paragraphs"]]
for b in paragraphs:
    print(f"        {b['kind']}: {b['text'][:110]!r}")
check(
    "each section was written once",
    all(s["version"] <= 1 for s in d["sections"]) and sum(len(s["paragraphs"]) for s in d["sections"][:4]) == 5,
    [(s["version"], len(s["paragraphs"])) for s in d["sections"]],
)
squash = lambda s: " ".join(s.lower().split())
bad = []
for b in paragraphs:
    if (
        b["kind"] == "sourced"
        and not b["sources"]
        or b["kind"] != "check"
        and "[[" in b["text"]
        or b["kind"] == "template"
        and b["sources"]
    ):
        bad.append(b)
    for s in b["sources"]:
        where = (
            f"/api/research/v1/matters/{matter['id']}/file-passages/{s['passageId']}"
            if s["kind"] == "file"
            else f"/api/research/v1/passages/{s['passageId']}"
        )
        code, p = asha.call("GET", where)
        if code != 200 or squash(s["quote"]) not in squash(" ".join(x["text"] for x in p["passages"])):
            bad.append((s, code))
check("every source opens and holds its quote", not bad, bad[:2])
check("a colleague cannot read it", bilal.call("GET", path)[0] == 404 and bilal.call("GET", base)[0] == 404)
check(
    "what is open blocks ready",
    d["open"] > 0 and asha.call("PUT", path + "/ready", {"ready": True})[0] == 400,
    d["open"],
)


def as_word(query=""):
    with zipfile.ZipFile(io.BytesIO(asha.web.open(BASE + path + "/export" + query).read())) as z:
        return z.read("word/document.xml").decode()


check("as Word it says that it is not ready", "Draft, not ready." in as_word() and "[Check this]" in as_word())
check("a colleague cannot take it out", bilal.call("GET", path + "/export")[0] == 404)
gaps = [b for b in paragraphs if "[[" in b["text"]]
if gaps:
    check(
        "a gap cannot be waved through",
        asha.call("PUT", f"/api/agents/v1/draft-paragraphs/{gaps[0]['id']}", {"action": "confirmed"})[0] == 400,
    )
for s in d["sections"]:
    if not s["paragraphs"]:
        asha.call(
            "POST", f"/api/agents/v1/draft-sections/{s['id']}/paragraphs", {"id": new(), "text": "Written by hand."}
        )
    for b in s["paragraphs"]:
        if b["kind"] == "check" and not b["confirmed"]:
            asha.call(
                "PUT",
                f"/api/agents/v1/draft-paragraphs/{b['id']}",
                {"action": "edited", "text": "Settled by a lawyer."} if "[[" in b["text"] else {"action": "confirmed"},
            )
check(
    "once all is settled it can be ready",
    asha.call("PUT", path + "/ready", {"ready": True})[0] == 204 and look()["ready"],
)
decided = [
    e["what"] for e in asha.call("GET", f"/api/core/v1/matters/{matter['id']}/activity?kind=decisions")[1]["entries"]
]
check(
    "the activity log tells how the draft was settled and made ready",
    decided[:1] == ["Marked a draft as ready"] and "Settled by a lawyer" not in str(decided),
    decided[:4],
)
check(
    "and the Word file no longer warns",
    "not ready" not in as_word("?sources=false") and "[Check this]" not in as_word(),
)
first = d["sections"][0]
check(
    "one section is written again",
    asha.call("POST", path + "/write", {"id": new(), "sections": [first["id"]]})[0] == 202,
)
d = quiet()
check(
    "which ends ready and keeps the old words",
    not d["ready"]
    and d["sections"][0]["version"] == 2
    and len(asha.call("GET", f"/api/agents/v1/draft-sections/{first['id']}/versions")[1]["versions"]) == 2,
    d["sections"][0],
)
check(
    "the old version can be used again",
    asha.call("PUT", f"/api/agents/v1/draft-sections/{first['id']}/versions", {"version": 1})[0] == 204
    and look()["sections"][0]["version"] == 1,
)
fixed = next(s for s in d["sections"] if s["heading"] == "Parties")
paragraph = new()
asha.call(
    "POST",
    f"/api/agents/v1/draft-sections/{fixed['id']}/paragraphs",
    {"id": paragraph, "text": "The letter is about payment of rent."},
)
check(
    "a source can be looked for",
    asha.call("POST", f"/api/agents/v1/draft-paragraphs/{paragraph}/source", {"id": new()})[0] == 202,
)
mine = next(b for s in quiet()["sections"] for b in s["paragraphs"] if b["id"] == paragraph)
check(
    "the words stay as they were",
    mine["text"] == "The letter is about payment of rent." and (mine["kind"] == "sourced") == bool(mine["sources"]),
    mine,
)
sys.exit(bool(failures))
