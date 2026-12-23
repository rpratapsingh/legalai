"""Model use is counted for the right matter, and a used-up limit refuses new work while running work finishes."""

import uuid
from urllib.parse import urlencode
from concurrent.futures import ThreadPoolExecutor

from checks import check, finish, wait
from person import Person
from samples import TYPED, add, typed_pdf

CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
name = f"Usage {uuid.uuid4().hex[:8]}"
_, client = asha.call("POST", CORE + "/clients", {"name": "Usage Test Client"})
_, matter = asha.call("POST", CORE + "/matters", {"clientId": client["id"], "name": name, "kind": "contract"})
docs = f"{CORE}/matters/{matter['id']}/files"


def usage():
    # The screen sends 50 lines a list, so it looks for this matter and for Asha by name.
    code, u = admin.call("GET", CORE + "/usage?" + urlencode({"matters": name, "people": "asha"}))
    assert code == 200, (code, u)
    return u


def of_matter(u):
    return sum(m["tokens"] for m in u["matters"] if m["name"] == name)


def limit(tokens=None):
    return admin.call("PUT", CORE + "/usage-limit", {} if tokens is None else {"tokens": tokens})[0]


def ask():
    question = str(uuid.uuid4())
    code, _ = asha.call(
        "POST",
        f"{RESEARCH}/matters/{matter['id']}/questions",
        {"id": question, "text": "What does the agreement say about notice?", "lookIn": "files"},
    )
    return code, question


def table(files_times):
    t = str(uuid.uuid4())
    columns = [
        {"title": f"Q{n}", "question": f"What does the document say about notice, point {n}?", "kind": "text"}
        for n in range(files_times)
    ]
    return asha.call("POST", f"{AGENTS}/matters/{matter['id']}/tables", {"id": t, "title": "T", "columns": columns})[
        0
    ], f"{AGENTS}/tables/{t}"


start = usage()
try:
    check("there is no limit to begin with", limit() == 204)
    add(asha, docs, "agreement.pdf", typed_pdf(TYPED))
    wait("the file", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["files"]) or None)
    read = wait("the file to be counted", lambda: of_matter(u := usage()) and u or None, 30)
    check("making a file searchable is counted for its matter", of_matter(read) > 0)
    code, question = ask()
    check(
        "a question is answered",
        code == 202 and any(e == "end" for e, _ in asha.stream(f"{RESEARCH}/questions/{question}/events")),
        code,
    )
    after = wait("the answer to be counted", lambda: of_matter(u := usage()) > of_matter(read) and u or None, 30)
    check(
        "and counted too, for the person and the firm",
        after["thisMonth"] > start["thisMonth"] and any(p["name"] == "asha@example.test" for p in after["people"]),
    )
    check(
        "a lawyer cannot see usage or set the limit",
        asha.call("GET", CORE + "/usage")[0] == 404
        and asha.call("PUT", CORE + "/usage-limit", {"tokens": 1})[0] == 404,
    )

    code, running = table(3)
    check("a table starts", code == 202, code)
    check("the limit is now used up", limit(1) == 204)
    check("a new question is refused", ask()[0] == 402)
    check("a new table is refused", table(1)[0] == 402)
    check(
        "a new look for dates is refused",
        asha.call(
            "POST",
            f"{AGENTS}/matters/{matter['id']}/chronology-runs",
            {"id": str(uuid.uuid4()), "recipe": "chronology"},
        )[0]
        == 402,
    )
    check(
        "what is there can still be read",
        asha.call("GET", f"{RESEARCH}/matters/{matter['id']}/threads")[0] == 200 and asha.call("GET", docs)[0] == 200,
    )
    t = wait("the running table", lambda: (t := asha.call("GET", running)[1]) and not t["working"] and t or None, 420)
    check(
        "the table that was running finishes",
        len(t["cells"]) == 3 and all(c["status"] in ("found", "not_found", "check") for c in t["cells"]),
        t["cells"],
    )
finally:
    check("the limit is removed", limit() == 204)
check("and work goes on", ask()[0] == 202)


# One person's flood is slowed down and nobody else notices.
def knock(_):
    return bilal.call("GET", CORE + "/me")[0]


codes = set()
with ThreadPoolExecutor(24) as pool:
    for _ in range(60):
        codes |= set(pool.map(knock, range(500)))
        if 429 in codes:
            break
check("a flood of requests is slowed down", codes <= {200, 429} and 429 in codes, codes)
check("and others do not notice", asha.call("GET", CORE + "/me")[0] == 200)
finish()
