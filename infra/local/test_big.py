"""Puts an invented matter of 10,000 pages through the whole product.

Every file hides known facts on known pages, and a scripted model finds them by
their words. So a page, a cell or a finding that is lost, doubled or put in the
wrong place shows up. It says nothing about the quality of a real model.

    MODEL_PROFILE=big make dev      in one window
    make test-big                   in another (FILES=4 PAGES=10 for a quick try)
"""

import datetime
import os
import random
import sys
import time
import uuid
from concurrent.futures import ThreadPoolExecutor

from checks import check, crash, failures, wait
from person import Person
from samples import add, long_pdf

FILES, PAGES = int(os.environ.get("FILES", 100)), int(os.environ.get("PAGES", 100))
chance = random.Random(7)  # the same matter every time
NOUNS = "warehouse ledger godown invoice carton spindle bale receipt tarpaulin shutter weighbridge lorry".split()
VERBS = "kept counted moved stacked opened inspected repaired swept labelled covered".split()
rupees = lambda n: f"Rs. {str(n)[:-5] + ',' if n >= 100000 else ''}{str(n)[-5:-3]},{str(n)[-3:]}/-"
day = lambda d: f"{d.day} {d:%B %Y}"


def filler(file, page):
    lines = [f"Invented paper {file}, page {page}. Nothing here is real."]
    for n in range(14):
        a, b, v = chance.choice(NOUNS), chance.choice(NOUNS), chance.choice(VERBS)
        lines.append(f"On shift {page * 20 + n} the {a} beside the {b} was {v} by team {chance.randint(1, 900)}.")
    return lines


want, files = {}, {}
for f in range(1, FILES + 1):
    pages = [filler(f, p) for p in range(1, PAGES + 1)]
    spots = chance.sample(range(PAGES), min(PAGES, 6))
    rent, made = 11000 + 37 * f, datetime.date(2010, 1, 1) + datetime.timedelta(days=11 * f)
    put = lambda k, line: pages[spots[k]].insert(5, line)
    put(0, f"The monthly rent is {rupees(rent)} for the whole yard.")
    put(1, f"This lease was made and signed on {day(made)} by both sides.")
    if f % 2 == 0:
        put(2, f"Disputes about yard {f} go to arbitration before one person.")
    if f % 10 == 0:
        put(3, f"A penalty of {f} rupees a day falls due for late work in yard {f}.")
    if f % 20 == 0:
        put(4, f"The measurements are in Annexure {f} to these papers.")
    # Files 1 and 2 speak of loom 1, files 3 and 4 of loom 2, and so on. Every fifth pair disagrees.
    pair = (f + 1) // 2
    came = datetime.date(2015, 1, 1) + datetime.timedelta(days=pair + (3 if f % 2 == 0 and pair % 5 == 1 else 0))
    put(5, f"Loom number {pair} was delivered on {day(came)} to the yard.")
    name = f"yard {f:03}.pdf"
    want[name] = {
        "Rent": (f"INR {rent}", spots[0] + 1),
        "Made on": (made.isoformat(), spots[1] + 1),
        "Arbitration": ("Yes", spots[2] + 1) if f % 2 == 0 else None,
    }
    files[name] = pages
asha = Person().sign_in("asha")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Big Test Client"})
_, project = asha.call(
    "POST",
    "/api/core/v1/projects",
    {"clientId": client["id"], "name": f"Yards, {FILES * PAGES:,} pages", "kind": "due_diligence"},
)
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}"
took = lambda began: f"{time.time() - began:,.0f}s"
print(f"        {FILES} files of {PAGES} pages; matter {project['id']}", flush=True)


def get(path):
    """Nothing while a killed service is being replaced."""
    code, body = asha.call("GET", path)
    assert code == 200 or code >= 500, (code, body)
    return body if code == 200 else None


began = time.time()
with ThreadPoolExecutor(6) as many:
    list(many.map(lambda item: add(asha, docs, item[0], long_pdf(item[1])), files.items()))
