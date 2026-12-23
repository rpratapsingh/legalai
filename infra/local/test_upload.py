"""Uploads invented files through the real gateway and storage, and waits for each."""

import io
import os
import sys
import time
import urllib.error
import urllib.request
import uuid
import zipfile

from person import Person
from samples import FILES, LETTER, LOCKED, PASSWORD, add, word

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Upload Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Loom contract", "kind": "contract"}
)
docs = f"/api/core/v1/matters/{matter['id']}/files"
# EICAR is a harmless text that every scanner reports, made for tests like this.
# It is put together here, so that no scanner reports this repository.
EICAR = (r"X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-" + "STANDARD-ANTIVIRUS-TEST-FILE!$H+H*").encode()
MALWARE = {}
if os.environ.get("SCANNING") == "on":
    inside = io.BytesIO(word(LETTER))
    with zipfile.ZipFile(inside, "a") as z:
        z.writestr("word/embeddings/oleObject1.bin", EICAR)
    MALWARE = {"malware.pdf": EICAR, "malware inside.docx": inside.getvalue()}
else:
    print("        scanning is off here, so malware is not tested (SCANNING=on tests it)")
for name, (data, _) in FILES.items():
    last = add(asha, docs, name, data)
asha.call("POST", f"{docs}/{last}/uploaded")  # a second click
locked = add(asha, docs, "locked.pdf", LOCKED)
stopped = {name: add(asha, docs, name, data) for name, data in MALWARE.items()}

began, give_up = time.time(), time.time() + 240
while True:
    _, listed = asha.call("GET", docs)
    state = {d["name"]: d for d in listed["files"]}
    if all(d["status"] in ("ready", "failed") for d in state.values()) or time.time() > give_up:
        break
    time.sleep(0.5)
    if state["locked.pdf"]["status"] == "needs_password":  # the other files are still being read
        code, said = asha.call("POST", f"{docs}/{locked}/unlock", {"password": "not it"})
        check("a wrong password is refused", code == 422 and '"triesLeft":4' in said, (code, said))
        check(
            "a colleague cannot try a password",
            bilal.call("POST", f"{docs}/{locked}/unlock", {"password": PASSWORD})[0] == 404,
        )
        code, said = asha.call("POST", f"{docs}/{locked}/unlock", {"password": PASSWORD})
        check("the right password opens the file", code == 202, (code, said))
check(
    f"the unlocked file: {state['locked.pdf']['status']}", state["locked.pdf"]["status"] == "ready", state["locked.pdf"]
)
for name, (_, want) in FILES.items():
    d = state[name]
    check(f"{name}: {d['status']}" + (f", {d['problem']}" if d["problem"] else ""), d["status"] == want, d)
for name, document in stopped.items():
    d = state[name]
    check(
        f"{name} is stopped: {d['problem']}", d["status"] == "failed" and "contains malware" in (d["problem"] or ""), d
    )
    check(f"{name} cannot be opened", asha.call("POST", f"{docs}/{document}/link")[0] == 404)
print(f"        all settled in {time.time() - began:.0f}s; matter {matter['id']}")
base = f"/api/research/v1/matters/{matter['id']}"
# Real local models must get these right. The fake ones in CI cannot answer.
must_answer = os.environ.get("MUST_ANSWER") == "1"
for text, words in (
    ("How many days notice are needed to end the agreement?", ("sixty", "60")),
    ("Why did the bank return the cheque?", ("insufficient",)),
):
    code, started = asha.call(
        "POST", base + "/questions", {"id": str(uuid.uuid4()), "text": text, "lookIn": "files", "confirmed": True}
    )
    events = list(asha.stream(f"/api/research/v1/questions/{started['questionId']}/events"))
    shown, end = [d for e, d in events if e == "paragraph"], events[-1][1]
    check(f"a question about the files finishes: {end['status']}", end["status"] in ("answered", "nothing_found"), end)
    sources = [s for p in shown for s in p["sources"]]
    if must_answer:
        check("the answer is right", any(w in p["text"].lower() for p in shown for w in words), (end, shown))
    check(
        "only this matter's files are cited",
        all(s["kind"] == "file" and s["title"] in FILES for s in sources),
        sources,
    )
    for p in shown:
        print(
            f"        {text}\n          {p['text'][:170]}\n          {p['sources'][0]['title']}, page {p['sources'][0]['page']}"
        )
    for s in sources[:1]:
        where = f"{base}/file-passages/{s['passageId']}"
        code, opened = asha.call("GET", where)
        check(
            "the cited file opens",
            code == 200 and any(x["id"] == s["passageId"] for x in opened["passages"]),
            (code, opened),
        )
        check("a colleague cannot open it", bilal.call("GET", where)[0] == 404)
