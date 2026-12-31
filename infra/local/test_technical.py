"""What an admin sees of questions and longer tasks, through the real gateway: figures, and not one word."""

import json
import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
ids = {p["email"].split("@")[0]: p["id"] for p in admin.call("GET", CORE + "/people")[1]["people"]}
name, secret = f"Technical {uuid.uuid4().hex[:8]}", "zebrafish"
_, client = asha.call("POST", CORE + "/clients", {"name": name + " client"})
_, matter = asha.call("POST", CORE + "/matters", {"clientId": client["id"], "name": name, "kind": "contract"})
files = f"{CORE}/matters/{matter['id']}/files"
add(asha, files, f"{secret}.pdf", typed_pdf(["Invented paper.", f"The notice period for the {secret} is sixty days."]))
wait("the file", lambda: all(f["status"] == "ready" for f in asha.call("GET", files)[1]["files"]) or None)

question, task = str(uuid.uuid4()), str(uuid.uuid4())
text = f"What is the notice period for the {secret} in our contract?"
code, _ = asha.call(
    "POST",
    f"{RESEARCH}/matters/{matter['id']}/questions",
    {"id": question, "text": text, "lookIn": "files", "confirmed": True},
)
check("a question is asked", code == 202, code)
check("and ends", any(e == "end" for e, _ in asha.stream(f"{RESEARCH}/questions/{question}/events")))
code, _ = asha.call("POST", f"{AGENTS}/matters/{matter['id']}/tasks", {"id": task, "text": text, "confirmed": True})
check("a longer task starts", code == 202, code)
check("and ends", bool(list(asha.stream(f"{AGENTS}/tasks/{task}/events"))))

questions, tasks, models = (
    RESEARCH + "/technical/questions",
    AGENTS + "/technical/tasks",
    RESEARCH + "/technical/models",
)
for person in (asha, bilal):
    check(
        "a lawyer cannot open the page",
        {person.call("GET", p)[0] for p in (questions, tasks, models)} == {404},
    )


def of(path, key, wanted, reader=admin):
    code, got = reader.call("GET", path)
    assert code == 200, (code, got)
    return got, next((x for x in got[key] if x["id"] == wanted), None)


page, q = of(questions, "questions", question)
check("an admin finds the question by its matter", q and q["matter"] == name and q["person"] == "asha@example.test", q)
check("with its state and time", q["state"] != "running" and q["finishedAt"] > q["at"], q)
check(
    "its tokens by stage and model",
    page["figures"] and q["stages"] and all(s["model"] and s["calls"] for s in q["stages"]),
    q,
)
check("a call without a price says so", all(s["unpriced"] == s["calls"] and not s["dollars"] for s in q["stages"]), q)
work, t = of(tasks, "tasks", task)
check("and the longer task, with its tools", t and t["tools"] and t["stages"] and t["turns"] > 0, t)
check("no word of the question, the answer or the file is there", secret not in json.dumps([page, work]))
record = asha.call("GET", f"{RESEARCH}/matters/{matter['id']}/model-calls?work=question:{question}")
check(
    "while the person who asked still opens the details",
    record[0] == 200 and len(record[1]["calls"]) == sum(s["calls"] for s in q["stages"]),
    record,
)
check(
    "an admin does not",
    admin.call("GET", f"{RESEARCH}/matters/{matter['id']}/model-calls?work=question:{question}")[0] == 404
    or not admin.call("GET", f"{RESEARCH}/matters/{matter['id']}/model-calls?work=question:{question}")[1]["calls"],
)
code, got = admin.call("GET", models)
check("the models are listed", code == 200 and any(m["job"] == "research_answer" and m["model"] for m in got["models"]))


# Nobody puts a wall against themself, so a second admin stands behind this one.
def make_admin(yes):
    return admin.call("PUT", f"{CORE}/people/{ids['bilal']}", {"name": "", "isAdmin": yes, "active": True})[0]


wall = str(uuid.uuid4())
check(
    "a wall is put against a second admin",
    admin.call(
        "POST",
        CORE + "/ethical-walls",
        {"id": wall, "personId": ids["bilal"], "matterId": matter["id"], "reason": "acted for the other side"},
    )[0]
    == 204,
)
try:
    check("who is one for a moment", make_admin(True) == 204)
    for path, key, wanted in ((questions, "questions", question), (tasks, "tasks", task)):
        whole, x = of(path, key, wanted, bilal)
        check(f"the matter has no name in {key}", x["restricted"] and name not in json.dumps(whole), x)
finally:
    check("and then no more", make_admin(False) == 204)
    check("the wall is lifted", admin.call("DELETE", f"{CORE}/ethical-walls/{wall}")[0] == 204)
finish()