print(f"        uploaded in {took(began)}", flush=True)
state = lambda: (b := get(docs)) and [d["status"] for d in b["documents"]] or None
wait("a third of the files", lambda: (s := state()) and s.count("ready") >= max(FILES // 3, 1) or None, 7200)
crash("ingest")
crash("docproc")
wait("every file", lambda: (s := state()) and all(x in ("ready", "failed") for x in s) or None, 14400)
read = time.time() - began
got = get(docs)["documents"]
check(
    "every file is read after two crashes",
    len(got) == FILES and all(d["status"] == "ready" and d["pages"] == PAGES and not d["warnings"] for d in got),
    [(d["name"], d["status"], d["pages"], d["problem"]) for d in got if d["status"] != "ready"][:5],
)
print(f"        read and indexed in {read:,.0f}s, {FILES * PAGES / read * 60:,.0f} pages a minute", flush=True)

table, path = str(uuid.uuid4()), None
columns = [
    {"title": "Rent", "question": "What is the monthly rent?", "kind": "amount"},
    {"title": "Made on", "question": "When was the lease made and signed?", "kind": "date"},
    {"title": "Arbitration", "question": "Do disputes go to arbitration?", "kind": "yes_no"},
]
began = time.time()
code, _ = asha.call("POST", base + "/tables", {"id": table, "title": "Yards", "columns": columns})
check("the table starts", code == 202, code)
path = f"/api/agents/v1/tables/{table}"
done = lambda t: sum(c["status"] not in ("queued", "reading") for c in t["cells"])
wait("a third of the cells", lambda: (t := get(path)) and done(t) >= len(t["cells"]) // 3 or None, 3600)
crash("agents")
t = wait("the table", lambda: (t := get(path)) and not t["working"] and t or None, 7200)
print(f"        {len(t['cells'])} cells, each a full reading, in {took(began)}", flush=True)
names, titles = {r["documentId"]: r["name"] for r in t["rows"]}, {c["id"]: c["title"] for c in t["columns"]}
bad = []
for c in t["cells"]:
    right = want[names[c["documentId"]]][titles[c["columnId"]]]
    if (c["status"], c["answer"]) != (("found", right[0]) if right else ("not_found", "")):
        bad.append((names[c["documentId"]], titles[c["columnId"]], c["status"], c["answer"], right))
check(
    "no cell is lost, doubled or wrong",
    len(t["cells"]) == FILES * 3 == len({(c["documentId"], c["columnId"]) for c in t["cells"]}) and not bad,
    (len(t["cells"]), bad[:5]),
)


def misplaced(c):
    right = want[names[c["documentId"]]][titles[c["columnId"]]]
    d = get(f"/api/agents/v1/cells/{c['id']}")
    if len(d["points"]) != 1 or d["points"][0]["page"] != right[1]:
        return names[c["documentId"]], titles[c["columnId"]], right, d["points"]
    p = d["points"][0]
    code, view = asha.call("GET", f"/api/research/v1/projects/{project['id']}/file-passages/{p['passageId']}")
    here = (
        code == 200
        and view["title"] == names[c["documentId"]]
        and any(x["id"] == p["passageId"] and p["quote"] in " ".join(x["text"].split()) for x in view["passages"])
    )
    return None if here else (names[c["documentId"]], p, code)


with ThreadPoolExecutor(6) as many:
    lost = [x for x in many.map(misplaced, [c for c in t["cells"] if c["status"] == "found"]) if x]
check("every answer opens at its own words on the right page", not lost, lost[:3])

began = time.time()
asha.call("POST", base + "/issues", {"id": str(uuid.uuid4())})
wait(
    "a third of the search",
    lambda: (b := get(base + "/issues")) and b["run"]["files"] and b["run"]["filesDone"] >= FILES // 3 or None,
    3600,
)
crash("agents")
b = wait(
    "the search for problems",
    lambda: (b := get(base + "/issues")) and b["run"]["status"] != "working" and b or None,
    7200,
)
print(f"        searched for problems in {took(began)}", flush=True)
kinds = [i["kind"] for i in b["issues"]]
pairs = sum((f + 1) // 2 % 5 == 1 for f in range(2, FILES + 1, 2))
expected = {"risk": FILES // 10, "missing_paper": FILES // 20, "contradiction": pairs}
check(
    "every planted problem is found once, and no other",
    b["run"]["status"] == "done"
    and not b["run"]["notRead"]
    and not b["run"]["leftOut"]
    and {k: kinds.count(k) for k in expected} == expected,
    (b["run"], {k: kinds.count(k) for k in expected}, expected),
)
check(
    "each contradiction joins two files",
    all(len({s["title"] for s in i["sources"]}) == 2 for i in b["issues"] if i["kind"] == "contradiction"),
)
began = time.time()
get(path)
opening = time.time() - began
check("the table opens quickly", opening < 1, f"{opening:.2f}s")
print(f"        the table opens in {opening * 1000:.0f} ms\n\n{len(failures)} failed; matter {project['id']}")
sys.exit(1 if failures else 0)
