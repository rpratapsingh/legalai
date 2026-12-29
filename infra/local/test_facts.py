"""Case facts through the real gateway: a lawyer adds a date of their own, it is
marked as theirs and given a topic by our code, and only the matter's people see it."""

import sys
import uuid

from person import Person

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Facts Test Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Timeline", "kind": "litigation"}
)
base = f"/api/agents/v1/matters/{matter['id']}"
mine = str(uuid.uuid4())
date = {"id": mine, "day": "2027-03-03", "sentence": "The court fixed a hearing for arguments."}
check("a lawyer adds a date", asha.call("POST", base + "/added-dates", date)[0] == 204)
check("sending it again adds it once", asha.call("POST", base + "/added-dates", date)[0] == 204)
check(
    "a date must be a day",
    asha.call("POST", base + "/added-dates", {**date, "id": str(uuid.uuid4()), "day": "3 March"})[0] == 400,
)
_, listed = asha.call("GET", base + "/dates")
added = listed.get("added", [])
check("it is on the timeline once, as theirs", len(added) == 1 and added[0]["mine"] is True, listed)
check(
    f"our code gives it a topic: {added[0]['topic'] if added else None}",
    bool(added) and added[0]["topic"] == "hearing",
    added,
)
check("someone not on the matter cannot see it", bilal.call("GET", base + "/dates")[0] == 404)
check("nor add one", bilal.call("POST", base + "/added-dates", {**date, "id": str(uuid.uuid4())})[0] == 404)
check("nor remove it", bilal.call("DELETE", f"/api/agents/v1/added-dates/{mine}")[0] == 404)
check("the lawyer can remove it", asha.call("DELETE", f"/api/agents/v1/added-dates/{mine}")[0] == 204)
check("and it is gone", asha.call("GET", base + "/dates")[1].get("added") == [])

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
