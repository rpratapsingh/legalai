"""Asks questions whose answer needs a paper and the one that changes it
(evals/related.yaml), through the real gateway: first while nothing joins the two,
then after a lawyer joined them as related files.

It ends with an error when joining them makes the answers worse, or when an old figure
is then shown without a warning. `score_related.py -after` asks only once they are joined.
"""

import pathlib
import re
import sys
import uuid

import yaml

from checks import keep, wait
from person import Person
from samples import add, word

SET = yaml.safe_load((pathlib.Path(__file__).resolve().parents[2] / "evals/related.yaml").read_text())
flat = lambda s: " ".join(re.sub(r"[^\w,.%]+", " ", str(s).lower()).split())
has = lambda text, words: any(flat(w) in flat(text) for w in words)
asha, admin = Person().sign_in("asha"), Person().sign_in("admin")
was_on = admin.call("GET", "/api/core/v1/automatic-work")[1]["on"]
admin.call("PUT", "/api/core/v1/automatic-work", {"on": False})  # or it would join them too early
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Related Score Client"})
_, matter = asha.call(
    "POST", "/api/core/v1/matters", {"clientId": client["id"], "name": "Related papers", "kind": "litigation"}
)
docs, research, agents = (f"/api/{s}/v1/matters/{matter['id']}" for s in ("core", "research", "agents"))
docs += "/files"
changed = {r["from"] for r in SET["relations"]}


def ask(question):
    code, started = asha.call(
        "POST",
        research + "/questions",
        {
            "id": str(uuid.uuid4()),
            "text": question["ask"],
            "lookIn": question.get("look_in", "files"),
            "confirmed": True,
        },
    )
    assert code == 202, (code, started)
    list(asha.stream(f"/api/research/v1/questions/{started['questionId']}/events"))
    shown = asha.call("GET", f"/api/research/v1/threads/{started['threadId']}")[1]["questions"][-1]["paragraphs"]
    text = " ".join(p["text"] for p in shown)
    cited = {s["title"] for p in shown for s in p["sources"]}
    result = (
        "right" if has(text, question["want"]) else "OLD" if has(text, question["old"]) else "off" if shown else "none"
    )
    print(
        f"  {result:6} {question['ask']}{' (with the law)' if 'look_in' in question else ''}\n         {text[:200]!r} {sorted(cited)}",
        flush=True,
    )
    keep(asha, matter["id"], question["ask"], result, shown)
    for p in shown:
        if p.get("warning"):
            print("         warning: " + p["warning"])
    plain = [p for p in shown if not p.get("warning") and has(p["text"], question["old"])]
    return result, bool(cited & changed), result == "OLD" and bool(plain)


def round_of(name):
    print(name)
    results = [ask(q) for q in SET["questions"]]
    count = lambda what: sum(r == what for r, _, _ in results)
    print(
        f"  right {count('right')} of {len(results)}, only the old one {count('OLD')} ({sum(p for _, _, p in results)} without a warning), cites the change {sum(c for _, c, _ in results)}\n"
    )
    return count("right"), count("OLD"), sum(p for _, _, p in results)


try:
    for name, lines in SET["files"].items():
        add(asha, docs, name, word(lines))
    files = wait(
        "the files",
        lambda: (f := asha.call("GET", docs)[1]["files"]) and all(d["status"] == "ready" for d in f) and f or None,
    )
    ids = {f["name"]: f["id"] for f in files}
    if not SET["reviewed"]:
        print("This set has not been reviewed by a lawyer. Use the scores to compare versions only.\n")
    before = None if "-after" in sys.argv else round_of("before the papers are joined")
    for r in SET["relations"]:
        said = {"id": str(uuid.uuid4()), "fromFile": ids[r["from"]], "toFile": ids[r["to"]], "kind": r["kind"]}
        assert asha.call("POST", agents + "/file-relations", said)[0] == 204
    after = round_of("after")
finally:
    admin.call("PUT", "/api/core/v1/automatic-work", {"on": was_on})
worse = after[2] > 0 or before is not None and (after[0] < before[0] or after[1] > before[1])
print(
    "BLOCKED: joining related papers made the answers worse, or an old figure has no warning"
    if worse
    else "Nothing blocks this change."
)
sys.exit(worse)
