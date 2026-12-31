"""One thread that reads two matters, through the real gateway.

Refused until an admin turns it on. Then the thread, its answers, their sources and the
record of its model calls are open only to people who can open both matters.
"""

import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
ids = {p["email"].split("@")[0]: p["id"] for p in admin.call("GET", CORE + "/people")[1]["people"]}
mark = uuid.uuid4().hex[:6]


def matter(client, name, line):
    _, made = asha.call("POST", CORE + "/clients", {"name": f"{client} {mark}"})
    _, m = asha.call("POST", CORE + "/matters", {"clientId": made["id"], "name": name, "kind": "litigation"})
    files = f"{CORE}/matters/{m['id']}/files"
    add(asha, files, "notice.pdf", typed_pdf(["Invented notice.", line]))
    wait(name, lambda: all(f["status"] == "ready" for f in asha.call("GET", files)[1]["files"]) or None)
    return made["id"], m["id"]


loom_client, loom = matter("Banyan Example", "Loom sale", "The notice period for the loom is sixty days in writing.")
shop_client, shop = matter("Orvane Example", "Shop lease", "The notice period for the shop is ninety days in writing.")
question = "What is the notice period in our case?"


def ask(text=question, who=asha, thread=None, **more):
    body = {"id": str(uuid.uuid4()), "text": text, "confirmed": True, "lookIn": "files", **more}
    if thread:
        body["threadId"] = thread
    return who.call("POST", f"{RESEARCH}/matters/{loom}/questions", body)


def answered(made):
    list(asha.stream(f"{RESEARCH}/questions/{made['questionId']}/events"))
    return asha.call("GET", f"{RESEARCH}/threads/{made['threadId']}")[1]["questions"][-1]


def switch(on):
    return admin.call("PUT", CORE + "/two-matters", {"on": on})[0]


