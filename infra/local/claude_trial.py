"""Judges legalAI's answers with Claude before Bedrock is ready, within a set sum.

    python3 claude_trial.py try     three questions, which show what the rest will cost
    python3 claude_trial.py run     the rest, set by set, as far as the money goes
    python3 claude_trial.py page    both models' answers side by side, in data/claude-trial
    python3 claude_trial.py spent   what was spent

It needs `MODEL_PROFILE=claude-trial make dev`. With the local profile, `run` keeps the
local model's answers, which cost nothing, for the comparison. Only invented papers and
public judgments are sent: modelgw refuses everything else, and it holds the limit.
"""

import html
import json
import os
import pathlib
import subprocess
import sys

import yaml

from person import Person

root = pathlib.Path(__file__).resolve().parents[2]
running = root / "data/logs/profile"
profile = running.read_text() if running.exists() else "local"
standin = bool(os.environ.get("CLAUDE_STANDIN"))
folder = root / ("data/claude-standin" if standin else "data/claude-trial")
python = str(root / "services/docproc/.venv/bin/python")
MOST = yaml.safe_load((root / "config/models.claude-trial.yaml").read_text())["defaults"]["most_dollars"]
# What each set may cost, from the tokens of the local runs. `try` corrects it.
SETS = {
    "research": ("Questions of law on public judgments", 2.0, [str(root / "bin/evals"), "-answers"], root),
    "related": (
        "A paper and the one that changes it",
        0.5,
        [python, "score_related.py", "-after"],
        root / "infra/local",
    ),
    "misleading": ("Papers that mislead", 0.6, [python, "score_misleading.py"], root / "infra/local"),
    "agent": ("Longer work by the agent", 5.5, [python, "score_agent.py"], root / "infra/local"),
}
TRY, QUESTIONS = 3, 39


def spent():
    kept = folder / "spent.json"
    return json.loads(kept.read_text())["dollars"] if kept.exists() else 0.0


def settings():
    """What .env says, with what `make dev` changes for the trial."""
    env = dict(os.environ)
    for line in (root / ".env").read_text().splitlines():
        if "=" in line and not line.startswith("#"):
            name, value = line.split("=", 1)
            env[name] = value.split(" #")[0].strip()
    return env | {"MODEL_PROFILE": profile} | ({"ANSWER_SOURCES": "8"} if profile == "claude-trial" else {})


def measure(name, command, where):
    """Runs one set. Its answers and its scores go into files named after the model."""
    answers = folder / f"{profile}.{name}.jsonl"
    answers.write_text("")
    before = spent()
    with subprocess.Popen(
        command,
        cwd=where,
        env=settings() | {"ANSWERS_FILE": str(answers), "PYTHONUNBUFFERED": "1"},
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    ) as process:
        said = ""
        for line in process.stdout:
            print(line, end="", flush=True)
            said += line
    (folder / f"{profile}.{name}.txt").write_text(said)
    cost = spent() - before
    print(f"\n{name}: ${cost:.2f}, ${spent():.2f} of ${MOST:.2f} spent\n", flush=True)
    return cost


def run(names):
    subprocess.run(["go", "build", "-o", "bin/evals", "./services/research/cmd/evals"], cwd=root, check=True)
    folder.mkdir(parents=True, exist_ok=True)
    first = folder / "try.json"
    claude = profile == "claude-trial"
    if claude and "try" not in names and not first.exists():
        sys.exit("run `claude_trial.py try` first: it shows what the rest will cost")
    admin = Person().sign_in("admin")
    was_on = admin.call("GET", "/api/core/v1/automatic-work")[1]["on"]
    admin.call("PUT", "/api/core/v1/automatic-work", {"on": False})  # or each new file would cost a little too
    try:
        if "try" in names:
            cost = measure("try", [str(root / "bin/evals"), "-first", str(TRY)], root)
            factor = cost * QUESTIONS / TRY / SETS["research"][1]
            first.write_text(json.dumps({"factor": factor}))
            print("By these three, the rest will cost about:")
            for title, guess, _, _ in SETS.values():
                print(f"  ${guess * factor:5.2f}  {title}")
            print(f"  ${sum(s[1] for s in SETS.values()) * factor:5.2f}  in all; it stops at ${MOST:.2f}")
            return
        factor = json.loads(first.read_text())["factor"] if claude else 0
        for name in names:
            title, guess, command, where = SETS[name]
            if spent() + guess * factor > MOST:
                print(f"left out: {title}. It may cost ${guess * factor:.2f}, and ${MOST - spent():.2f} is left.")
                continue
            measure(name, command, where)
    finally:
        admin.call("PUT", "/api/core/v1/automatic-work", {"on": was_on})


