"""Uploads invented files through the real gateway and storage, and waits for each."""
import os
import sys
import time
import urllib.error
import urllib.request
import uuid

from person import Person
from samples import FILES, add

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Upload Test Client"})
_, project = asha.call("POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Loom contract", "kind": "contract"})
docs = f"/api/core/v1/projects/{project['id']}/documents"
for name, (data, _) in FILES.items():
    last = add(asha, docs, name, data)
asha.call("POST", f"{docs}/{last}/uploaded")  # a second click

began, give_up = time.time(), time.time() + 240
while True:
    _, listed = asha.call("GET", docs)
    state = {d["name"]: d for d in listed["documents"]}
    if all(d["status"] in ("ready", "failed") for d in state.values()) or time.time() > give_up:
        break
    time.sleep(0.5)
for name, (_, want) in FILES.items():
    d = state[name]
    check(f"{name}: {d['status']}" + (f", {d['problem']}" if d["problem"] else ""), d["status"] == want, d)
print(f"        all settled in {time.time() - began:.0f}s; project {project['id']}")
base = f"/api/research/v1/projects/{project['id']}"
# Real local models must get these right. The fake ones in CI cannot answer.
must_answer = os.environ.get("MUST_ANSWER") == "1"
for text, words in (("How many days notice are needed to end the agreement?", ("sixty", "60")), ("Why did the bank return the cheque?", ("insufficient",))):
    code, started = asha.call("POST", base + "/questions", {"id": str(uuid.uuid4()), "text": text, "lookIn": "files", "confirmed": True})
    events = list(asha.stream(f"/api/research/v1/questions/{started['questionId']}/events"))
    shown, end = [d for e, d in events if e == "paragraph"], events[-1][1]
    check(f"a question about the files finishes: {end['status']}", end["status"] in ("answered", "nothing_found"), end)
    sources = [s for p in shown for s in p["sources"]]
    if must_answer:
        check("the answer is right", any(w in p["text"].lower() for p in shown for w in words), (end, shown))
    check("only this project's files are cited", all(s["kind"] == "file" and s["title"] in FILES for s in sources), sources)
    for p in shown:
        print(f"        {text}\n          {p['text'][:170]}\n          {p['sources'][0]['title']}, page {p['sources'][0]['page']}")
    for s in sources[:1]:
        where = f"{base}/file-passages/{s['passageId']}"
        code, opened = asha.call("GET", where)
        check("the cited file opens", code == 200 and any(x["id"] == s["passageId"] for x in opened["passages"]), (code, opened))
        check("a colleague cannot open it", bilal.call("GET", where)[0] == 404)
code, up = asha.call("POST", docs, {"name": "a.pdf", "bytes": 10})
try:
    urllib.request.urlopen(urllib.request.Request(up["uploadUrl"], b"x" * 5000, method="PUT"), timeout=30)
    check("a link accepts only the agreed size", False, "a larger file was stored")
except urllib.error.HTTPError as e:
    check("a link accepts only the agreed size", e.code == 403, e.code)
check("a colleague cannot list the files", bilal.call("GET", docs)[0] == 404)
print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
