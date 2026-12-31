"""Searches outside the firm, through the real gateway, against invented sites.

Nothing leaves until an admin allows it and a lawyer ticks the exact words. The invented
sites write down everything that reaches them, so this shows that a planted client name
and amount never do. The model must be the played one (MUST_PROPOSE=1) for the plan's part.
"""

import json
import os
import urllib.request
import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

CORE, AGENTS = "/api/core/v1", "/api/agents/v1"
STANDIN = os.environ.get("STANDIN_URL", "http://127.0.0.1:5559")
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
played = bool(os.environ.get("MUST_PROPOSE"))
mark = uuid.uuid4().hex[:6]
name = f"Zorbanyan{mark}"  # a client whose name is in no other word
switch = CORE + "/outside-searches"


def seen():
    with urllib.request.urlopen(STANDIN + "/seen", timeout=10) as r:
        return json.load(r) or []  # null when nothing was asked yet


def log():
    return admin.call("GET", switch + "/log")[1]["searches"]


def choose(on, *sources):
    return admin.call("PUT", switch, {"on": on, "sources": list(sources)})[0]


check("an admin switches it off", choose(False) == 204)
check("a lawyer cannot switch it on", asha.call("PUT", switch, {"on": True, "sources": []})[0] == 404)
check("a lawyer cannot read the log", asha.call("GET", switch + "/log")[0] == 404)
check("no court can be asked", asha.call("GET", CORE + "/courts")[1]["courts"] == [])
case = {"court": "example_court", "caseType": "CS(COMM)", "number": "118", "year": 2025}
before = len(seen())
check("a case cannot be looked up", asha.call("POST", CORE + "/court-record", case)[0] in (400, 404))
check("nothing left the firm", len(seen()) == before)

_, client = asha.call("POST", CORE + "/clients", {"name": f"{name} Textiles"})
_, matter = asha.call(
    "POST", CORE + "/matters", {"clientId": client["id"], "name": f"Claim {mark}", "kind": "litigation"}
)
files, base = f"{CORE}/matters/{matter['id']}/files", f"{AGENTS}/matters/{matter['id']}"
add(
    asha,
    files,
    "claim.pdf",
    typed_pdf(["Invented claim.", "The crimson shuttle broke on the ninth loom behind the temple wall."]),
)
wait("the file", lambda: all(f["status"] == "ready" for f in asha.call("GET", files)[1]["files"]) or None)


def plan(text):
    code, made = asha.call(
        "POST", base + "/tasks", {"id": str(uuid.uuid4()), "text": text, "confirmed": True, "planFirst": True}
    )
    check("the work starts", code == 202, (code, made))

    def shown():
        task = asha.call("GET", f"{base}/threads/{made['threadId']}/tasks")[1]["tasks"][-1]
        plans = [e["proposedPlan"] for e in task["events"] if e["kind"] == "proposed_plan"]
        return plans[-1] if task["status"] == "waiting" and plans else None

    return made, wait("the plan", shown)


def decide(made, shown, how, searches=None):
    body = {"planId": shown["id"], "how": how, **({"searches": searches} if searches is not None else {})}
    code = asha.call("POST", f"{AGENTS}/tasks/{made['taskId']}/plan", body)[0]
    if code != 202:
        return code, []
    list(asha.stream(f"{AGENTS}/tasks/{made['taskId']}/events"))
    task = asha.call("GET", f"{base}/threads/{made['threadId']}/tasks")[1]["tasks"][-1]
    return task, [e["outsideSearch"] for e in task["events"] if e["kind"] == "outside_search"]


question = f"Look outside for limitation for a money claim by {name} Textiles of Rs 4,50,000 due on 12 March 2024"
made, shown = plan(question)
check("switched off, a plan proposes no search", not shown.get("searches"), shown)
check("and says so", any("Nothing on the internet" in c["text"] for c in shown["checks"]), shown["checks"])
decide(made, shown, "reject")

