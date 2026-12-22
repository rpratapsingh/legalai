"""Wording reaches the firm's library only after someone other than its author approved it."""

import sys
import uuid

from checks import check, failures
from person import Person

CORE = "/api/core/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
nina = Person().sign_in("nina@north.test", email="nina@north.test")
ours = admin.call("GET", CORE + "/library")[1]["items"]
names = [i["title"] for i in ours]
check("the invented samples are there for everyone", sum("(sample)" in n for n in names) == 3, names)
# The other firm may have copies of its own, as `make pictures` makes. Never ours.
theirs = {i["id"] for i in nina.call("GET", CORE + "/library")[1]["items"]}
check("and not for another firm", not theirs & {i["id"] for i in ours}, theirs)

item, first, second = (str(uuid.uuid4()) for _ in range(3))
at, odd = f"{CORE}/library/{item}", "Quillfeather" + item[:6]


def wording(version, text):
    return {
        "id": item,
        "versionId": version,
        "kind": "clause",
        "title": f"{odd} clause",
        "about": "Invented",
        "fromMatter": True,
        "text": text,
    }


def decide(who, version, **more):
    return who.call(
        "POST",
        f"{CORE}/library-versions/{version}/decision",
        {"approve": True, "note": "", "reviewBy": "2099-01-01"} | more,
    )[0]


def offered(who):
    return next((i for i in who.call("GET", CORE + "/library")[1]["items"] if i["id"] == item), None)


check(
    "a lawyer suggests a clause",
    asha.call("POST", CORE + "/library", wording(first, "Notice of [[number]] days."))[0] == 204,
)
check(
    "a gap that is not closed is refused",
    asha.call("POST", CORE + "/library", wording(second, "Notice of [[number days.") | {"id": str(uuid.uuid4())})[0]
    == 400,
)
check("nobody else is offered it yet", offered(admin) is None and admin.call("GET", at)[0] == 404)
check("its author cannot approve it", decide(asha, first) == 400)
check("an admin who is no approver cannot either", decide(admin, first) == 404)
check("nor can another firm", decide(nina, first) == 404 and nina.call("GET", at)[0] == 404)
check("another approver does", decide(bilal, first) == 204 and offered(admin)["live"])
check(
    "a change waits for approval and the old wording stays in use",
    bilal.call("POST", at + "/versions", wording(second, "Notice of sixty days."))[0] == 204
    and "sixty" not in str(admin.call("GET", at)[1]),
)
check(
    "after approval it replaces the old one, which is kept",
    decide(asha, second) == 204
    and [v["state"] for v in admin.call("GET", at)[1]["versions"]] == ["approved", "approved"]
    and admin.call("GET", at)[1]["liveVersion"] == second,
)
check(
    "an approver retires it",
    bilal.call("PUT", at + "/retired", {"retired": True})[0] == 204 and offered(admin)["retired"],
)
log = admin.call("GET", CORE + "/activity?kind=library")[1]["entries"]
check(
    "the log says who did it and repeats no wording",
    "Approved a clause for the library" in [e["what"] for e in log] and odd not in str(log),
    log[:3],
)
sys.exit(bool(failures))
