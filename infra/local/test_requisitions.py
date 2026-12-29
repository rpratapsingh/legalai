"""The requisition list through the real gateway: a paper is ticked off only while the
file given for it is read and in the matter, and only the matter's people see it."""

import sys
import uuid

from checks import check, failures, wait
from person import Person
from samples import LETTER, add, word

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Requisitions Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Papers wanted", "kind": "litigation"}
)
core, agents = f"/api/core/v1/matters/{matter['id']}", f"/api/agents/v1/matters/{matter['id']}"
papers = agents + "/papers"
one = {"id": str(uuid.uuid4()), "title": "The reply to the notice", "priority": "high"}
mark = f"/api/agents/v1/papers/{one['id']}"


def state():
    return asha.call("GET", papers)[1]["papers"][0]["state"]


def missing():
    return asha.call("GET", agents + "/brief")[1]["counts"]["missing"]


check(
    "nobody has looked here yet, and the list says so", asha.call("GET", papers)[1] == {"looked": False, "papers": []}
)
check("a lawyer adds a paper", asha.call("POST", papers, one)[0] == 204)
check("sending it again adds it once", asha.call("POST", papers, one)[0] == 204)
_, listed = asha.call("GET", papers)
check(
    "it is on the list once, as theirs and still needed",
    [(p["title"], p["foundBy"], p["state"]) for p in listed["papers"]] == [(one["title"], "lawyer", "needed")],
    listed,
)
check("the dashboard counts it", missing() == 1)
check("someone not on the matter cannot see the list", bilal.call("GET", papers)[0] == 404)
check("nor add to it", bilal.call("POST", papers, {**one, "id": str(uuid.uuid4())})[0] == 404)
check("nor say a paper is not needed", bilal.call("PUT", mark, {"state": "not_needed"})[0] == 404)

add(asha, core + "/files", "reply.docx", word(LETTER))
file = asha.call("GET", core + "/files")[1]["files"][0]
check("the file is given for the paper", asha.call("PUT", mark, {"state": "given", "fileId": file["id"]})[0] == 204)
wait("the paper to be ticked off", lambda: state() == "here" or None)
check("once the file is read the paper is here", asha.call("GET", core + "/files")[1]["files"][0]["status"] == "ready")
check("and the dashboard no longer counts it", missing() == 0)
check("the file goes to the trash", asha.call("PUT", f"{core}/trash/{file['id']}")[0] == 204)
check("and the paper is asked for again", state() == "given" and missing() == 1, state())
check("the file comes back", asha.call("DELETE", f"{core}/trash/{file['id']}")[0] == 204)
check("and so does the tick", state() == "here" and missing() == 0, state())
check(
    "a paper can be not needed", asha.call("PUT", mark, {"state": "not_needed"})[0] == 204 and state() == "not_needed"
)
check("and needed after all", asha.call("PUT", mark, {"state": "needed"})[0] == 204 and state() == "needed")
_, log = asha.call("GET", core + "/activity")
said = str(log)
check(
    "the activity log says what was done, without the paper's name",
    "requisition list" in said and one["title"] not in said,
    said[:400],
)

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
