"""Deletes a file and a whole matter through the real gateway, kills services on the way, and looks for traces.

Erasing needs its time in the trash to be over. Here the test moves that date in the
local database, so in the cluster, which it cannot reach that way, it stops before.
"""

import os
import pathlib
import subprocess
import uuid

from checks import check, crash, finish, wait
from person import Person
from samples import TYPED, add, typed_pdf

CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
ODD = "Zanthorpe" + uuid.uuid4().hex[:6]
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
ids = {p["email"].split("@")[0]: p["id"] for p in admin.call("GET", CORE + "/people")[1]["people"]}


def matter(name):
    _, client = asha.call("POST", CORE + "/clients", {"name": f"Deletion Test {uuid.uuid4().hex[:6]}"})
    _, m = asha.call("POST", CORE + "/projects", {"clientId": client["id"], "name": name, "kind": "contract"})
    return client["id"], m["id"]


def files(project, *names):
    docs = f"{CORE}/projects/{project}/documents"
    for n, name in enumerate(names):
        add(asha, docs, name, typed_pdf([*TYPED, f"The {ODD} loom, number {n}, is delivered on 14 March 2024."]))

    def ready():
        all_ = asha.call("GET", docs)[1]["documents"]
        return all_ if all(d["status"] == "ready" for d in all_) else None

    return {d["name"]: d["id"] for d in wait("the files", ready)}


def use(project):
    """Leaves the odd word in as many places as a lawyer would."""
    question, table, run = (str(uuid.uuid4()) for _ in range(3))
    asha.call(
        "POST",
        f"{RESEARCH}/projects/{project}/questions",
        {"id": question, "text": f"When is the {ODD} loom delivered under the contract?", "lookIn": "files"},
    )
    asha.call(
        "POST",
        f"{AGENTS}/projects/{project}/tables",
        {
            "id": table,
            "title": f"{ODD} table",
            "columns": [{"title": ODD, "question": f"What about the {ODD} loom?", "kind": "text"}],
        },
    )
    asha.call(
        "POST", f"{AGENTS}/projects/{project}/notes", {"id": str(uuid.uuid4()), "text": f"The {ODD} loom matters most."}
    )
    asha.call("POST", f"{AGENTS}/projects/{project}/runs", {"id": run, "recipe": "chronology"})
    wait("the table", lambda: not asha.call("GET", f"{AGENTS}/tables/{table}")[1]["working"] or None)
    wait(
        "the dates",
        lambda: (
            asha.call("GET", f"{AGENTS}/runs/{run}")[1]["run"]["status"] in ("finished", "failed", "stopped") or None
        ),
    )
    wait(
        "the answer", lambda: any(e == "end" for e, _ in asha.stream(f"{RESEARCH}/questions/{question}/events")) or None
    )
    return table


client, gone = matter("Loom papers")
_, kept = matter("Kept papers")
at = f"{CORE}/projects/{gone}"
held = files(gone, f"{ODD} agreement.pdf", f"{ODD} letter.pdf", f"{ODD} notice.pdf")
files(kept, "kept.pdf")
table = use(gone)
use(kept)
letter = held[f"{ODD} letter.pdf"]


def found(project):
    hits = asha.call("POST", f"{CORE}/projects/{project}/documents/search", {"query": f"{ODD} loom delivered"})[1][
        "hits"
    ]
    return {h["documentId"] for h in hits}


check("every file is found by its words", found(gone) == set(held.values()))
passage = next(
    h["passageId"]
    for h in asha.call("POST", f"{at}/documents/search", {"query": f"{ODD} loom"})[1]["hits"]
    if h["documentId"] == letter
)
hold = str(uuid.uuid4())
check(
    "an admin places a legal hold",
    admin.call("POST", CORE + "/holds", {"id": hold, "clientId": client, "reason": "a court ordered it"})[0] == 204,
)
check("which stops a file going to the trash", asha.call("PUT", f"{at}/trash/{letter}")[0] == 409)
check("and a request to delete the matter", asha.call("PUT", at + "/deletion")[0] == 409)
check(
    "one admin cannot lift it alone",
    admin.call("DELETE", f"{CORE}/holds/{hold}")[0] == 204 and admin.call("DELETE", f"{CORE}/holds/{hold}")[0] == 400,
)
second = admin.call("PUT", f"{CORE}/people/{ids['bilal']}", {"name": "", "isAdmin": True, "active": True})[0]
try:
    check("a second admin confirms", second == 204 and bilal.call("DELETE", f"{CORE}/holds/{hold}")[0] == 204)
