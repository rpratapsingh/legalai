"""A plan to approve, the other side's view, and the second reader, through the real gateway.

Nothing starts before the plan is approved. With MUST_PROPOSE=1 the model is the
played one, so what it writes is known; a small local model may find nothing.
"""

import os
import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
played = bool(os.environ.get("MUST_PROPOSE"))
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Plan Test Client"})
_, matter = asha.call(
    "POST",
    "/api/core/v1/matters",
    {"clientId": client["id"], "name": "Loom plan", "kind": "litigation"},
)
files, base = (
    f"/api/core/v1/matters/{matter['id']}/files",
    f"/api/agents/v1/matters/{matter['id']}",
)
add(
    asha,
    files,
    "warranty.pdf",
    typed_pdf(["Invented paper.", "The warranty for the loom runs for eighteen months."]),
)
wait(
    "the file",
    lambda: all(f["status"] == "ready" for f in asha.call("GET", files)[1]["files"]) or None,
)

rules, rule = "/api/core/v1/review-rules", str(uuid.uuid4())
words = "Evidence before conclusions, plan test"
for left in admin.call("GET", rules)[1]["rules"]:
    if left["text"] == words:  # a run that was cut short
        admin.call("DELETE", f"{rules}/{left['id']}")
check(
    "a lawyer cannot make a review rule",
    asha.call("POST", rules, {"id": rule, "text": words})[0] == 404,
)
check("an admin can", admin.call("POST", rules, {"id": rule, "text": words})[0] == 204)

question = "How long does the warranty for the loom in our case run?"


def start(text=question, **more):
    code, made = asha.call(
        "POST",
        base + "/tasks",
        {"id": str(uuid.uuid4()), "text": text, "confirmed": True, **more},
    )
    check("the work starts", code == 202, (code, made))
    return made


def saved(made):
    return asha.call("GET", f"{base}/threads/{made['threadId']}/tasks")[1]["tasks"][-1]


def kinds(task):
    return [e["kind"] for e in task["events"]]


def plan(made, number):
    """Waits for the plan of this number, counted from one."""

    def shown():
        task = saved(made)
        all_plans = [e["proposedPlan"] for e in task["events"] if e["kind"] == "proposed_plan"]
        return (task, all_plans[-1]) if task["status"] == "waiting" and len(all_plans) == number else None

    return wait(f"plan {number}", shown)


def end(made):
    seen = list(asha.stream(f"/api/agents/v1/tasks/{made['taskId']}/events"))
    return seen[-1][1]["status"], saved(made)


made = start(planFirst=True)
task, first = plan(made, 1)
at = f"/api/agents/v1/tasks/{made['taskId']}/plan"
check("nothing but the plan happened", kinds(task) == ["proposed_plan"], kinds(task))
check(
    "every check of the plan passed",
    first["checks"] and all(c["ok"] for c in first["checks"]),
    first["checks"],
)
check("the plan shows the firm's rule", words in first["rules"], first["rules"])
waiting = asha.call("GET", "/api/agents/v1/waiting")[1]
check("the plan is among what waits", "A plan waits for you" in str(waiting), waiting)
approve = {"planId": first["id"], "how": "approve"}
check(
    "a colleague outside the matter cannot decide",
    bilal.call("POST", at, approve)[0] == 404,
)
check(
    "a change needs words",
    asha.call("POST", at, {"planId": first["id"], "how": "change"})[0] == 400,
)
change = {"planId": first["id"], "how": "change", "text": "Read the warranty first."}
check("the lawyer asks for a change", asha.call("POST", at, change)[0] == 202)
_, second = plan(made, 2)
check("the old plan cannot be approved any more", asha.call("POST", at, approve)[0] == 404)
check(
    "the new plan can",
    asha.call("POST", at, {"planId": second["id"], "how": "approve"})[0] == 202,
)
status, task = end(made)
check(
    "the work ran after that",
    "step" in kinds(task) or status == "nothing_found",
    (status, kinds(task)),
)
if played:
    check(
        "the change is in the new plan",
        "Read the warranty first." in str(second["steps"]),
        second["steps"],
    )
    readings = [e["secondReading"]["state"] for e in task["events"] if e["kind"] == "second_reading"]
    check(
        "a second reader read it",
        status == "answered" and readings == ["writing", "reading", "done"],
        readings,
    )
    order = kinds(task)
    check(
        "the answer came after the second reading",
        order.index("paragraph") > order.index("second_reading"),
        order,
    )

made = start(planFirst=True)
_, only = plan(made, 1)
at = f"/api/agents/v1/tasks/{made['taskId']}/plan"
check(
    "a plan can be rejected",
    asha.call("POST", at, {"planId": only["id"], "how": "reject"})[0] == 202,
)
status, task = end(made)
check(
    "then nothing is done",
    status == "stopped" and kinds(task) == ["proposed_plan", "plan_decision"],
    (status, kinds(task)),
)

made = start("Mind the first point: " + question)
status, task = end(made)
if played:
    last = [e["secondReading"] for e in task["events"] if e["kind"] == "second_reading"][-1]
    texts = [e["text"] for e in task["events"] if e["kind"] == "paragraph"]
    check(
        "the second reader repairs a point",
        last["repaired"] == 1 and "On a second reading" in texts[0],
        (last, texts),
    )

made = start(kind="counterview")
status, task = end(made)
points = [e for e in task["events"] if e["kind"] == "counterpoint"]
check(
    "it is kept as a counterview",
    task["kind"] == "counterview" and "paragraph" not in kinds(task),
    task,
)
check("every point has a source", all(p["sources"] for p in points), points)
check(
    "so has every reply",
    all(p["counterpoint"].get("reply", {"sources": [1]})["sources"] for p in points),
    points,
)
if played:
    check(
        "a point has a strength and a reply",
        points and points[0]["counterpoint"].get("reply"),
        (status, points),
    )

check("the admin takes the rule away", admin.call("DELETE", f"{rules}/{rule}")[0] == 204)
finish()
