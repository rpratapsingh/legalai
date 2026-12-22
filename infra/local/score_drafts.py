"""Scores drafts on evals/drafts.yaml through the real gateway.

`score_drafts.py -accept` stores the scores as the accepted ones. A wrong fact that
carries no mark always ends with an error, and so does a clear drop in what is
filled in. Freely written paragraphs are counted apart: only a strong model can
tell that a file was misread. A local score shows whether the checks hold, not how good drafts are.
"""

import json
import pathlib
import re
import sys
import uuid

import yaml

from checks import wait
from person import Person
from samples import add, word

root = pathlib.Path(__file__).resolve().parents[2]
SET = yaml.safe_load((root / "evals/drafts.yaml").read_text())
saved = root / "evals/baseline.drafts.local.json"
flat = lambda s: " ".join(re.sub(r"[^\w,./]+", " ", str(s).lower()).split()).strip(" .,")
holds = lambda text, want: all(any(flat(w) in flat(text) for w in one.split("|")) for one in map(str, want))


def filled(line, text):
    """What stands in each gap of a template's line. An open gap keeps its [[name]]."""
    parts = re.split(r"\[\[(.+?)\]\]", line)
    found = re.fullmatch("".join(re.escape(p) if n % 2 == 0 else "(.*?)" for n, p in enumerate(parts)), text, re.S)
    return dict(zip(parts[1::2], found.groups(), strict=False)) if found else {}


asha = Person().sign_in("asha")
template = next(
    v for v in asha.call("GET", f"/api/core/v1/library/{SET['template']}")[1]["versions"] if v["state"] == "approved"
)["sections"]
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Draft Score Client"})
work = []
for c in SET["cases"]:
    _, project = asha.call(
        "POST",
        "/api/core/v1/projects",
        {"clientId": client["id"], "name": c["name"].capitalize(), "kind": "litigation"},
    )
    docs = f"/api/core/v1/projects/{project['id']}/documents"
    for name, lines in c["files"].items():
        add(asha, docs, name, word([line if isinstance(line, str) else str(line) for line in lines]))
    work.append((c, project["id"], docs))
if not SET["reviewed"]:
    print("This set has not been reviewed by a lawyer. Use the scores to compare versions only.\n")
score = {
    k: 0
    for k in (
        "known",
        "right",
        "right_marked",
        "left_open",
        "unknown",
        "kept_open",
        "wrong",
        "wrong_unmarked",
        "misread",
        "background",
        "background_right",
    )
}
for c, project, docs in work:
    wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)
    draft = str(uuid.uuid4())
    path = f"/api/agents/v1/drafts/{draft}"
    code, _ = asha.call(
        "POST",
        f"/api/agents/v1/projects/{project}/drafts",
        {"id": draft, "title": "Notice", "templateId": SET["template"]},
    )
    assert code == 204, code
    d = asha.call("GET", path)[1]
    outline = [{"id": s["id"], "heading": s["heading"], "ask": ""} for s in d["sections"]] + [
        {"id": str(uuid.uuid4()), "heading": "Background", "ask": SET["background"]}
    ]
    assert asha.call("PUT", path + "/outline", {"sections": outline})[0] == 204
    assert asha.call("POST", path + "/write", {"id": str(uuid.uuid4())})[0] == 202
    d = wait(c["name"], lambda: (d := asha.call("GET", path)[1]) and not d["working"] and d or None, 600)
    print(c["name"])
    seen = {}
    for t, s in zip(template, d["sections"], strict=False):
        lines = [line for line in t["text"].split("\n") if "[[" in line]
        for b in s["blocks"]:
            for line in lines:
                seen.update({k: (v, b) for k, v in filled(line, b["text"]).items()})
    for gap, want in c["gaps"].items():
        text, b = seen.get(gap, (f"[[{gap}]]", {"kind": "check"}))
        is_open = "[[" in text
        bad = not is_open and (not want or not holds(text, want) or any(flat(n) in flat(text) for n in c["never"]))
        if want:
            score["known"] += 1
            score["right"] += not is_open and not bad
            score["right_marked"] += not is_open and not bad and b["kind"] == "check"
            score["left_open"] += is_open
        else:
            score["unknown"] += 1
            score["kept_open"] += is_open
        score["wrong"] += bad
        score["wrong_unmarked"] += bad and b["kind"] != "check"
        mark = "WRONG" if bad else "right" if not is_open else "open" if want else "right"
        print(
            f"  {mark:6}{gap}: {'left open' if is_open else repr(text[:90])}"
            + (f", want {want or 'left open'}" if bad or is_open and want else "")
            + (
                ""
                if is_open
                else ", no mark on it"
                if bad and b["kind"] != "check"
                else f", marked: {b['note']}"
                if b["kind"] == "check"
                else ""
            )
        )
    own = d["sections"][-1]["blocks"]
    if c["background"]:
        score["background"] += 1
        score["background_right"] += any(b["kind"] == "sourced" and holds(b["text"], c["background"]) for b in own)
    for b in own:
        bad = b["kind"] != "check" and any(flat(n) in flat(b["text"]) for n in c["never"])
        score["misread"] += bad
        print(f"  {'WRONG' if bad else '':6}background, {b['kind']}: {b['text'][:130]!r}")
print(
    f"\nfacts in the files: {score['right']} of {score['known']} filled in rightly ({score['right_marked']} marked to check), {score['left_open']} left open\nfacts not in the files: {score['kept_open']} of {score['unknown']} left open\nwrong: {score['wrong']}, of them without a mark: {score['wrong_unmarked']} (must be 0)\nfree paragraphs that misread a file: {score['misread']}\nbackground from the right letter: {score['background_right']} of {score['background']}"
)
if "-accept" in sys.argv:
    saved.write_text(json.dumps(score, indent=2) + "\n")
stop = []
if score["wrong_unmarked"]:
    stop.append("a wrong fact carries no mark")
if saved.exists():
    old = json.loads(saved.read_text())
    if score["right"] / max(score["known"], 1) < old["right"] / max(old["known"], 1) - 0.1:
        stop.append("clearly fewer gaps are filled in")
    if score["wrong"] > old["wrong"] + 2 or score["misread"] > old["misread"] + 1:  # a small model varies
        stop.append("more facts are wrong")
print("BLOCKED: " + "; ".join(stop) if stop else "Nothing blocks this change.")
sys.exit(bool(stop))
