"""The matter's dashboard, through the real gateway.

Once a matter's files are read, legalAI goes over the whole matter by itself:
the chronology, the problem finder and a case summary that quotes the files. A
lawyer can ask for it again. Someone not on the matter sees none of it.
"""

import sys
import time
import uuid

from person import Person
from samples import TYPED, add, typed_pdf

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


AGENTS = "/api/agents/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
check("work by itself is switched on", admin.call("PUT", "/api/core/v1/automatic-work", {"on": True})[0] == 204)
try:
    _, client = asha.call("POST", "/api/core/v1/clients", {"name": "Dashboard Test Client"})
    _, matter = asha.call(
        "POST",
        "/api/core/v1/matters",
        {
            "clientId": client["id"],
            "name": "Brief",
            "kind": "litigation",
            "clientGoal": "Recover the price of the yarn",
            "practiceAreas": ["Commercial disputes"],
            "ourSide": "seller",
        },
    )
    base = f"/api/core/v1/matters/{matter['id']}"
    brief = f"{AGENTS}/matters/{matter['id']}/brief"
    _, m = asha.call("GET", base)
    check("the matter keeps what the client wants", m.get("clientGoal") == "Recover the price of the yarn", m)
    NOTICE = [
        "Invented legal notice from Example Textiles to Sample Looms.",
        "Sample Looms has not paid Rs. 3,40,000 for yarn delivered on 2 September 2026.",
        "Pay the amount by 15 March 2027, failing which a suit will be filed.",
    ]
    ids = {
        add(asha, base + "/files", "agreement.pdf", typed_pdf(TYPED)),
        add(asha, base + "/files", "notice.pdf", typed_pdf(NOTICE)),
    }

    def finished(after="", limit=900):
        give_up = time.time() + limit
        while time.time() < give_up:
            _, b = asha.call("GET", brief)
            if b.get("state") in ("done", "failed") and b.get("finishedAt", "") > after:
                return b
            time.sleep(3)
        return b

    first = finished()
    check("legalAI went over the matter by itself", first.get("state") == "done" and first.get("asked") is False, first)
    shown = [s for p in first.get("paragraphs", []) for s in p["sources"]]
    check(
        f"the case summary quotes the files: {len(first.get('paragraphs', []))} paragraphs, {first.get('removed')} left out",
        (shown or first.get("removed", 0) > 0) and all(s["fileId"] in ids and s["quote"] for s in shown),
        first,
    )
    _, runs = asha.call("GET", f"{AGENTS}/matters/{matter['id']}/chronology-runs")
    _, problems = asha.call("GET", f"{AGENTS}/matters/{matter['id']}/problems")
    check("it ran the chronology", len(runs.get("chronologyRuns", [])) >= 1, runs)
    check("and the problem finder", problems.get("run") is not None, problems)
    check(
        "the dashboard counts what waits",
        set(first.get("counts", {})) >= {"disagreements", "missing", "dates", "drafts"},
        first,
    )
    check("someone not on the matter cannot see it", bilal.call("GET", brief)[0] == 404)
    check("nor ask for it", bilal.call("POST", brief, {"id": str(uuid.uuid4())})[0] == 404)

    check("a lawyer can ask for it again", asha.call("POST", brief, {"id": str(uuid.uuid4())})[0] == 202)
    again = finished(first.get("finishedAt", ""))
    check("and it is gone over again, as asked", again.get("state") == "done" and again.get("asked") is True, again)

    words = "Example Textiles wants the price of yarn from Sample Looms, which has not paid."
    code, form = asha.call("POST", f"{AGENTS}/matter-form", {"description": words})
    check("a new matter's form is filled from a description", code == 200 and form.get("description") == words, form)
    for field in ("clientName", "opposingParty", "court", "caseNumber"):
        check(f"its {field} is only what the lawyer wrote", form.get(field, "") in words, form)
    check(
        "an editor can change the details",
        asha.call("PUT", base + "/details", {"court": "Bombay High Court"})[0] == 204
        and asha.call("GET", base)[1].get("court") == "Bombay High Court",
    )
    check("someone not on the matter cannot", bilal.call("PUT", base + "/details", {"court": "x"})[0] == 404)
finally:
    admin.call("PUT", "/api/core/v1/automatic-work", {"on": False})

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
