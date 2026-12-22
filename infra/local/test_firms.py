"""Two firms, each with a login of its own, and a directory that adds and removes people."""

import json
import sys
import urllib.error
import urllib.request
import uuid

from checks import check, failures
from person import BASE, Person

CORE = "/api/core/v1"
nina = Person().sign_in("nina@north.test", email="nina@north.test")
code, me = nina.call("GET", CORE + "/me")
check("an address leads to its own firm's login", code == 200 and me["firm"] == "North Law Firm", (code, me))
asha = Person().sign_in("asha", email="asha@example.test")
check("and the first firm's people still get in", asha.call("GET", CORE + "/me")[1]["firm"] == "Sample Law Firm")
# North's login says "this is Asha", with a good signature. It must not be believed.
fake = Person().sign_in("asha@example.test", email="nina@north.test")
check("one firm's login cannot open another firm's account", fake.call("GET", CORE + "/me")[0] == 401)
check(
    "nor can the main login open an account at North",
    Person().sign_in("nina@north.test").call("GET", CORE + "/me")[0] == 401,
)
names = {p["email"] for p in nina.call("GET", CORE + "/people")[1]["people"]}
check(
    "the firms do not see each other's people",
    "nina@north.test" in names and not any(n.endswith("@example.test") for n in names),
    names,
)

code, _ = asha.call("POST", CORE + "/sync-keys")
check("a lawyer cannot make a key for user sync", code == 404, code)
code, key = nina.call("POST", CORE + "/sync-keys")
check("an admin makes one", code == 201, code)


def scim(method, path, body=None, secret=key["key"]):
    request = urllib.request.Request(
        BASE + "/api/core/v1/scim/v2" + path,
        json.dumps(body).encode() if body is not None else None,
        {"Content-Type": "application/scim+json", "Authorization": "Bearer " + secret},
        method=method,
    )
    try:
        with urllib.request.urlopen(request, timeout=15) as r:
            text = r.read()
            return r.status, json.loads(text) if text else None
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"{}")


code, found = scim("GET", "/Users?filter=userName%20eq%20%22omar%40north.test%22")
check("the directory looks for a person", code == 200, (code, found))
user = {"userName": "omar@north.test", "displayName": "Omar", "active": True}
code, omar = (
    scim("PUT", "/Users/" + found["Resources"][0]["id"], user)
    if found["totalResults"]
    else scim("POST", "/Users", user)
)
check("and adds them", code in (200, 201) and omar["active"], (code, omar))
him = Person().sign_in("omar@north.test", email="omar@north.test")
check("who can sign in at once", him.call("GET", CORE + "/me")[0] == 200)
code, group = scim(
    "POST", "/Groups", {"displayName": f"Litigation {uuid.uuid4().hex[:6]}", "members": [{"value": omar["id"]}]}
)
check("a group comes with its people", code == 201 and len(group["members"]) == 1, (code, group))
check("an admin cannot change it by hand", nina.call("DELETE", f"{CORE}/groups/{group['id']}")[0] == 400)
check(
    "nobody from another firm's domain can be added",
    scim("POST", "/Users", {"userName": "mallory@example.test"})[0] == 400,
)
code, _ = scim("PATCH", "/Users/" + omar["id"], {"Operations": [{"op": "Replace", "path": "active", "value": "False"}]})
check("someone who leaves is signed out at once", code == 200 and him.call("GET", CORE + "/me")[0] == 401, code)
check(
    "and cannot come back",
    Person().sign_in("omar@north.test", email="omar@north.test").call("GET", CORE + "/me")[0] == 401,
)
check("the group is removed", scim("DELETE", "/Groups/" + group["id"])[0] == 204)
check("a wrong key gets nothing", scim("GET", "/Users", secret="legalai_sync_wrong")[0] == 401)
check("a session is no key", asha.call("GET", CORE + "/scim/v2/Users")[0] == 401)
check("an admin ends the key", nina.call("DELETE", f"{CORE}/sync-keys/{key['id']}")[0] == 204)
check("which stops it at once", scim("GET", "/Users")[0] == 401)
said = [e["what"] for e in nina.call("GET", CORE + "/activity?kind=access")[1]["entries"]]
check(
    "the log tells what the directory did",
    "User sync deactivated Omar" in said and "Ended a key for user sync" in said,
    said[:8],
)
check("and keeps no key", key["key"] not in str(nina.call("GET", CORE + "/activity")[1]))
sys.exit(bool(failures))
