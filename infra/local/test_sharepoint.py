"""Files from SharePoint and OneDrive, through the real gateway, against a played Microsoft.

An admin connects the firm, and each person their own account by typing a one-time code on
Microsoft's page. What a person's own account cannot open, legalAI cannot add for them.
The played Microsoft writes down every call that would change something: there is none.
"""

import json
import os
import urllib.error
import urllib.parse
import urllib.request
import uuid

from checks import check, finish, wait
from person import Person

CORE = "/api/core/v1"
STANDIN = os.environ.get("STANDIN_URL", "http://127.0.0.1:5559")
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
at = CORE + "/microsoft"


def there(path, form=None):
    data = urllib.parse.urlencode(form).encode() if form else None
    try:
        with urllib.request.urlopen(STANDIN + path, data, timeout=10) as r:
            return r.read().decode()
    except urllib.error.HTTPError as e:
        return e.read().decode()


def connect(person, whose, types):
    """Asks for a code, types it on Microsoft's page as somebody, and waits for the end."""
    code, start = person.call("POST", f"{at}/{whose}")
    if code != 200:
        return code
    there("/device", {"code": start["code"], "who": types})

    def ended():
        state = person.call("POST", f"{at}/finish")[1]["state"]
        return None if state == "waiting" else state

    return wait("the sign-in", ended, 30)


admin.call("DELETE", f"{at}/firm")  # as an earlier run may have left it
state = asha.call("GET", at)[1]
check("files from SharePoint are set up here", state["ready"] and not state["firm"], state)
check("a lawyer cannot connect the firm", asha.call("POST", f"{at}/firm")[0] == 404)
check("nobody connects before the firm", asha.call("POST", f"{at}/me")[0] == 404)

_, client = asha.call("POST", CORE + "/clients", {"name": f"Orvane {uuid.uuid4().hex[:6]}"})
_, matter = asha.call("POST", CORE + "/matters", {"clientId": client["id"], "name": "Ledger", "kind": "litigation"})
base = f"{CORE}/matters/{matter['id']}"
folder, partners = STANDIN + "/sites/claims/claim", STANDIN + "/sites/claims/partners"


def look(person, link):
    return person.call("POST", base + "/link", {"link": link})


def add(person, link, keys):
    return person.call("POST", base + "/link/files", {"link": link, "keys": keys})


def files():
    return asha.call("GET", base + "/files")[1]["files"]


def read(count):
    done = ("ready", "failed", "duplicate")
    return wait("the files", lambda: files() if sum(f["status"] in done for f in files()) == count else None)


check("without an account a private link opens nothing", look(asha, folder)[1]["problem"] == "needs_account")
check("a link to another site is refused", look(asha, "https://example.test/x")[1]["problem"] == "not_a_link")
anyone = STANDIN + "/:b:/open?e=opensesame"
seen = look(asha, anyone)[1]
check("a link for anyone works without one", len(seen["files"]) == 1, seen)
check("and its file is added", add(asha, anyone, [seen["files"][0]["key"]])[1]["added"] == 1)
got = read(1)[0]
check("it was read like an upload", got["status"] == "ready" and got["pages"] == 1, got)
check("the link itself is not shown", got["cameFrom"]["page"] == "" and "opensesame" not in json.dumps(files()), got)

check(
    "someone else's account does not connect the firm", connect(admin, "firm", "bilal@example.test") == "other_account"
)
check("the admin connects the firm", connect(admin, "firm", "admin@example.test") == "connected")
check("someone else's account is not taken", connect(asha, "me", "bilal@example.test") == "other_account")
check("a lawyer connects their own", connect(asha, "me", "asha@example.test") == "connected")
check("another person's account stays their own", not bilal.call("GET", at)[1]["mine"])

check("a colleague outside the matter finds nothing", look(bilal, folder)[0] == 404)
check("nor does the admin", look(admin, folder)[0] == 404)
seen = look(asha, folder)[1]
kinds = {f["name"]: f["left"] for f in seen["files"]}
check(
    "the folder is listed, and a drawing left out",
    kinds == {"notice.pdf": "", "reply.pdf": "", "plan.dwg": "type"},
    seen,
)
code, added = add(asha, folder, [f["key"] for f in seen["files"]])
check("the two papers are added", code == 202 and added["added"] == 2, added)
now = {f["name"]: f for f in read(3)}
check("both are read", all(f["status"] == "ready" for f in now.values()), now)
check("each keeps its folder", now["reply.pdf"]["path"].endswith("02 Letters"), now["reply.pdf"])
check("and where it came from", now["notice.pdf"]["cameFrom"]["page"].startswith("http"), now["notice.pdf"])
hits = asha.call("POST", base + "/files/search", {"query": "saffron ledger"})[1]["hits"]
check("their words are found", any("saffron" in h["text"] for h in hits), hits)

# Bilal may work on the matter, but Microsoft does not open the partners' folder to him.
people = asha.call("GET", CORE + "/people")[1]["people"]
who = next(p["id"] for p in people if p["email"] == "bilal@example.test")
asha.call("PUT", f"{base}/members/{who}", {"role": "editor"})
check("Bilal connects", connect(bilal, "me", "bilal@example.test") == "connected")
seen = look(asha, partners)[1]
check("Asha opens the partners' folder", [f["name"] for f in seen["files"]] == ["minutes.pdf"], seen)
check("Bilal cannot see it", look(bilal, partners)[1] == {"files": [], "problem": "no_access"})
code, answer = add(bilal, partners, [seen["files"][0]["key"]])
check("nor add from it with the right key", answer == {"added": 0, "problem": "no_access"}, answer)

there("/microsoft/forget", {"all": "yes"})  # Microsoft ends every key
bilal.call("DELETE", f"{at}/me")
check("a person can disconnect", not bilal.call("GET", at)[1]["mine"])
admin.call("DELETE", f"{at}/firm")
check("disconnecting the firm forgets everyone's keys", not asha.call("GET", at)[1]["mine"])
check("and the files stay", len(files()) == 3)
check("nothing was ever written at Microsoft", json.loads(there("/microsoft/writes") or "null") in (None, []))
log = json.dumps(admin.call("GET", CORE + "/activity?limit=50")[1])
check("the log says who connected", "Connected their Microsoft account" in log)
check("and holds no link", "opensesame" not in log and "/sites/claims" not in log)
finish()