try:
    check(
        "a source nobody set up is refused",
        choose(True, "somewhere_else") == 400,
    )
    check("an admin allows three sources", choose(True, "indian_kanoon", "example_board", "example_court") == 204)
    check("the lawyer's page knows", asha.call("GET", CORE + "/me")[1]["outsideSearches"] is True)

    # A new matter from a court's record.
    before = len(seen())
    courts = asha.call("GET", CORE + "/courts")[1]["courts"]
    check("one court can be asked", [c["id"] for c in courts] == ["example_court"], courts)
    code, record = asha.call("POST", CORE + "/court-record", case)
    check("the case is found", code == 200 and record["respondents"] == ["Orvane Example"], (code, record))
    asked = seen()[before:]
    check(
        "only the type, the number and the year went out",
        asked == ["GET /court/case?type=CS%28COMM%29&no=118&year=2025"],
        asked,
    )
    check(
        "a case the court does not have is not found",
        asha.call("POST", CORE + "/court-record", {**case, "number": "404"})[0] == 404,
    )

    if played:
        before = len(seen())
        made, shown = plan(question)
        found = shown.get("searches") or []
        words = found[0]["words"] if found else ""
        check("the plan proposes one search", len(found) == 1, shown)
        check(
            "without the client, the amount and the date",
            words and not any(w in words.lower() for w in (name.lower(), "4,50,000", "2024", "march")),
            found,
        )
        check("it says what was taken out", {"name", "amount", "date"} <= set(found[0]["takenOut"]), found)
        check("nothing left yet", len(seen()) == before, seen()[before:])
        check(
            "words of another plan cannot be sent",
            decide(made, shown, "approve", [{"id": str(uuid.uuid4()), "words": words}])[0] == 400,
        )
        task, results = decide(made, shown, "approve", [{"id": found[0]["id"], "words": words}])
        check("it was sent", [r["state"] for r in results] == ["sent"] and results[0]["leads"], results)
        check("one address was asked", len(seen()) == before + 1, seen()[before:])
        titles = [s["title"] for e in task["events"] for s in e.get("sources") or []]
        check("no lead became a source", not any("Example Traders" in t for t in titles), titles)
        entry = log()[0]
        check("the log has the exact words", (entry["words"], entry["state"]) == (words, "sent"), entry)
        check("and the matter by name", entry["matter"] == f"Claim {mark}", entry)

        # The lawyer puts the name and the amount back.
        before = len(seen())
        made, shown = plan(question)
        first = shown["searches"][0]
        _, results = decide(made, shown, "approve", [{"id": first["id"], "words": f"claim of {name} for Rs 4,50,000"}])
        check("a name put back is held", [(r["state"], r["reason"]) for r in results] == [("held", "named")], results)
        check("nothing was sent", len(seen()) == before, seen()[before:])
        entry = log()[0]
        check(
            "the log shows it was held, without the name",
            entry["state"] == "held" and name not in entry["words"] and "4,50,000" not in entry["words"],
            entry,
        )

        # Words of the file, and words that point at the matter without a name.
        for text, why in (
            ("crimson shuttle broke on the ninth loom behind the temple wall", "words of a file"),
            ("theft of goods from our own warehouse", "words that point at the matter"),
        ):
            made, shown = plan("Look outside for " + text)
            check(f"{why} are not proposed", "shuttle broke" not in str(shown.get("searches")), shown)
            if "warehouse" in text:
                check("the second check refuses them", not shown.get("searches"), shown)
            decide(made, shown, "approve")
        check("nothing that was not ticked was sent", len(seen()) == before, seen()[before:])

    # The matter's own switch.
    kept = f"{CORE}/matters/{matter['id']}/kept-inside"
    check("a colleague outside the matter finds no switch", bilal.call("PUT", kept)[0] == 404)
    check("anyone on the matter keeps it inside", asha.call("PUT", kept)[0] == 204)
    made, shown = plan(question)
    check("then a plan proposes no search", not shown.get("searches"), shown)
    decide(made, shown, "reject")
    inside = admin.call("GET", switch)[1]["keptInside"]
    check("the admin sees which", matter["id"] in [k["matterId"] for k in inside], inside)
    check("an admin may allow it again", admin.call("DELETE", kept)[0] == 204)
finally:
    check("it is switched off again", choose(False) == 204)

everything = " ".join(seen()).lower()
check("the planted name never reached a site", name.lower() not in everything)
check("nor did the planted amount", "4%2c50%2c000" not in everything and "450000" not in everything)
finish()
