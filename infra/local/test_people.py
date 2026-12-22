"""An admin runs the firm's people and groups, and never gets to see a matter."""

import sys
import uuid

from checks import check, failures
from person import Person

CORE = "/api/core/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
code, everyone = admin.call("GET", CORE + "/people")
check("an admin sees the firm's people", code == 200 and len(everyone["people"]) >= 3, (code, everyone))
ids = {p["email"].split("@")[0]: p for p in everyone["people"]}


def change(who, name, **to):
    p = {k: ids[name][k] for k in ("name", "isAdmin", "active")}
    return who.call("PUT", f"{CORE}/people/{ids[name]['id']}", p | to)[0]


code, client = asha.call("POST", CORE + "/clients", {"name": "People Test Client"})
code, matter = asha.call(
    "POST", CORE + "/projects", {"clientId": client["id"], "name": "Mill lease", "kind": "contract"}
)
at = f"{CORE}/projects/{matter['id']}"
group = f"{CORE}/groups/{uuid.uuid4()}"
member = f"{group}/members/{ids['bilal']['id']}"
on_matter = f"{at}/groups/{group.rsplit('/', 1)[1]}"
try:
    check("a lawyer cannot make a group", asha.call("PUT", group, {"name": "Mine"})[0] == 404)
    check("an admin makes a group", admin.call("PUT", group, {"name": f"Lease team {group[-6:]}"})[0] == 204)
    check("and puts a colleague in it", admin.call("PUT", member)[0] == 204)
    check("which opens nothing yet", bilal.call("GET", at)[0] == 404)
    check("an admin cannot put a group on a matter", admin.call("PUT", on_matter, {"role": "owner"})[0] == 404)
    check("the owner can", asha.call("PUT", on_matter, {"role": "editor"})[0] == 204)
    check("and the group's people get in at once", bilal.call("GET", at)[0] == 200)
    check("other services follow", bilal.call("GET", f"/api/agents/v1/projects/{matter['id']}/tables")[0] == 200)
    check(
        "the admin still cannot open it",
        admin.call("GET", at)[0] == 404 and admin.call("GET", at + "/access")[0] == 404,
    )

    check("a lawyer cannot deactivate anyone", change(asha, "bilal", active=False) == 404)
    check("an admin deactivates a colleague", change(admin, "bilal", active=False) == 204)
    check("who is signed out at once", bilal.call("GET", CORE + "/me")[0] == 401)
    check("and cannot sign in again", Person().sign_in("bilal").call("GET", CORE + "/me")[0] == 401)
    check("the only owner cannot leave a matter", asha.call("DELETE", f"{at}/members/{ids['asha']['id']}")[0] == 400)
    admins = [p for p in everyone["people"] if p["isAdmin"] and p["active"]]
    if len(admins) == 1:
        check("the last admin stays an admin", change(admin, "admin", isAdmin=False) == 400)
finally:
    change(admin, "bilal", active=True)
    admin.call("DELETE", group)
back = Person().sign_in("bilal")
check("someone who comes back can sign in", back.call("GET", CORE + "/me")[0] == 200)
check("without what the deleted group had opened", back.call("GET", at)[0] == 404)
sys.exit(bool(failures))
