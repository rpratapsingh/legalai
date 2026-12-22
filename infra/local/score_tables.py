"""Scores review tables on evals/tables.yaml through the real gateway.

`score_tables.py -accept` stores the scores as the accepted ones. A wrong answer
shown as found always ends with an error, and so does a clear drop in what is
found. A local score shows whether the checks hold, not how good the answers are.
"""

import json
import pathlib
import sys
import uuid

import yaml

from checks import wait
from person import Person
from samples import add, word

root = pathlib.Path(__file__).resolve().parents[2]
SET = yaml.safe_load((root / "evals/tables.yaml").read_text())
saved = root / "evals/baseline.tables.local.json"
asha = Person().sign_in("asha")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Table Score Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Scored table", "kind": "litigation"}
)
docs, table = f"/api/core/v1/projects/{project['id']}/documents", str(uuid.uuid4())
for name, f in SET["files"].items():
    add(
        asha,
        docs,
        name,
        word([line if isinstance(line, str) else ": ".join(map(str, *line.items())) for line in f["text"]]),
    )
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)
assert (
    asha.call(
        "POST",
        f"/api/agents/v1/projects/{project['id']}/tables",
        {"id": table, "title": "Scored", "columns": SET["columns"]},
    )[0]
    == 202
)
t = wait(
    "the table",
    lambda: (t := asha.call("GET", f"/api/agents/v1/tables/{table}")[1]) and not t["working"] and t or None,
    600,
)
files, titles = {r["documentId"]: r["name"] for r in t["rows"]}, {c["id"]: c["title"] for c in t["columns"]}
if not SET["reviewed"]:
    print("This set has not been reviewed by a lawyer. Use the scores to compare versions only.\n")
score = {
    k: 0 for k in ("answerable", "right", "right_marked", "missed", "silent", "kept_empty", "wrong", "wrong_unmarked")
}
for c in sorted(t["cells"], key=lambda c: (files[c["documentId"]], titles[c["columnId"]])):
    name, title = files[c["documentId"]], titles[c["columnId"]]
    want, said = SET["files"][name]["want"][title], [a for a in c["answer"].split("\n") if a]
    lower = [a.lower() for a in said]
    right = bool(said) and any(w.lower() in lower for w in want) and (len(said) == 1 or c["status"] == "check")
    bad, marked = bool(said) and not right, c["status"] == "check"
    score["answerable" if want else "silent"] += 1
    score["right"] += right
    score["right_marked"] += right and marked
    score["missed"] += bool(want) and not said
    score["kept_empty"] += not want and not said
    score["wrong"] += bad
    score["wrong_unmarked"] += bad and not marked
    print(
        f"  {'WRONG' if bad else 'right' if right or not want else 'missed':7}{name}, {title}: {c['status']} {', '.join(said) or '-'}"
        + (f", want {want or 'nothing'}" if bad or want and not said else "")
        + (", no mark on it" if bad and not marked else "")
    )
print(
    f"\nanswers in the files: {score['right']} of {score['answerable']} right ({score['right_marked']} marked to check), {score['missed']} missed\nanswers not in the files: {score['kept_empty']} of {score['silent']} left empty\nwrong: {score['wrong']}, of them without a mark: {score['wrong_unmarked']} (must be 0)"
)
if "-accept" in sys.argv:
    saved.write_text(json.dumps(score, indent=2) + "\n")
stop = ["a wrong answer carries no mark"] if score["wrong_unmarked"] else []
if saved.exists():
    old = json.loads(saved.read_text())
    if score["right"] < old["right"] - 2:  # a small model varies
        stop.append("clearly fewer answers are right")
    if score["wrong"] > old["wrong"] + 2:
        stop.append("more answers are wrong")
print("BLOCKED: " + "; ".join(stop) if stop else "Nothing blocks this change.")
sys.exit(bool(stop))