check("only an admin sees the switch", asha.call("GET", CORE + "/two-matters")[0] == 404)
check("nor may anyone else turn it on", asha.call("PUT", CORE + "/two-matters", {"on": True})[0] == 404)
check("an admin turns it off", switch(False) == 204)
wall = str(uuid.uuid4())
try:
    check("switched off, a second matter is refused", ask(secondMatterId=shop)[0] == 404)
    clearer = f"{RESEARCH}/matters/{loom}/clearer-question"
    wording = {"text": "notice period how long", "secondMatterId": shop}
    check("also for a clearer wording", asha.call("POST", clearer, wording)[0] == 404)
    check("and nothing was started", asha.call("GET", f"{RESEARCH}/matters/{loom}/threads")[1]["threads"] == [])
    check("an admin turns it on", switch(True) == 204)
    check("and everyone is told", asha.call("GET", CORE + "/me")[1]["twoMatters"] is True)

    # Bilal can open the loom matter only.
    asha.call("PUT", f"{CORE}/matters/{loom}/members/{ids['bilal']}", {"role": "editor"})
    check("someone who can open only one is refused", ask(who=bilal, secondMatterId=shop)[0] == 404)
    code, first = ask(secondMatterId=shop)
    check("a question that reads both starts", code == 202, (code, first))
    got = answered(first)
    read = {s["matterId"] for s in got["sourcesRead"]}
    check("it read the files of both", read == {loom, shop}, got["sourcesRead"])
    check("and says so", got.get("secondMatterId") == shop, got)
    thread = first["threadId"]
    of_shop = next((s for s in got["sourcesRead"] if s["matterId"] == shop), {"passageId": "none"})
    passage = f"{RESEARCH}/matters/{shop}/file-passages/{of_shop['passageId']}"
    check("a source opens in the matter it is from", asha.call("GET", passage)[0] == 200)
    work = f"question:{first['questionId']}"

    def records(who):
        found = who.call("GET", f"{RESEARCH}/matters/{loom}/model-calls?work={work}")[1]
        return len([c for c in found["calls"] if c["work"].startswith(work)]) if isinstance(found, dict) else 0

    check("the record of its model calls is kept", records(asha) > 0)

    def closed(why):
        at = f"{RESEARCH}/threads/{thread}"
        seen = {
            "thread": bilal.call("GET", at)[0],
            "stream": bilal.call("GET", f"{RESEARCH}/questions/{first['questionId']}/events")[0],
            "pin": bilal.call("PUT", at + "/pin")[0],
            "ask in it": ask(who=bilal, thread=thread)[0],
            "read it in another": ask(who=bilal, readThreads=[thread])[0],
        }
        check(f"{why}: closed everywhere", set(seen.values()) == {404}, seen)
        listed = bilal.call("GET", f"{RESEARCH}/matters/{loom}/threads")[1]
        found = bilal.call("POST", f"{RESEARCH}/threads/search", {"query": "notice period"})[1]
        check(f"{why}: not listed or found", thread not in str(listed) + str(found), (listed, found))
        check(f"{why}: nor in the AI record", records(bilal) == 0)

    closed("a colleague on one matter")
    asha.call("PUT", f"{CORE}/matters/{shop}/members/{ids['bilal']}", {"role": "viewer"})
    check("on both, the colleague reads it", bilal.call("GET", f"{RESEARCH}/threads/{thread}")[0] == 200)
    reason = {"id": wall, "personId": ids["bilal"], "clientId": shop_client, "reason": "acted for the other side"}
    check("a wall goes up", admin.call("POST", CORE + "/ethical-walls", reason)[0] == 204)
    closed("behind a wall")
    check("the admin cannot open it either", admin.call("GET", f"{RESEARCH}/threads/{thread}")[0] == 404)

    code, again = ask("And for the shop?", thread=thread)
    check("the next question reads both by itself", code == 202 and answered(again).get("secondMatterId") == shop)
    task = {"id": str(uuid.uuid4()), "threadId": thread, "text": question, "confirmed": True}
    check("the agent stays out", asha.call("POST", f"{AGENTS}/matters/{loom}/tasks", task)[0] == 404)
    check("another thread cannot read it", ask(readThreads=[thread])[0] == 404)

    _, alone = ask()
    answered(alone)
    check(
        "a matter is added to a thread that began with one",
        ask(thread=alone["threadId"], secondMatterId=shop)[0] == 202,
    )
    check(
        "which closes it, earlier answers too", bilal.call("GET", f"{RESEARCH}/threads/{alone['threadId']}")[0] == 404
    )
    _, worked = ask()
    answered(worked)
    task = {"id": str(uuid.uuid4()), "threadId": worked["threadId"], "text": question, "confirmed": True}
    check(
        "the agent works in a thread of one matter", asha.call("POST", f"{AGENTS}/matters/{loom}/tasks", task)[0] == 202
    )
    check("which then takes no second one", ask(thread=worked["threadId"], secondMatterId=shop)[0] == 400)
    check("so a colleague can still read it", bilal.call("GET", f"{RESEARCH}/threads/{worked['threadId']}")[0] == 200)
    list(asha.stream(f"{AGENTS}/tasks/{task['id']}/events"))
    said = asha.call("GET", f"{CORE}/matters/{shop}/activity")[1]
    check("the second matter's log says it was read", "matter.read_with" in str(said) or "also read" in str(said), said)
    check("without naming the first", loom not in str(said) and "Loom sale" not in str(said))

    hold = str(uuid.uuid4())
    placed = admin.call(
        "POST", CORE + "/legal-holds", {"id": hold, "clientId": loom_client, "reason": "a court ordered it"}
    )
    check("a legal hold on the first client", placed[0] == 204, placed)
    check("keeps the second matter as well", asha.call("PUT", f"{CORE}/matters/{shop}/deletion")[0] == 409)
finally:
    admin.call("DELETE", f"{CORE}/ethical-walls/{wall}")
    check("switched off again", switch(False) == 204)
check("the thread can still be read", asha.call("GET", f"{RESEARCH}/threads/{thread}")[0] == 200)
check("and takes no new question", ask(thread=thread)[0] == 404)
finish()
