"""Uses the Word add-in's key through the real gateway: what it opens, what it does
not, and when it ends. Word itself is not here; apps/word-addin tests that part."""

import json
import sys
import urllib.error
import urllib.request
import uuid

from checks import check, failures, wait
from person import BASE, Person
from samples import add, word

PLAYBOOK = "aaaaaaaa-0000-4000-8000-000000000003"
LINES = [
    "Invented supply agreement between Example Textiles and Sample Looms.",
    "1. The supplier's liability is limited to Rs. 5,000.",
    "2. Notices go to the addresses above.",
]


def panel(key, method, path, body=None):
    """As the panel asks: with its key and without a cookie."""
    request = urllib.request.Request(
        BASE + path,
        json.dumps(body).encode() if body else None,
        {"Authorization": f"Bearer {key}", "Content-Type": "application/json"},
        method=method,
    )
    try:
        with urllib.request.urlopen(request, timeout=60) as r:
            text = r.read().decode()
            return r.status, json.loads(text) if text else None
    except urllib.error.HTTPError as e:
        return e.code, None


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Add-in Test Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Add-in papers", "kind": "contract"}
)
docs = f"/api/core/v1/projects/{project['id']}/documents"
add(asha, docs, "supply.docx", word(LINES))
file = wait(
    "the file", lambda: next((d for d in asha.call("GET", docs)[1]["documents"] if d["status"] == "ready"), None)
)["id"]
review = str(uuid.uuid4())
path = f"/api/agents/v1/contracts/{review}"
asha.call(
    "POST",
    f"/api/agents/v1/projects/{project['id']}/contracts",
    {"id": review, "documentId": file, "playbookId": PLAYBOOK},
)
rules = wait("the review", lambda: (r := asha.call("GET", path)[1]) and not r["working"] and r or None, 420)["rules"]

check("nobody gets a key without signing in", Person().call("POST", "/api/core/v1/auth/addin")[0] == 401)
key, other = (p.call("POST", "/api/core/v1/auth/addin")[1]["key"] for p in (asha, bilal))
check(
    "the key opens the matters of its person",
    project["id"] in [p["id"] for p in panel(key, "GET", "/api/core/v1/projects")[1]["projects"]],
)
code, seen = panel(key, "GET", path + "/word")
check(
    "and the edits, each with its paragraph as it was reviewed",
    code == 200
    and seen["outcome"] == "found"
    and len(seen["edits"]) == sum(1 for r in rules if r.get("edit"))
    and all(
        e.get("problem") or e["paragraph"] in LINES and (not e["old"] or e["old"] in e["paragraph"])
        for e in seen["edits"]
    ),
    seen,
)
check(
    "a colleague's key does not",
    panel(other, "GET", path + "/word")[0] == 404 and panel(other, "POST", path + "/word")[0] == 404,
)
beyond = [
    ("GET", "/api/core/v1/people"),
    ("GET", docs),
    ("GET", path),
    ("POST", "/api/core/v1/clients"),
    ("GET", f"/api/research/v1/projects/{project['id']}/threads"),
    ("GET", "/api/core/v1/projects/../people"),
    ("GET", "/api/core//v1/people"),
]
check(
    "it opens nothing beyond the panel",
    all(panel(key, m, p, {"name": "x"} if m == "POST" else None)[0] in (401, 404) for m, p in beyond),
    [(p, panel(key, m, p)[0]) for m, p in beyond],
)
check("putting edits into Word is written down first", panel(key, "POST", path + "/word")[0] == 204)
log = [e["what"] for e in asha.call("GET", f"/api/core/v1/projects/{project['id']}/log")[1]["entries"]]
check("and the matter's log says so", "Put edits of a contract review into Word" in log, log[:4])
second = asha.call("POST", "/api/core/v1/auth/addin")[1]["key"]
check(
    "signing out in the panel ends that key only",
    panel(second, "POST", "/api/core/v1/auth/addin/end")[0] == 204
    and panel(second, "GET", "/api/core/v1/projects")[0] == 401
    and panel(key, "GET", "/api/core/v1/projects")[0] == 200,
)
asha.call("POST", "/api/core/v1/auth/logout")
check("signing out in the browser ends every key", panel(key, "GET", "/api/core/v1/projects")[0] == 401)
sys.exit(bool(failures))