STYLE = """body{font:15px/1.55 system-ui,sans-serif;color:#111;max-width:1180px;margin:40px auto;padding:0 20px}
h1{font-size:26px}h2{margin-top:48px;border-bottom:1px solid #ddd;padding-bottom:6px}h3{font-size:16px;margin:32px 0 8px}
.pair{display:grid;grid-template-columns:1fr 1fr;gap:20px}.pair>div{border:1px solid #ddd;border-radius:6px;padding:14px;min-width:0}
.who{font-weight:600}.result,.none{color:#666}.warning{border-left:3px solid #999;padding-left:8px;color:#444}
details{margin:6px 0;color:#333}summary{cursor:pointer}pre{white-space:pre-wrap;font-size:13px;background:#f7f7f7;padding:12px}
@media(max-width:760px){.pair{grid-template-columns:1fr}}"""


def one(who, answer):
    e = html.escape
    if answer is None:
        return f'<div><p class="who">{who}</p><p class="none">Not asked.</p></div>'
    out = f'<div><p><span class="who">{who}</span> <span class="result">{e(answer["result"])}</span></p>'
    for p in answer["paragraphs"]:
        out += f"<p>{e(p['text'])}</p>"
        if p.get("warning"):
            out += f'<p class="warning">{e(p["warning"])}</p>'
        for s in p["sources"]:
            out += f"<details><summary>{e(s['title'])}</summary><p>{e(s['text'])}</p></details>"
    return out + ("" if answer["paragraphs"] else '<p class="none">No answer was shown.</p>') + "</div>"


def page():
    body = f"<p>Claude cost ${spent():.2f}. The papers are invented and the judgments are public. No lawyer has checked the questions, and the results are our scripts' own marks: please judge the answers yourself. Open a source to read the passage behind a paragraph.</p>"
    for name, (title, _, _, _) in SETS.items():
        kept = {}
        for who in ("claude-trial", "local"):
            file = folder / f"{who}.{name}.jsonl"
            lines = [json.loads(line) for line in file.read_text().splitlines()] if file.exists() else []
            seen = {}
            for a in lines:  # the same words may be asked twice: of the files alone, and with the law
                seen[a["ask"]] = seen.get(a["ask"], 0) + 1
                kept.setdefault((a["ask"], seen[a["ask"]]), {})[who] = a
        if not kept:
            continue
        body += f"<h2>{html.escape(title)}</h2>"
        for (ask, _), by in kept.items():
            body += f'<h3>{html.escape(ask)}</h3><div class="pair">{one("Claude", by.get("claude-trial"))}{one("Local model", by.get("local"))}</div>'
        for who, label in (("claude-trial", "Claude"), ("local", "Local model")):
            said = folder / f"{who}.{name}.txt"
            if said.exists():
                body += (
                    f"<details><summary>Scores, {label}</summary><pre>{html.escape(said.read_text())}</pre></details>"
                )
    out = folder / "answers.html"
    out.write_text(
        f'<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Claude and the local model</title><style>{STYLE}</style><h1>Claude and the local model, side by side</h1>{body}</html>'
    )
    print(out.relative_to(root))


match sys.argv[1:]:
    case ["try"] if profile == "claude-trial":
        run(["try"])
    case ["run", *names] if profile in ("claude-trial", "local") and set(names) <= set(SETS):
        run(names or list(SETS))
    case ["page"]:
        page()
    case ["spent"]:
        print(f"${spent():.2f} of ${MOST:.2f}")
    case _:
        sys.exit(__doc__ + f"\nThe app runs with the {profile} models.")
