"""Puts up an ethical wall while a colleague's table is filling, and checks that everything stops."""

import uuid

from checks import check, finish, wait
from person import Person
from samples import TYPED, add, typed_pdf

CORE, AGENTS = "/api/core/v1", "/api/agents/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
ids = {p["email"].split("@")[0]: p["id"] for p in admin.call("GET", CORE + "/people")[1]["people"]}
name = f"Walled Mills {uuid.uuid4().hex[:8]}"
_, client = asha.call("POST", CORE + "/clients", {"name": name})
_, matter = asha.call("POST", CORE + "/matters", {"clientId": client["id"], "name": "Loom papers", "kind": "contract"})
at = f"{CORE}/matters/{matter['id']}"
docs = at + "/files"
for n in range(8):
    add(asha, docs, f"agreement {n}.pdf", typed_pdf([*TYPED, f"Copy number {n}."]))
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["files"]) or None)
check("the owner adds a colleague", asha.call("PUT", f"{at}/members/{ids['bilal']}", {"role": "editor"})[0] == 204)

table = str(uuid.uuid4())
path = f"{AGENTS}/tables/{table}"
columns = [
    {"title": f"Q{n}", "question": f"What does the document say about notice, point {n}?", "kind": "text"}
    for n in range(5)
]
code, body = bilal.call(
    "POST", f"{AGENTS}/matters/{matter['id']}/tables", {"id": table, "title": "Papers", "columns": columns}
)
check("the colleague starts a table", code == 202, (code, body))


def done(t):
    return sum(c["status"] not in ("queued", "reading", "stopped") for c in t["cells"])


wait("the first answer", lambda: done(asha.call("GET", path)[1]) or None)
code, found = admin.call("GET", f"{CORE}/wall-targets?name={name.split()[-1]}")
check(
    "an admin finds the client by name, and only names",
    code == 200 and [set(t) for t in found["targets"]] == [{"clientId", "name", "clientName"}],
    (code, found),
)
wall = str(uuid.uuid4())
check(
    "and puts up a wall",
    admin.call(
        "POST",
        CORE + "/ethical-walls",
        {"id": wall, "personId": ids["bilal"], "clientId": client["id"], "reason": "acted for the other side"},
    )[0]
    == 204,
)
try:
    before = done(asha.call("GET", path)[1])
    closed = {
        p: bilal.call("GET", p)[0]
        for p in (
            at,
            docs,
            path,
            f"{AGENTS}/matters/{matter['id']}/tables",
            f"/api/research/v1/matters/{matter['id']}/threads",
        )
    }
    check("every service is closed to the colleague at once", set(closed.values()) == {404}, closed)
    check("the client is gone from their list", client["id"] not in str(bilal.call("GET", CORE + "/clients")[1]))
    t = wait("the work to stop", lambda: (t := asha.call("GET", path)[1]) and not t["working"] and t or None, 90)
    stopped = sum(c["status"] == "stopped" for c in t["cells"])
    check(
        f"their table stops with {stopped} of {len(t['cells'])} cells unread",
        stopped > 0 and done(t) - before <= 8,
        [before, done(t)],
    )
    access = asha.call("GET", at + "/access")[1]["people"]
    check(
        "the owner is told they cannot open it",
        [p["keptOut"] for p in access if p["id"] == ids["bilal"]] == [True],
        access,
    )
    check(
        "adding them again does not help",
        asha.call("PUT", f"{at}/members/{ids['bilal']}", {"role": "owner"})[0] == 204
        and bilal.call("GET", at)[0] == 404,
    )
    check("the admin still cannot open it", admin.call("GET", at)[0] == 404)
    check("a lawyer cannot lift it", asha.call("DELETE", f"{CORE}/ethical-walls/{wall}")[0] == 404)
finally:
    lifted = admin.call("DELETE", f"{CORE}/ethical-walls/{wall}")[0]
check("an admin lifts it", lifted == 204)
check("and the colleague is back", bilal.call("GET", at)[0] == 200)
finish()
