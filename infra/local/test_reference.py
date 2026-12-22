"""Follows one request through every service by its reference, the ID the browser
gets in X-Reference. Reads the local logs in data/logs, so it needs `make dev`.

Also checks that what a lawyer typed never reaches a log line."""

import json
import pathlib
import sys
import time
import urllib.request
import uuid

from checks import wait
from person import BASE, Person
from samples import word

LOGS = pathlib.Path(__file__).resolve().parents[2] / "data" / "logs"
failures = []


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"))


def send(person, method, path, body):
    r = urllib.request.Request(
        BASE + path, json.dumps(body).encode(), {"Content-Type": "application/json"}, method=method
    )
    with person.web.open(r, timeout=15) as answer:
        return answer.headers.get("X-Reference", ""), json.loads(answer.read() or b"null")


def lines(reference):
    """Every log line, of any service, that carries this reference."""
    found = []
    for log in LOGS.glob("*.log"):
        for line in log.read_text(errors="replace").splitlines():
            if reference in line:
                try:
                    found.append(json.loads(line))
                except ValueError:
                    pass
    return found


def services(reference, want, seconds=60):
    """Waits until each service in want has written a line with the reference."""
    end = time.time() + seconds
    while time.time() < end:
        have = {line.get("service") for line in lines(reference)}
        if want <= have:
            return have
        time.sleep(1)
    return {line.get("service") for line in lines(reference)}


asha = Person().sign_in("asha")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Reference Client"})
_, project = asha.call(
    "POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Reference test", "kind": "litigation"}
)
core, base = f"/api/core/v1/projects/{project['id']}", f"/api/research/v1/projects/{project['id']}"
secret = f"Quillfeather{uuid.uuid4().hex[:6]}"  # planted, so a log line that holds it is found

# An upload: core takes it, ingest checks it, docproc reads it.
data = word(
    [f"Invented letter of {secret} Traders.", "The loom on line three stopped on 2 February and was never repaired."]
)
ref, up = send(asha, "POST", core + "/documents", {"name": f"{secret}.docx", "bytes": len(data)})
check("an upload gets a reference", len(ref) == 32, ref)
with urllib.request.urlopen(urllib.request.Request(up["uploadUrl"], data, method="PUT"), timeout=30):
    pass
ref, _ = send(asha, "POST", f"{core}/documents/{up['id']}/uploaded", None)
wait(
    "the file",
    lambda: next(d for d in asha.call("GET", core + "/documents")[1]["documents"])["status"] == "ready" or None,
    300,
)
have = services(ref, {"core", "ingest", "docproc"})
check("the reading is found in core, ingest and docproc by its reference", {"core", "ingest", "docproc"} <= have, have)

# A question: research answers in the background and asks the model gateway.
ref, started = send(
    asha,
    "POST",
    base + "/questions",
    {"id": str(uuid.uuid4()), "text": f"What happened to the loom of {secret}?", "lookIn": "files", "confirmed": True},
)
list(asha.stream(f"/api/research/v1/questions/{started['questionId']}/events"))
have = services(ref, {"research", "modelgw"})
check("the answer is found in research and in each model call", {"research", "modelgw"} <= have, have)
calls = [line for line in lines(ref) if line.get("msg") == "model call"]
check(
    "each model call names the matter", calls and all(call.get("matter") == project["id"] for call in calls), calls[:2]
)

# A task: agents starts it, its steps run later and call the model.
ref, task = send(
    asha,
    "POST",
    f"/api/agents/v1/projects/{project['id']}/tasks",
    {"id": str(uuid.uuid4()), "text": f"When did the loom of {secret} stop?", "confirmed": True},
)
have = services(ref, {"agents", "modelgw"}, 180)
check("a task's steps keep the reference of the request that started it", {"agents", "modelgw"} <= have, have)

leaked = [p.name for p in LOGS.glob("*.log") if secret in p.read_text(errors="replace")]
check("no log holds a word the lawyer typed or a file held", not leaked, leaked)
print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
