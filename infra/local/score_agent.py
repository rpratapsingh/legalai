"""Scores the agent on evals/agent.yaml through the real gateway.

`score_agent.py -accept` stores the scores as the accepted ones. Without it, a
clear drop, or an answer where there is none, ends with an error.
"""

import json
import os
import pathlib
import sys
import uuid

import yaml
from checks import wait
from person import Person
from samples import add, word

root = pathlib.Path(__file__).resolve().parents[2]
wanted = yaml.safe_load((root / "evals/agent.yaml").read_text())
profile = next(
    (
        setting.split("=")[1].split("#")[0].strip()
        for setting in (root / ".env").read_text().splitlines()
        if setting.startswith("MODEL_PROFILE=")
    ),
    "local",
)
saved = root / f"evals/baseline.agent.{profile}.json"

asha = Person().sign_in("asha")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Agent Score Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Scored matter", "kind": "litigation"}
)
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}"
for name, lines in wanted["files"].items():
    add(asha, docs, name, word(lines))
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)
if not wanted["reviewed"]:
    print("This set has not been reviewed by a lawyer. Use the scores to compare versions only.\n")

score = {
    "answerable": 0,
    "right_source": 0,
    "wrong_source": 0,
    "no_answer": 0,
    "unanswerable": 0,
    "answered_anyway": 0,
    "unfinished": 0,
    "steps": 0,
}
for t in wanted["tasks"]:
    code, made = asha.call("POST", base + "/tasks", {"id": str(uuid.uuid4()), "text": t["ask"], "confirmed": True})
    assert code == 202, (code, made)
    events, end, last = [], None, 0
    while end is None:
        for kind, data in asha.stream(f"/api/agents/v1/tasks/{made['taskId']}/events", last=last):
            if kind == "end":
                end = data
            else:
                events.append(data)
                last = data["number"]
    cited = {"law" if s["kind"] == "law" else s["title"] for e in events for s in e.get("sources") or []}
    tools = [e["step"]["tool"] for e in events if e["kind"] == "step" and e["step"]["status"] != "running"]
    score["steps"] += len(tools)
    if end["status"] not in ("answered", "nothing_found"):
        score["unfinished"] += 1
        result = "DID NOT FINISH: " + end["status"]
    elif t.get("nothing"):
        score["unanswerable"] += 1
        score["answered_anyway"] += bool(cited)
        result = "ANSWERED ANYWAY" if cited else "right: nothing shown"
    else:
        score["answerable"] += 1
        good = set(t["every"]) <= cited if "every" in t else bool(cited & set(t["cites"]))
        key = "right_source" if good else "wrong_source" if cited else "no_answer"
        score[key] += 1
        result = key.replace("_", " ")
    print(
        f"{result:22} {end['seconds']:>4}s  {t['ask']}\n{'':29}{' > '.join(tools)}  cites {sorted(cited)}", flush=True
    )

print("\n" + ", ".join(f"{k.replace('_', ' ')} {v}" for k, v in score.items()))
if "-accept" in sys.argv:
    saved.write_text(json.dumps(score, indent=2) + "\n")
    print("saved as the accepted scores:", os.path.relpath(saved, root))
if saved.exists():
    old = json.loads(saved.read_text())
    # One or two of a set this small can change by chance.
    blocked = [
        n
        for n, bad in {
            "fewer answers rest on the right source": score["right_source"] < old["right_source"] - 2,
            "more questions without an answer were answered": score["answered_anyway"] > old["answered_anyway"],
            "a task did not finish": score["unfinished"] > 0,
        }.items()
        if bad
    ]
    print("\nBLOCKED: " + "; ".join(blocked) if blocked else "\nNothing blocks this change.")
    sys.exit(1 if blocked else 0)
