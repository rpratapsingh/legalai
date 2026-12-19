"""Builds a chronology through the real gateway, and kills services on the way."""
import os
import pathlib
import ssl
import subprocess
import sys
import time
import urllib.request
import uuid

from person import Person
from samples import LETTER, SCAN, add, scan_of_many_pages, scanned_pdf, word

failures = []
PAGES = 14


def check(name, ok, detail=""):
    if not ok:
        failures.append(name)
    print(("ok    " if ok else "FAIL  ") + name + ("" if ok else f": {detail}"), flush=True)


def wait(what, look, seconds=240):
    end = time.time() + seconds
    while time.time() < end:
        if (found := look()) is not None:
            return found
        time.sleep(0.3)
    sys.exit(f"gave up waiting for {what}")


def crash(name):
    """Kills a service without warning, on this computer or in the cluster."""
    if "KUBERNETES_SERVICE_HOST" not in os.environ:
        subprocess.run([sys.executable, "dev.py", "crash", name], check=True)
        return
    account = pathlib.Path("/var/run/secrets/kubernetes.io/serviceaccount")
    trust = ssl.create_default_context(cafile=str(account / "ca.crt"))
    for app in {"agents": ("agents", "agents-worker")}.get(name, (name,)):
        url = f"https://kubernetes.default.svc/api/v1/namespaces/legalai/pods?labelSelector=app%3D{app}&gracePeriodSeconds=0"
        request = urllib.request.Request(url, method="DELETE", headers={"Authorization": "Bearer " + (account / "token").read_text()})
        urllib.request.urlopen(request, timeout=15, context=trust).close()


asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Chronology Test Client"})
_, project = asha.call("POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Mill dispute", "kind": "litigation"})
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}"
run_path = lambda run: f"/api/agents/v1/runs/{run}"


def state(name):
    return next(d for d in asha.call("GET", docs)[1]["documents"] if d["name"] == name)


def status(run):
    """The run, or nothing while a killed service is being replaced."""
    code, body = asha.call("GET", run_path(run))
    assert code == 200 or code >= 500, (code, body)
    return body if code == 200 else None


def start(**more):
    run = str(uuid.uuid4())
    code, _ = asha.call("POST", base + "/runs", {"id": run, "recipe": "chronology", **more})
    assert code == 202, code
    return run


def finished(run):
    return wait("the chronology", lambda: (r := status(run)) and r["run"]["status"] in ("finished", "failed", "stopped") and r or None)


empty = finished(start())["run"]
check("an empty project says why nothing happens", empty["status"] == "failed" and "no documents" in empty["problem"], empty)

add(asha, docs, "notice scan.pdf", scanned_pdf(SCAN))
add(asha, docs, "letter.docx", word(LETTER))
add(asha, docs, "ledger.pdf", scan_of_many_pages(PAGES))
wait("reading to begin", lambda: state("ledger.pdf")["status"] == "reading" or None)
time.sleep(3)
before = state("ledger.pdf")["status"]
crash("docproc")
check("the file reader was killed in the middle of a file", before == "reading", before)
ledger = wait("recovery", lambda: (d := state("ledger.pdf"))["status"] in ("ready", "failed") and d or None)
check("the file is finished after the crash", ledger["status"] == "ready" and ledger["pages"] == PAGES, ledger)
wait("the other files", lambda: all(state(n)["status"] == "ready" for n in ("letter.docx", "notice scan.pdf")) or None)

run = start(planFirst=True)
plan = wait("the plan", lambda: (r := status(run)) and r["run"]["status"] == "waiting" and r or None)
check("the plan names every document", plan["run"]["files"] == 3 and plan["run"]["pages"] == PAGES + 2 and len(plan["parts"]) == 3, plan["run"])
check("the plan waits for the right person", any(r["id"] == run for r in asha.call("GET", "/api/agents/v1/waiting")[1]["runs"]) and bilal.call("GET", "/api/agents/v1/waiting")[1]["runs"] == [])
check("nothing is read before a yes", asha.call("GET", base + "/dates")[1]["dates"] == [])
check("a colleague cannot approve it", bilal.call("POST", run_path(run) + "/approve")[0] == 404)
check("a colleague cannot see it", bilal.call("GET", run_path(run))[0] == 404 and bilal.call("GET", base + "/dates")[0] == 404)
crash("agents")
code = wait("the agent service", lambda: (c := asha.call("POST", run_path(run) + "/approve")[0]) < 500 and c or None, 60)
check("it can be approved after the agent service crashed", code == 202, code)
wait("work to begin", lambda: (r := status(run)) and r["run"]["status"] != "waiting" or None)
crash("agents")
done = finished(run)
check("it finishes after a crash in the middle", done["run"]["status"] == "finished" and done["run"]["filesDone"] == 3, done)

dates = asha.call("GET", base + "/dates")[1]["dates"]
want = sorted([f"2023-06-{n:02}" for n in range(1, PAGES + 1)] + ["2024-03-14", "no year 02-02"])
got = sorted(("no year " + d["day"][5:]) if d["noYear"] else d["day"] for d in dates)
check("every date is found once, and no others", got == want, f"missing {sorted(set(want) - set(got))}, extra {sorted(set(got) - set(want))}")
if got != want:  # show what OCR made of the pages, which are invented
    seen = {p["id"]: p for d in dates for p in (asha.call("GET", f"/api/research/v1/projects/{project['id']}/file-passages/{d['passageId']}")[1] or {"passages": []})["passages"]}
    for p in seen.values():
        if "Entry" in p["text"] or "made on" in p["text"]:
            print(f"        page {p['page']} ends: {p['text'][-60:]!r}")
check("each date is in its own sentence", all(d["written"] in d["sentence"] for d in dates))
opened = [asha.call("GET", f"/api/research/v1/projects/{project['id']}/file-passages/{d['passageId']}") for d in dates]
squash = lambda t: " ".join(t.split())
check("each sentence is in the document it names", all(code == 200 and view["title"] == d["documentName"] and any(p["id"] == d["passageId"] and d["sentence"] in squash(p["text"]) for p in view["passages"]) for d, (code, view) in zip(dates, opened)))
check("a colleague cannot open a source", bilal.call("GET", f"/api/research/v1/projects/{project['id']}/file-passages/{dates[0]['passageId']}")[0] == 404)
kinds = {}
for d in dates:
    kinds[d["kind"]] = kinds.get(d["kind"], 0) + 1
print(f"        the small model sorted them as {kinds}")
findings = asha.call("GET", base + "/findings")[1]["findings"]
check("the date without a year is raised", any(f["kind"] == "year_missing" and f["date"]["written"] == "2 February" for f in findings) or any(d["noYear"] and d["kind"] == "reference" for d in dates), findings)

check("a lawyer confirms a date", asha.call("PUT", f"/api/agents/v1/dates/{dates[0]['id']}/review", {"review": "confirmed"})[0] == 204)
again = finished(start())
after = asha.call("GET", base + "/dates")[1]["dates"]
check("building it again adds nothing and keeps the review", again["run"]["status"] == "finished" and len(after) == len(dates) and next(d for d in after if d["id"] == dates[0]["id"])["review"] == "confirmed", len(after))
print(f"\n{len(failures)} failed; project {project['id']}")
sys.exit(1 if failures else 0)
