"""The record of model calls, through the real gateway: each call for a matter is
kept with exactly what went to the model and came back, labelled with its work,
and only the matter's owners and editors can read it."""

import os
import pathlib
import subprocess
import uuid

from checks import check, finish, wait
from person import Person
from samples import add, word

CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
ODD = "Quillmere" + uuid.uuid4().hex[:6]
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
ids = {p["email"].split("@")[0]: p["id"] for p in admin.call("GET", CORE + "/people")[1]["people"]}
_, client = asha.call("POST", CORE + "/clients", {"name": "Records Client"})
_, project = asha.call(
    "POST", CORE + "/projects", {"clientId": client["id"], "name": "Records test", "kind": "litigation"}
)
m = project["id"]
docs, calls = f"{CORE}/projects/{m}/documents", f"{RESEARCH}/projects/{m}/model-calls"
add(
    asha,
    docs,
    "letter.docx",
    word(
        [f"Invented letter of {ODD} Traders.", "The loom on line three stopped on 2 February and was never repaired."]
    ),
)
wait("the file", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None, 300)

question = str(uuid.uuid4())
code, started = asha.call(
    "POST",
    f"{RESEARCH}/projects/{m}/questions",
    {"id": question, "text": "When did the loom on line three stop?", "lookIn": "files", "confirmed": True},
)
list(asha.stream(f"{RESEARCH}/questions/{started['questionId']}/events"))
code, mine = asha.call("GET", f"{calls}?work=question:{question}")
check("the owner lists the calls of a question", code == 200 and len(mine["calls"]) >= 2, (code, mine))
jobs = {c["job"] for c in mine.get("calls", [])}
check(
    "they include the check of the question, the answer and the check of each claim",
    {"scope_check", "research_answer"} <= jobs,
    jobs,
)
answer = next((c for c in mine.get("calls", []) if c["job"] == "research_answer"), None)
check(
    "each call says who asked, for what, with which model, and how it ended",
    answer
    and answer["personId"] == ids["asha"]
    and answer["work"] == f"question:{question}"
    and answer["model"]
    and answer["outcome"] == "ok"
    and len(answer["reference"]) == 32,
    answer,
)
code, full = asha.call("GET", f"{calls}/{answer['id']}") if answer else (0, {})
check(
    "the record holds exactly what went in: the rules, the file's words and the question",
    code == 200
    and "Answer only from the sources" in full["instructions"]
    and any(ODD in s["text"] and s["passageId"] for s in full["sources"])
    and "loom" in str(full["turns"]),
    (code, full and full.get("sources")),
)
check(
    "and what came back, with a fingerprint of the prompt as sent",
    code == 200 and full["reply"].startswith("{") and len(full["promptSha256"]) == 64,
    full and full.get("reply"),
)

# Who may read it: owners and editors. Not a viewer, not an admin who is not on it.
check(
    "a colleague who is not on the matter gets not found",
    bilal.call("GET", calls)[0] == 404 and bilal.call("GET", f"{calls}/{answer['id']}")[0] == 404,
)
check("a firm admin who is not on the matter gets not found", admin.call("GET", f"{calls}/{answer['id']}")[0] == 404)
asha.call("PUT", f"{CORE}/projects/{m}/members/{ids['bilal']}", {"role": "viewer"})
check(
    "a viewer gets not found too",
    bilal.call("GET", calls)[0] == 404 and bilal.call("GET", f"{calls}/{answer['id']}")[0] == 404,
)
asha.call("PUT", f"{CORE}/projects/{m}/members/{ids['bilal']}", {"role": "editor"})
check("an editor reads them", bilal.call("GET", f"{calls}/{answer['id']}")[0] == 200)
log = asha.call("GET", f"{CORE}/projects/{m}/log")[1]
check(
    "opening a record is in the matter's activity, without its words",
    "Opened the record of a model call" in str(log) and ODD not in str(log),
    str(log)[:300],
)

# Longer work is labelled by its task, table or draft.
task = str(uuid.uuid4())
asha.call("POST", f"{AGENTS}/projects/{m}/tasks", {"id": task, "text": "What happened to the loom?", "confirmed": True})
wait("the task's calls", lambda: asha.call("GET", f"{calls}?work=task:{task}")[1]["calls"] or None, 180)
table = str(uuid.uuid4())
asha.call(
    "POST",
    f"{AGENTS}/projects/{m}/tables",
    {
        "id": table,
        "title": "Papers",
        "columns": [{"title": "Date", "question": "What is the date of this document?", "kind": "date"}],
    },
)
wait("the table's calls", lambda: asha.call("GET", f"{calls}?work=table:{table}")[1]["calls"] or None, 180)
check("a task's and a table's calls are found by their work", True)
everything = asha.call("GET", calls)[1]["calls"]
unnamed = [(c["job"], c["kind"]) for c in everything if not c["work"]]
check("every call names its work: a file read, a question, a task or a table", not unnamed, unnamed)
check(
    "the whole matter lists every call, newest first",
    len(everything) >= len(mine["calls"]) + 2 and everything == sorted(everything, key=lambda c: c["id"], reverse=True),
)


def sql(q):
    return subprocess.run(
        ["docker", "exec", "legalai-postgres-1", "psql", "-U", "postgres", "-d", "legalai", "-Atc", q],
        check=True,
        capture_output=True,
        text=True,
    ).stdout.strip()


# Erasing the file takes its words out of every record. Only locally, where the
# test can move the end of the time in the trash, as test_deletion.py does.
if "KUBERNETES_SERVICE_HOST" not in os.environ:
    held = lambda: int(
        sql(
            f"SELECT count(*) FROM modelgw.calls c WHERE c.project_id = '{m}' AND (c::text ILIKE '%{ODD}%' OR EXISTS (SELECT 1 FROM modelgw.call_sources s WHERE s.call_id = c.id AND s.text ILIKE '%{ODD}%'))"
        )
    )
    before = held()
    check("the file's words are in records to begin with", before >= 2, before)
    letter = asha.call("GET", docs)[1]["documents"][0]["id"]
    asha.call("PUT", f"{CORE}/projects/{m}/trash/{letter}")
    sql(
        f"UPDATE core.deletions SET erase_after = now() WHERE project_id = '{m}' AND state = 'trash' AND document_id = '{letter}'"
    )
    subprocess.run(
        ["sh", "-c", "set -a; . ./.env; set +a; exec ./bin/ingest erase-due"],
        cwd=pathlib.Path(__file__).resolve().parents[2],
        check=True,
        capture_output=True,
    )
    wait(
        "the file to be erased",
        lambda: (
            sql(f"SELECT state FROM core.deletions WHERE project_id = '{m}' AND document_id = '{letter}'") == "erased"
            or None
        ),
        300,
    )
    check("no record holds the file's words any more", held() == 0, held())
    after = asha.call("GET", f"{calls}/{answer['id']}")[1]
    check(
        "the call stays, marked erased, with its rules and without the reply",
        after["summary"]["erased"]
        and after["instructions"]
        and after["reply"] == ""
        and all(ODD not in x["text"] for x in after["sources"]),
        after["summary"],
    )
finish()
