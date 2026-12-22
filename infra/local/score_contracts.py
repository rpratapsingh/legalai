"""Scores contract reviews on evals/contracts.yaml through the real gateway.

A local score shows whether the checks hold. It is no measure of the product.
"""

import pathlib
import sys
import uuid

import yaml

from checks import wait
from person import Person
from samples import add, word

SET = yaml.safe_load((pathlib.Path(__file__).parents[2] / "evals/contracts.yaml").read_text())
asha = Person().sign_in("asha")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Contract Score Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Scored contracts", "kind": "contract"}
)
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}/contracts"
for c in SET["contracts"]:
    add(asha, docs, c["name"] + ".docx", word([line if isinstance(line, str) else str(line) for line in c["text"]]))
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)
files = {d["name"]: d["id"] for d in asha.call("GET", docs)[1]["documents"]}
reviews = {}
for c in SET["contracts"]:
    reviews[c["name"]] = str(uuid.uuid4())
    code, _ = asha.call(
        "POST",
        base,
        {"id": reviews[c["name"]], "documentId": files[c["name"] + ".docx"], "playbookId": SET["playbook"]},
    )
    assert code == 202, code
right = unclear = wrong = false_fits = total = 0
for c in SET["contracts"]:
    path = f"/api/agents/v1/contracts/{reviews[c['name']]}"
    r = wait(c["name"], lambda: (r := asha.call("GET", path)[1]) and not r["working"] and r or None, 600)
    print(c["name"])
    for x in r["rules"]:
        want, total = c["want"][x["topic"]], total + 1
        mark = "right" if x["status"] in want else "unclear" if x["status"] == "unclear" else "WRONG"
        right, unclear, wrong = right + (mark == "right"), unclear + (mark == "unclear"), wrong + (mark == "WRONG")
        false_fits += x["status"] == "fits" and "fits" not in want
        e = x.get("edit")
        print(
            f"  {mark:8}{x['topic']}: {x['status']}, want {' or '.join(want)}. {x['reason'][:100]}"
            + (f"\n          edit: {e['old'][:90]!r} -> {e['new'][:90]!r}" if e else "")
        )
print(f"right {right}, unclear {unclear}, wrong {wrong} of {total}; wrong fits {false_fits} (must be 0)")
sys.exit(bool(false_fits))