_, link = asha.call("POST", f"{docs}/{locked}/link")
with urllib.request.urlopen(link["url"], timeout=30) as r:
    check(
        "the viewer's link gives the unlocked file",
        r.read(5) == b"%PDF-" and r.headers["Content-Disposition"] == "attachment",
        dict(r.headers),
    )
check("a colleague gets no link", bilal.call("POST", f"{docs}/{locked}/link")[0] == 404)
_, folder = asha.call("POST", f"/api/core/v1/matters/{matter['id']}/folders", {"name": "Leases"})
check(
    "a file moves into a folder",
    asha.call("POST", docs + "/move", {"fileIds": [locked], "folderId": folder["id"]})[0] == 204,
)
_, found = asha.call("POST", docs + "/search", {"query": "deposit of three months rent"})
check("words inside the unlocked file are found", any(h["fileId"] == locked for h in found["hits"]), found)
# The same bytes again are a copy, and are not read. In another matter they are.
original = state["agreement.pdf"]["id"]
copy = add(asha, docs, "agreement copy.pdf", FILES["agreement.pdf"][0])
_, other = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Loom contract 2", "kind": "contract"}
)
elsewhere = add(asha, f"/api/core/v1/matters/{other['id']}/files", "agreement.pdf", FILES["agreement.pdf"][0])


def settled(where, file, *ends):
    give_up = time.time() + 120
    while True:
        d = next(d for d in asha.call("GET", where)[1]["files"] if d["id"] == file)
        if d["status"] in ends or time.time() > give_up:
            return d
        time.sleep(0.5)


d = settled(docs, copy, "ready", "failed", "duplicate")
check(
    f"an upload of the same bytes is a copy: {d['status']}",
    d["status"] == "duplicate" and d.get("sameAs", {}).get("id") == original,
    d,
)
_, found = asha.call("POST", docs + "/search", {"query": "sixty days written notice"})
check("a copy's words are not searched", not any(h["fileId"] == copy for h in found["hits"]), found)
d = settled(f"/api/core/v1/matters/{other['id']}/files", elsewhere, "ready", "failed", "duplicate")
check(f"the same bytes in another matter are read: {d['status']}", d["status"] == "ready", d)
check("a colleague cannot read a copy anyway", bilal.call("POST", f"{docs}/{copy}/read")[0] == 404)
check("an editor can read a copy anyway", asha.call("POST", f"{docs}/{copy}/read")[0] == 202)
d = settled(docs, copy, "ready", "failed")
check(f"a copy read anyway: {d['status']}", d["status"] == "ready" and "sameAs" not in d, d)
code, up = asha.call("POST", docs, {"name": "a.pdf", "bytes": 10})
try:
    urllib.request.urlopen(urllib.request.Request(up["uploadUrl"], b"x" * 5000, method="PUT"), timeout=30)
    check("a link accepts only the agreed size", False, "a larger file was stored")
except urllib.error.HTTPError as e:
    check("a link accepts only the agreed size", e.code == 403, e.code)
check("a colleague cannot list the files", bilal.call("GET", docs)[0] == 404)
print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
