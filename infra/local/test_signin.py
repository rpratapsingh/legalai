"""Signs in through the real gateway and login page, then tries to get around it."""
import sys

from person import Person

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"))


asha, bilal, stranger = Person().sign_in("asha"), Person().sign_in("bilal"), Person()

code, me = asha.call("GET", "/api/core/v1/me")
check("sign-in gives the right person", code == 200 and me["email"] == "asha@example.test", (code, me))
wrong = Person().sign_in("asha", "wrong-password")
check("a wrong password gives no session", wrong.call("GET", "/api/core/v1/me")[0] == 401)
check("no session is refused", stranger.call("GET", "/api/core/v1/projects")[0] == 401)

fake = {"X-LegalAI-Scope": "made-up"}
check("a made-up identity header is ignored", stranger.call("GET", "/api/core/v1/me", headers=fake)[0] == 401)
code, me = bilal.call("GET", "/api/core/v1/me", headers=fake)
check("a made-up header cannot replace a real identity", code == 200 and me["email"].startswith("bilal"), (code, me))

for path in (
    "/internal/session/x",
    "/api/core/internal/session/x",
    "/api/core//internal/session/x",
    "/api/core/%2e%2e/internal/session/x",
):
    code, body = asha.call("GET", path)
    check(f"internal route is closed: {path}", code in (400, 404), (code, body))

code, client = asha.call("POST", "/api/core/v1/clients", {"name": "Sample Client Ltd"})
check("create a client", code == 201, (code, client))
new = {"clientId": client["id"], "name": "Gratuity dispute", "kind": "litigation"}
code, project = asha.call("POST", "/api/core/v1/projects", new)
check("create a project", code == 201, (code, project))
path = "/api/core/v1/projects/" + project["id"]
check("the owner can open it", asha.call("GET", path)[0] == 200)
check("a colleague cannot see it", bilal.call("GET", path)[0] == 404)

evil = {"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}
code, body = asha.call("POST", "/api/core/v1/clients", {"name": "x"}, evil)
check("another website cannot act for her", code == 403, (code, body))

old = next(c.value for c in asha.jar if c.name == "legalai_session")
check("sign out", asha.call("POST", "/api/core/v1/auth/logout")[0] == 204)
code, _ = stranger.call("GET", "/api/core/v1/me", headers={"Cookie": "legalai_session=" + old})
check("the old session no longer works", code == 401, code)

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
