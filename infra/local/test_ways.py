"""Signs in with Microsoft and Google through the real gateway, against stand-ins
that believe what is typed. Only for `make dev`: a cluster has no stand-ins."""

import sys
import urllib.error
import urllib.parse

from checks import check, failures
from person import BASE, Person

OURS, THEIRS = "aaaaaaaa-0000-4000-8000-000000000001", "bbbbbbbb-0000-4000-8000-000000000001"


def enter(way, **typed):
    """Presses a button on the sign-in page and types this into the other side."""
    p = Person()
    page = p.web.open(
        BASE + "/api/core/v1/auth/login", urllib.parse.urlencode({"way": way, "email": ""}).encode(), timeout=15
    )
    try:
        end = p.web.open(page.url, urllib.parse.urlencode(typed).encode(), timeout=15)
        where = urllib.parse.urlparse(end.url)
        return p.call("GET", "/api/core/v1/me")[0], where.query
    except urllib.error.HTTPError as e:
        return e.code, "refused at the door"


ways = Person().call("GET", "/api/core/v1/auth/ways")
check("the page offers both buttons", ways == (200, {"google": True, "microsoft": True}), ways)
check("Microsoft, from the firm's own tenant", enter("microsoft", email="asha@example.test", tid=OURS) == (200, ""))
check(
    "not from another tenant that claims her address",
    enter("microsoft", email="asha@example.test", tid=THEIRS) == (401, "signin=refused"),
)
check(
    "Google, from the firm's own Workspace", enter("google", email="bilal@example.test", hd="example.test") == (200, "")
)
check(
    "not from another Workspace", enter("google", email="bilal@example.test", hd="evil.test") == (401, "signin=refused")
)
check("not from a private Google account", enter("google", email="bilal@example.test") == (401, "signin=refused"))
check(
    "a firm with its own login has neither",
    enter("microsoft", email="nina@north.test", tid=OURS) == (401, "signin=refused"),
)
check(
    "a password still works",
    Person().sign_in("asha", email="asha@example.test").call("GET", "/api/core/v1/me")[0] == 200,
)
admin, asha = Person().sign_in("admin"), Person().sign_in("asha")
code, now = admin.call("GET", "/api/core/v1/sign-in")
check(
    "an admin sees the ways",
    code == 200
    and now["password"]
    and not now["passwordCode"]
    and {w["way"] for w in now["ways"]} == {"google", "microsoft"},
    now,
)
check("a lawyer cannot change them", asha.call("PUT", "/api/core/v1/sign-in/code", {"on": True})[0] == 404)
try:
    check("with the code turned on", admin.call("PUT", "/api/core/v1/sign-in/code", {"on": True})[0] == 204)
    check("a password alone opens nothing", Person().sign_in("bilal").call("GET", "/api/core/v1/me")[0] == 401)
finally:
    check("and it can be turned off", admin.call("PUT", "/api/core/v1/sign-in/code", {"on": False})[0] == 204)
check("after which a password is enough again", Person().sign_in("bilal").call("GET", "/api/core/v1/me")[0] == 200)
log = [e["what"] for e in admin.call("GET", "/api/core/v1/activity?kind=access")[1]["entries"]]
check("the log says who turned it on", "Turned on the code from an app for signing in with a password" in log, log[:4])
nina = Person().sign_in("nina@north.test", email="nina@north.test").call("GET", "/api/core/v1/sign-in")
check(
    "an admin of a firm with its own login sees only that",
    nina[0] == 200 and nina[1]["ways"] == [] and not nina[1]["password"],
    nina,
)
sys.exit(bool(failures))