finally:
    admin.call("PUT", f"{CORE}/people/{ids['bilal']}", {"name": "", "isAdmin": False, "active": True})

check("a file goes to the trash", asha.call("PUT", f"{at}/trash/{letter}")[0] == 204)
check(
    "and is gone from the list, the search and the sources",
    letter not in str(asha.call("GET", at + "/documents")[1])
    and letter not in found(gone)
    and asha.call("GET", f"{RESEARCH}/projects/{gone}/file-passages/{passage}")[0] == 404,
)
check("it comes back whole", asha.call("DELETE", f"{at}/trash/{letter}")[0] == 204 and letter in found(gone))
asha.call("PUT", f"{at}/trash/{letter}")


def sql(q):
    return subprocess.run(
        ["docker", "exec", "legalai-postgres-1", "psql", "-U", "postgres", "-d", "legalai", "-Atc", q],
        check=True,
        capture_output=True,
        text=True,
    ).stdout.strip()


def erase_now(what):
    """The date moves, and nothing else. The hourly look does the rest, only sooner."""
    sql(
        f"UPDATE core.deletions SET erase_after = now() WHERE project_id = '{gone}' AND state = 'trash' AND document_id IS {what}"
    )
    root = pathlib.Path(__file__).resolve().parents[2]
    subprocess.run(
        ["sh", "-c", "set -a; . ./.env; set +a; exec ./bin/ingest erase-due"], cwd=root, check=True, capture_output=True
    )


def traces(word):
    """Every table that holds the word, in any column."""
    tables = sql(
        "SELECT string_agg(format('%I.%I', table_schema, table_name), ' ') FROM information_schema.tables WHERE table_schema IN ('core','research','agents','search','modelgw') AND table_type='BASE TABLE'"
    ).split()
    return {t: n for t in tables if (n := int(sql(f"SELECT count(*) FROM {t} x WHERE x::text ILIKE '%{word}%'")))}


def state(what):
    return sql(
        f"SELECT state FROM core.deletions WHERE project_id = '{gone}' AND document_id IS {what} ORDER BY asked_at DESC LIMIT 1"
    )


local = "KUBERNETES_SERVICE_HOST" not in os.environ
if local:
    before = traces(ODD)
    check("the word is in many tables to begin with", len(before) >= 8, before)
    erase_now("NOT NULL")
    wait("the file to be erased", lambda: state("NOT NULL") == "erased" or None)
    rest = (
        sql(f"SELECT count(*) FROM search.passages WHERE document_id = '{letter}'"),
        sql(f"SELECT count(*) FROM agents.table_cells WHERE document_id = '{letter}'"),
        sql(f"SELECT count(*) FROM agents.dates WHERE document_id = '{letter}'"),
        sql(f"SELECT count(*) FROM core.documents WHERE id = '{letter}'"),
    )
    check(
        "nothing that came from the file is left",
        set(rest) == {"0"} and passage not in str(traces(passage)),
        (rest, traces(passage)),
    )
    check("the other files still work", found(gone) == set(held.values()) - {letter})
    check("the table lost only that row", len(asha.call("GET", f"{AGENTS}/tables/{table}")[1]["rows"]) == 2)

check("the owner asks to delete the matter", asha.call("PUT", at + "/deletion")[0] == 204)
request = next(
    d
    for d in admin.call("GET", CORE + "/deletions")[1]["deletions"]
    if d["state"] == "asked" and d["matter"] == "Loom papers"
)
check("an admin approves", admin.call("POST", f"{CORE}/deletions/{request['id']}", {"approve": True})[0] == 204)
closed = {
    p: asha.call("GET", p)[0]
    for p in (at, at + "/documents", f"{AGENTS}/tables/{table}", f"{RESEARCH}/projects/{gone}/threads")
}
check("it is closed to everyone, its owner too", set(closed.values()) == {404}, closed)
check(
    "the owner finds it in the trash and restores it",
    gone in str(asha.call("GET", CORE + "/trash")[1])
    and asha.call("DELETE", f"{CORE}/trash/{gone}")[0] == 204
    and asha.call("GET", at)[0] == 200,
)
asha.call("PUT", at + "/deletion")
request = next(
    d
    for d in admin.call("GET", CORE + "/deletions")[1]["deletions"]
    if d["state"] == "asked" and d["matter"] == "Loom papers"
)
admin.call("POST", f"{CORE}/deletions/{request['id']}", {"approve": True})

