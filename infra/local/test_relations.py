"""Finds which files of a matter belong together, through the real gateway.

The papers give their numbers and dates plainly, so our own code can match them
and the small local model proves nothing either way.
"""

import sys
import uuid

from checks import check, failures, wait
from person import Person
from samples import add, typed_pdf

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Relations Test Client"})
made = lambda name: asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": name, "kind": "litigation"}
)[1]["id"]
matter, other = made("Shop rent"), made("Another shop")
docs, base = f"/api/core/v1/matters/{matter}/files", f"/api/agents/v1/matters/{matter}"
path, one = f"{base}/file-relations", "/api/agents/v1/file-relations/"


def look(of=""):
    code, body = asha.call("GET", path + (f"?fileId={of}" if of else ""))
    assert code == 200, (code, body)
    return body


def search():
    run = {"id": str(uuid.uuid4())}
    code = asha.call("POST", f"{base}/relation-runs", run)[0]
    wait(
        "the search",
        lambda: look().get("run", {}).get("id") == run["id"] and look()["run"]["status"] != "working" or None,
        420,
    )
    return code, look()


PEOPLE = "between Farah Example (the landlord) and Dev Sample (the tenant)."
for name, lines in {
    "lease.pdf": ["LEASE DEED dated 9 January 2022", PEOPLE, "The rent of the shop is Rs. 20,000 a month."],
    "amendment.pdf": [
        "FIRST AMENDMENT dated 15 September 2023",
        PEOPLE,
        "This amends the lease deed dated 9 January 2022. The rent is now Rs. 26,000 a month.",
    ],
    "notice.pdf": [
        "LEGAL NOTICE dated 5 March 2024",
        "from Farah Example to Dev Sample.",
        "Rent is due under the lease deed dated 9 January 2022. Pay within 15 days.",
    ],
}.items():
    add(asha, docs, name, typed_pdf(lines))
files = wait(
    "the files",
    lambda: (f := asha.call("GET", docs)[1]["files"]) and all(d["status"] == "ready" for d in f) and f or None,
)
ids = {d["name"]: d["id"] for d in files}
names = {v: k for k, v in ids.items()}
check("nobody has looked yet", look() == {"relations": []})
check("a colleague cannot look here", bilal.call("POST", f"{base}/relation-runs", {"id": str(uuid.uuid4())})[0] == 404)
code, found = search()
for r in found["relations"]:
    print(f"        {names[r['fromFile']]} {r['kind']} {names[r['toFile']]}: {r['state']}")
check("the search ends well", code == 202 and found["run"]["status"] == "done" and not found["run"]["notRead"], found)
changes = [r for r in found["relations"] if r["kind"] == "changes"]
check(
    "the amendment changes the lease, in the words of the amendment",
    len(changes) == 1
    and (names[changes[0]["fromFile"]], names[changes[0]["toFile"]]) == ("amendment.pdf", "lease.pdf")
    and "9 January 2022" in changes[0]["quote"]
    and changes[0]["inFile"] == ids["amendment.pdf"],
    found["relations"],
)
code, view = asha.call("GET", f"/api/research/v1/matters/{matter}/file-passages/{changes[0]['passageId']}")
check("the words open in their file", code == 200 and view["title"] == "amendment.pdf", view)
check(
    "a file shows only its own",
    all(ids["notice.pdf"] in (r["fromFile"], r["toFile"]) for r in look(ids["notice.pdf"])["relations"]),
)
check("a colleague sees none of it", bilal.call("GET", path)[0] == 404)
item = one + changes[0]["id"]
check("a colleague cannot decide", bilal.call("PUT", item, {"state": "dismissed"})[0] == 404)

check("a lawyer parts the two", asha.call("PUT", item, {"state": "dismissed"})[0] == 204)
last = lambda: [
    e["what"] for e in asha.call("GET", f"/api/core/v1/matters/{matter}/activity?kind=decisions")[1]["entries"]
][:1]
check("the activity log says so", last() == ["Said that two files are not related"], last())
state = lambda i: next((r["state"] for r in look()["relations"] if r["id"] == i), None)
code, _ = search()
check("another search leaves that as it is", code == 202 and state(changes[0]["id"]) == "dismissed")
check(
    "the lawyer takes it back",
    asha.call("PUT", item, {"state": "open"})[0] == 204 and state(changes[0]["id"]) == "unclear",
)
check(
    "and confirms it",
    asha.call("PUT", item, {"state": "confirmed"})[0] == 204 and state(changes[0]["id"]) == "confirmed",
)


def told(only):
    """What the writer of a quick answer was told of how its papers belong together."""
    question = {"id": str(uuid.uuid4()), "text": "What is the rent of the shop a month?", "lookIn": "files"}
    code, started = asha.call(
        "POST", f"/api/research/v1/matters/{matter}/questions", {**question, "confirmed": True, "fileIds": only}
    )
    assert code == 202, (code, started)
    list(asha.stream(f"/api/research/v1/questions/{started['questionId']}/events"))
    calls = f"/api/research/v1/matters/{matter}/model-calls"
    listed = asha.call("GET", f"{calls}?work=question:{question['id']}")[1]["calls"]
    written = [c["id"] for c in listed if c["job"] == "research_answer"]
    return str(asha.call("GET", f"{calls}/{written[0]}")[1]["turns"]) if written else ""


check(
    "a quick answer knows that one paper changes the other",
    "belong together" in (said := told([])) and " changes S" in said,
)
check("not when the lawyer chose one file", "belong together" not in told([ids["lease.pdf"]]))

new = {"id": str(uuid.uuid4()), "fromFile": ids["notice.pdf"], "toFile": ids["amendment.pdf"], "kind": "made_under"}
check("a lawyer adds one", asha.call("POST", path, new)[0] == 204 and state(new["id"]) == "confirmed")
add(asha, f"/api/core/v1/matters/{other}/files", "other.pdf", typed_pdf(["LEASE DEED dated 9 January 2022", PEOPLE]))
far = wait(
    "the other file",
    lambda: (
        (f := asha.call("GET", f"/api/core/v1/matters/{other}/files")[1]["files"])
        and f[0]["status"] == "ready"
        and f[0]
        or None
    ),
)
check(
    "a file of another matter is not found",
    asha.call("POST", path, {**new, "id": str(uuid.uuid4()), "toFile": far["id"]})[0] == 404,
)

paper = {"id": str(uuid.uuid4()), "title": "Legal notice dated 5 March 2024", "priority": "high"}
asha.call("POST", f"{base}/papers", paper)
listed = lambda: next(p for p in asha.call("GET", f"{base}/papers")[1]["papers"] if p["id"] == paper["id"])
check(
    "a file is offered for a paper that is needed",
    listed()["mayBe"] == [ids["notice.pdf"]] and listed()["state"] == "needed",
    listed(),
)
asha.call("PUT", f"/api/agents/v1/papers/{paper['id']}", {"state": "given", "fileId": ids["notice.pdf"]})
check("the lawyer says that it is the one", listed()["state"] == "here" and listed()["mayBe"] == [])

trash = f"/api/core/v1/matters/{matter}/trash/{ids['amendment.pdf']}"
check(
    "a file in the trash leads nobody to it",
    asha.call("PUT", trash)[0] == 204
    and all(ids["amendment.pdf"] not in (r["fromFile"], r["toFile"]) for r in look()["relations"]),
)
check(
    "and its relations come back with it",
    asha.call("DELETE", trash)[0] == 204 and state(changes[0]["id"]) == "confirmed",
)
print(f"\n{len(failures)} failed; matter {matter}")
sys.exit(1 if failures else 0)
