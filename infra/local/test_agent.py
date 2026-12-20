"""Gives the agent work through the real gateway, and kills it on the way.

With the small local model, or the played one in the cluster, this proves how the
loop behaves. It says nothing about the quality of the answer.
"""
import sys
import threading
import time
import urllib.error
import uuid

from checks import check, crash, finish, wait
from person import Person
from samples import FILES, add

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Agent Test Client"})
_, project = asha.call("POST", "/api/core/v1/projects", {"clientId": client["id"], "name": "Loom claim", "kind": "litigation"})
docs, base = f"/api/core/v1/projects/{project['id']}/documents", f"/api/agents/v1/projects/{project['id']}"
for name in ("agreement.pdf", "notice scan.pdf", "letter.docx"):
    add(asha, docs, name, FILES[name][0])
wait("the files", lambda: all(d["status"] == "ready" for d in asha.call("GET", docs)[1]["documents"]) or None)


def start(text, **more):
    body = {"id": str(uuid.uuid4()), "text": text, "confirmed": True, **more}
    code, made = asha.call("POST", base + "/tasks", body)
    return code, body, made


def follow(task, each=lambda e: None, last=0, seconds=240):
    """Reads to the end like a browser: it reconnects and goes on from the last event."""
    seen, end = [], time.time() + seconds
    while time.time() < end:
        try:
            for kind, data in asha.stream(f"/api/agents/v1/tasks/{task}/events", last=last):
                if kind == "end":
                    return seen, data
                seen.append(data)
                last = data["number"]
                each(data)
        except (urllib.error.URLError, OSError):
            time.sleep(0.5)  # the service is coming back
    sys.exit("gave up waiting for the task")


code, body, made = start("Why was the cheque returned unpaid, and how long does the notice give under section 138?")
check("the work starts", code == 202, (code, made))
check("starting twice starts once", asha.call("POST", base + "/tasks", body) == (202, made))
killed = []


def kill_once(event):
    if event["kind"] == "step" and not killed:
        killed.append(True)
        threading.Thread(target=crash, args=("agents",)).start()


events, end = follow(made["taskId"], kill_once)
check("killed in the middle, it still finishes", killed and end["status"] in ("answered", "nothing_found"), end)
steps = [e["step"] for e in events if e["kind"] == "step"]
ends = [s["id"] for s in steps if s["status"] != "running"]
check("every step that started also ended, once", sorted(ends) == sorted({s["id"] for s in steps}), steps)
check("it looked things up", any(s.get("found") for s in steps), steps)
numbers = [e["number"] for e in events]
check("nothing is shown twice", numbers == sorted(set(numbers)), numbers)
paragraphs = [e for e in events if e["kind"] == "paragraph"]
check("every paragraph has a source", all(p["sources"] for p in paragraphs), paragraphs)
check("no paragraph is repeated", len({p["text"] for p in paragraphs}) == len(paragraphs), paragraphs)
code, saved = asha.call("GET", f"{base}/threads/{made['threadId']}/tasks")
check("the thread keeps it all", code == 200 and [e["number"] for e in saved["tasks"][0]["events"]] == numbers, (code, saved))
again, _ = follow(made["taskId"], last=numbers[-2])
check("coming back gets only what is new", [e["number"] for e in again] == numbers[-1:], again)

found = next(s["id"] for s in steps if s.get("found"))
code, detail = asha.call("GET", f"/api/agents/v1/steps/{found}")
check("a step opens to what it found", code == 200 and detail["sources"], (code, detail))
check("a colleague cannot open a step", bilal.call("GET", f"/api/agents/v1/steps/{found}")[0] == 404)
check("a colleague cannot see the work", bilal.call("GET", f"{base}/threads/{made['threadId']}/tasks")[0] == 404)
check("a colleague cannot watch it", bilal.call("GET", f"/api/agents/v1/tasks/{made['taskId']}/events")[0] == 404)
check("a colleague cannot start work here", bilal.call("POST", base + "/tasks", {"id": str(uuid.uuid4()), "text": "hello"})[0] == 404)

_, _, second = start("Compare the agreement, the notice and the letter in this matter.", threadId=made["threadId"])
check("a reply stays in the thread", second["threadId"] == made["threadId"], second)
check("a colleague cannot stop it", bilal.call("POST", f"/api/agents/v1/tasks/{second['taskId']}/stop")[0] == 404)
check("a message is taken while it works", asha.call("POST", f"/api/agents/v1/tasks/{second['taskId']}/messages", {"id": str(uuid.uuid4()), "text": "Look at the dates as well."})[0] == 202)
check("it can be stopped", asha.call("POST", f"/api/agents/v1/tasks/{second['taskId']}/stop")[0] == 202)
_, end = follow(second["taskId"])
check("stopping ends it", end["status"] == "stopped", end)
check("it cannot be stopped twice", asha.call("POST", f"/api/agents/v1/tasks/{second['taskId']}/stop")[0] == 404)
_, _, third = start("Generate an image of a courtroom")
check("an image request is refused", follow(third["taskId"])[1]["status"] == "refused")
finish()
