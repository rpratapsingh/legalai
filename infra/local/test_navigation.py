"""Finding your way, through the real gateway: one search, my threads and their pins, a
question of law without a matter, the bell, and signing out everywhere.
"""

import uuid

from checks import check, finish, wait
from person import Person

CORE, RESEARCH, AGENTS = "/api/core/v1", "/api/research/v1", "/api/agents/v1"
new = lambda: str(uuid.uuid4())
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
word = "Tamwick" + new()[:6]  # in no other matter of this computer
_, client = asha.call("POST", CORE + "/clients", {"name": f"{word} Looms"})
_, matter = asha.call(
    "POST", CORE + "/matters", {"clientId": client["id"], "name": "Notice to quit", "kind": "litigation"}
)
MATTER = f"{RESEARCH}/matters/{matter['id']}"


def found(who, words):
    """The IDs of the matters and of the threads."""
    a, b = (
        who.call("POST", CORE + "/search", {"query": words}),
        who.call("POST", RESEARCH + "/threads/search", {"query": words}),
    )
    assert (a[0], b[0]) == (200, 200), (a, b)
    return [m["id"] for m in a[1]["matters"]], [t["id"] for t in b[1]["threads"]]


check("a matter is found by its client and its name", found(asha, f"notice {word.lower()}")[0] == [matter["id"]])
check("nobody outside it finds it, an admin neither", (found(bilal, word), found(admin, word)) == (([], []), ([], [])))

ask = {"id": new(), "text": f"Was the {word} notice in time?", "confirmed": True, "lookIn": "law"}
code, asked = asha.call("POST", MATTER + "/questions", ask)
check("a question in the matter", code == 202, (code, asked))
list(asha.stream(f"{RESEARCH}/questions/{asked['questionId']}/events"))
of_matter = asked["threadId"]

ask = {"id": new(), "text": f"What does section 138 say about a notice? {word}", "confirmed": True}
code, asked = asha.call("POST", RESEARCH + "/questions", ask)
check("a question of law without a matter", code == 202, (code, asked))
ending = list(asha.stream(f"{RESEARCH}/questions/{asked['questionId']}/events"))[-1]
check(
    f"it comes to an end: {ending[1].get('status')}", ending[1].get("status") in ("answered", "nothing_found"), ending
)
own = asked["threadId"]
code, thread = asha.call("GET", f"{RESEARCH}/threads/{own}")
q = thread["questions"][0]
kinds = {s["kind"] for s in q["sourcesRead"]}
check("it read the law and nothing else", "matterId" not in thread and q["lookIn"] == "law" and "file" not in kinds, q)

missing = bilal.call("GET", f"{RESEARCH}/threads/{new()}")
for name, who in (("a colleague", bilal), ("an admin", admin)):
    answers = [
        who.call("GET", f"{RESEARCH}/threads/{own}")[0],
        who.call("GET", f"{RESEARCH}/questions/{asked['questionId']}/events")[0],
        who.call("PUT", f"{RESEARCH}/threads/{own}/pin")[0],
        who.call("DELETE", f"{RESEARCH}/threads/{own}")[0],
        who.call("POST", RESEARCH + "/questions", {"id": new(), "text": "And then?", "threadId": own})[0],
    ]
    check(f"{name} is told it does not exist", answers == [404] * 5 and missing[0] == 404, answers)
check("only its author finds it", set(found(asha, word)[1]) == {own, of_matter} and found(bilal, word)[1] == [])
log = str(admin.call("GET", CORE + "/activity")[1])
check("the activity log does not repeat a question", "section 138" not in log and "notice in time" not in log)

mine = lambda who: [(t["id"], t["pinned"]) for t in who.call("GET", RESEARCH + "/threads")[1]["threads"]]
pin = f"{RESEARCH}/threads/{of_matter}/pin"
check("a thread is pinned", asha.call("PUT", pin)[0] == 204 and mine(asha)[0] == (of_matter, True), mine(asha)[:2])
bilal_id = bilal.call("GET", CORE + "/me")[1]["id"]
asha.call("PUT", f"{CORE}/matters/{matter['id']}/members/{bilal_id}", {"role": "editor"})
check("a colleague on the matter finds it", found(bilal, word) == ([matter["id"]], [of_matter]))
check("and it is not pinned or listed for them", of_matter not in dict(mine(bilal)))

_, task = asha.call(
    "POST", f"{AGENTS}/matters/{matter['id']}/tasks", {"id": new(), "text": "List the files.", "confirmed": True}
)
list(asha.stream(f"{AGENTS}/tasks/{task['taskId']}/events"))
news = lambda who: who.call("GET", AGENTS + "/waiting")[1]
line = wait("the news", lambda: next((n for n in news(asha)["news"] if n["id"] == task["threadId"]), None), 30)
check("finished work is news", line["kind"] == "task" and line["at"] > news(asha)["seenUntil"], line)
check("for who started it only", all(n["id"] != task["threadId"] for n in news(bilal)["news"]))
code, _ = asha.call("POST", AGENTS + "/waiting/seen", {"until": line["at"]})
check("once seen it is old", code == 204 and news(asha)["seenUntil"] >= line["at"], news(asha)["seenUntil"])

code, page = asha.call("GET", CORE + "/auth/password")
check("the local login has no page for a password", (code, page) == (200, {"page": False}), (code, page))
check("a visitor learns nothing there", Person().call("GET", CORE + "/auth/password")[0] == 401)

check("its author deletes it", asha.call("DELETE", f"{RESEARCH}/threads/{own}")[0] == 204)
check("and it is gone", asha.call("GET", f"{RESEARCH}/threads/{own}")[0] == 404 and own not in dict(mine(asha)))
check("a thread of a matter is not deleted this way", asha.call("DELETE", f"{RESEARCH}/threads/{of_matter}")[0] == 404)

elsewhere = Person().sign_in("asha")
check("signing out everywhere", asha.call("DELETE", CORE + "/sessions")[0] == 204)
ended = lambda who: True if who.call("GET", CORE + "/me")[0] == 401 else None
wait("both sessions to end", lambda: ended(asha) and ended(elsewhere), 20)
check("ends every session of theirs", True)
check("and nobody else's", bilal.call("GET", CORE + "/me")[0] == 200)

finish()