if local:
    keep_before = (
        sql(f"SELECT count(*) FROM search.passages WHERE project_id = '{kept}'"),
        sql(f"SELECT count(*) FROM agents.table_cells WHERE project_id = '{kept}'"),
    )
    erase_now("NULL")
    for service in ("agents", "ingest", "search"):
        crash(service)
    wait("the matter to be erased", lambda: state("NULL") == "erased" or None)
    record = next(d for d in admin.call("GET", CORE + "/deletions")[1]["deletions"] if d["id"] == request["id"])
    check(
        "the record says who, when and how much",
        record["askedBy"] == "asha@example.test"
        and record["decidedBy"] == "admin@example.test"
        and record["erasedAt"]
        and record["counts"]["files"] == 2
        and all(record["counts"][k] > 0 for k in ("passages", "stored", "work")),
        record,
    )
    left = {
        t: n
        for t in sql(
            "SELECT string_agg(format('%I.%I', table_schema, table_name), ' ') FROM information_schema.columns WHERE table_schema IN ('core','research','agents','search') AND column_name='project_id'"
        ).split()
        if not t.startswith(("core.audit_events", "core.deletions", "core.usage"))
        and (n := int(sql(f"SELECT count(*) FROM {t} WHERE project_id = '{gone}'")))
    }
    check("no table holds a row of the matter", not left, left)
    others = {
        t: n
        for t, n in traces(ODD).items()
        if int(sql(f"SELECT count(*) FROM {t} x WHERE x::text ILIKE '%{ODD}%' AND x::text NOT LIKE '%{kept}%'"))
    }
    check("the odd word is left only in the other matter", not others, others)
    import boto3  # the storage client the document reader uses
    from botocore.config import Config

    env = dict(
        line.split(" #")[0].strip().split("=", 1)
        for line in (pathlib.Path(__file__).resolve().parents[2] / ".env").read_text().splitlines()
        if "=" in line and not line.startswith("#")
    )
    s3 = boto3.client(
        "s3",
        endpoint_url=env["S3_ENDPOINT"],
        region_name=env["S3_REGION"],
        config=Config(s3={"addressing_style": "path"}),
        aws_access_key_id=env["S3_ACCESS_KEY"],
        aws_secret_access_key=env["S3_SECRET_KEY"],
    )
    stored = {
        m: sum(
            len(p.get("Versions", []))
            for b in (env["S3_QUARANTINE_BUCKET"], env["S3_DOCUMENTS_BUCKET"])
            for p in s3.get_paginator("list_object_versions").paginate(
                Bucket=b, Prefix=f"{env.get('FIRM', '00000000-0000-4000-8000-000000000001')}/{m}/"
            )
        )
        for m in (gone, kept)
    }
    check("no stored file is left, and the other matter keeps its own", stored[gone] == 0 and stored[kept] > 0, stored)
    import json
    import urllib.request

    query = json.dumps({"query": {"term": {"project_id": gone}}}).encode()
    count = json.load(
        urllib.request.urlopen(
            urllib.request.Request(
                f"{env['OPENSEARCH_URL']}/{env['FIRM_INDEX']}/_count", query, {"Content-Type": "application/json"}
            ),
            timeout=30,
        )
    )["count"]
    check("the search index holds none of it", count == 0, count)
    check(
        "the other matter is untouched",
        keep_before
        == (
            sql(f"SELECT count(*) FROM search.passages WHERE project_id = '{kept}'"),
            sql(f"SELECT count(*) FROM agents.table_cells WHERE project_id = '{kept}'"),
        )
        and len(found(kept)) == 1,
    )
    entries = [e["what"] for e in admin.call("GET", CORE + "/log?kind=deletions")[1]["entries"]]
    check(
        "the log tells the story",
        entries[0] == "The matter was erased, as approved" and "Placed a legal hold" in entries,
        entries[:8],
    )
finish()
