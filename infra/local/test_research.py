"""Asks questions through the real gateway, search, model and database.

With the small local model this proves behaviour, not legal quality.
"""

import sys
import uuid

from person import Person

failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"))


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Flow Test Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Cheque case", "kind": "litigation"}
)
base = f"/api/research/v1/projects/{project['id']}"


def ask(text, **extra):
    code, started = asha.call("POST", base + "/questions", {"id": str(uuid.uuid4()), "text": text, **extra})
    if code != 202:
        return code, None, [], {}
    path = f"/api/research/v1/questions/{started['questionId']}/events"
    events = list(asha.stream(path))
    return started, path, [d for e, d in events if e == "paragraph"], next((d for e, d in events if e == "end"), {})


started, path, paragraphs, end = ask("What must be proved for dishonour of a cheque under section 138?")
check("the answer finishes", end.get("status") in ("answered", "nothing_found"), end)
check("every paragraph shown has a source", all(p["sources"] for p in paragraphs), paragraphs)
for p in paragraphs:
    s = p["sources"][0]
    print(
        f"        {p['text'][:150]}\n          {s['title'][:60]}, {s['citations'][0]}, para {s['paragraph']}, page {s['page']}"
    )
laws = [s for p in paragraphs for s in p["sources"] if s["kind"] == "law"]
check(
    "every judgment says whether its later treatment was checked",
    all("checked" in s.get("later", {}) for s in laws),
    laws,
)
for s in laws[:1]:
    code, view = asha.call("GET", f"/api/research/v1/passages/{s['passageId']}")
    later = view["later"] if code == 200 else {}
    check(
        "the source and its panel agree on later treatment",
        code == 200
        and (later["judgmentsChecked"] > 0) == s["later"]["checked"]
        and bool(later["events"]) == ("kind" in s["later"]),
        (s["later"], later),
    )
    check(
        "nothing unreviewed is shown as certain",
        all(e["confirmed"] is False for e in later.get("events", []) if not e["confirmed"])
        and s["later"].get("confirmed") is not True
        or any(e["confirmed"] for e in later["events"]),
        later,
    )
if paragraphs:
    again = [d for e, d in asha.stream(path, last=len(paragraphs)) if e == "paragraph"]
    check("reconnecting repeats nothing", again == [], again)
code, thread = asha.call("GET", f"/api/research/v1/threads/{started['threadId']}")
check(
    "the thread is saved",
    code == 200 and len(thread["questions"]) == 1 and len(thread["questions"][0]["paragraphs"]) == len(paragraphs),
    (code, thread),
)
check(
    "a colleague cannot see the thread", bilal.call("GET", f"/api/research/v1/threads/{started['threadId']}")[0] == 404
)
check(
    "a colleague cannot ask here",
    bilal.call("POST", base + "/questions", {"id": str(uuid.uuid4()), "text": "hello"})[0] == 404,
)
code, notes = asha.call("POST", "/api/research/v1/section-notes", {"text": "Is section 420 IPC bailable?"})
check(
    "a section of the old code is looked up, or said not to be",
    code == 200 and notes["checked"] == bool(notes["notes"]),
    (code, notes),
)
check(
    "only people who signed in can look sections up",
    Person().call("POST", "/api/research/v1/section-notes", {"text": "x"})[0] == 401,
)
check(
    "an image request is refused", ask("Generate an image of a courtroom", confirmed=True)[3].get("status") == "refused"
)
check("no session is refused", Person().call("GET", base + "/threads")[0] == 401)

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
