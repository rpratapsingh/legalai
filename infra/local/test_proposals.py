"""The agent proposes a draft and a contract review, and only a click makes them.

A small local model may choose badly, so without MUST_PROPOSE=1 a missing proposal
is only reported. Whatever is proposed must hold up in any case.
"""

import os
import sys
import uuid

from checks import check, failures, wait
from person import Person
from samples import add, word

new = lambda: str(uuid.uuid4())
asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Proposal Test Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Loom supply", "kind": "contract"}
)
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}"
add(
    asha,
    docs,
    "supply agreement.docx",
    word(
        [
            "Invented supply agreement between Example Textiles (buyer) and Sample Looms (supplier).",
            "1. The supplier's total liability is limited to Rs. 5,000 in any year.",
        ]
    ),
)
wait("the file", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)
ASKS = {
    "draft": "Draft a notice to the tenant for the unpaid rent.",
    "contract": "Check the supply agreement against our playbook for the buyer.",
}
threads = {}
for kind, text in ASKS.items():
    code, made = asha.call("POST", base + "/tasks", {"id": new(), "text": text})
    check(f"the request for a {kind} is taken", code == 202, (code, made))
    threads[kind] = made["threadId"]
WHERE = {"draft": ("/drafts", "drafts"), "contract": ("/contracts", "reviews")}
for kind, thread in threads.items():
    task = wait(
        "the agent",
        lambda: (
            (t := asha.call("GET", f"{base}/threads/{thread}/tasks")[1]["tasks"][0])["status"] not in ("working",)
            and t
            or None
        ),
        420,
    )
    cards = [e[kind] for e in task["events"] if e["kind"] == kind]
    print(
        f"        {kind}: {task['status']}, {[e['step']['tool'] for e in task['events'] if e['kind'] == 'step']}, {cards}"
    )
    path, name = WHERE[kind]
    check(f"no {kind} exists before the click", asha.call("GET", base + path)[1][name] == [])
    if not cards:
        if os.environ.get("MUST_PROPOSE"):
            check(f"a {kind} was proposed", False, task["status"])
        else:
            print(f"        the model proposed no {kind}")
        continue
    card = cards[0]
    body = (
        {"id": card["id"], "title": card["title"], "templateId": card["templateId"]}
        if kind == "draft"
        else {"id": card["id"], "documentId": card["file"]["id"], "playbookId": card["playbookId"]}
    )
    check(f"a colleague cannot make the {kind}", bilal.call("POST", base + path, body)[0] == 404)
    check(
        f"a click makes the {kind}",
        asha.call("POST", base + path, body)[0] in (202, 204)
        and asha.call("GET", f"/api/agents/v1{path}/{card['id']}")[0] == 200,
    )
sys.exit(bool(failures))
