"""The lawyer's choices for a question, through the real gateway.

Which files may be read, which thread to go on from, how long the answer is, and
a clearer wording. A choice that belongs to another matter is never found.
"""

import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Asking Test Client"})


def matter(name, papers):
    _, made = asha.call("POST", "/api/core/v1/matters", {"clientId": client["id"], "name": name, "kind": "litigation"})
    files = f"/api/core/v1/matters/{made['id']}/files"
    for paper, line in papers.items():
        add(asha, files, paper, typed_pdf(["Invented paper.", line]))
    ready = wait(
        f"the files of {name}",
        lambda: (lambda all: all if all and all_ready(all) else None)(asha.call("GET", files)[1]["files"]),
    )
    return made["id"], {f["name"]: f["id"] for f in ready}


def all_ready(files):
    return all(f["status"] == "ready" for f in files)


loom, papers = matter(
    "Loom warranty",
    {
        "warranty.pdf": "The warranty for the loom runs for eighteen months from delivery.",
        "letter.pdf": "The buyer wrote that the warranty for the loom had run out after twelve months.",
    },
)
other, elsewhere = matter("Other loom", {"other.pdf": "The warranty for this other loom runs for nine months."})
base = f"/api/research/v1/matters/{loom}"


def ask(text, matter_id=loom, **more):
    body = {"id": str(uuid.uuid4()), "text": text, "confirmed": True, "lookIn": "files", **more}
    return asha.call("POST", f"/api/research/v1/matters/{matter_id}/questions", body)


def answered(made):
    list(asha.stream(f"/api/research/v1/questions/{made['questionId']}/events"))
    return asha.call("GET", f"/api/research/v1/threads/{made['threadId']}")[1]["questions"][-1]


question = "How long does the warranty for the loom in our case run?"
code, first = ask(question, fileIds=[papers["warranty.pdf"]], length="short")
check("a question with a chosen file starts", code == 202, (code, first))
got = answered(first)
read = {s["title"] for s in got["sourcesRead"]}
check("only the chosen file is read", read == {"warranty.pdf"}, read)
check("the choice is kept", got["fileIds"] == [papers["warranty.pdf"]] and got["length"] == "short", got)
check("a short answer has at most two points", len(got["paragraphs"]) <= 2, got["paragraphs"])

code, second = ask("And from which day does it run?", readThreads=[first["threadId"]])
check("a question can go on from another thread", code == 202, (code, second))
got = answered(second)
known = got["readThreads"][0] if got["readThreads"] else {}
check("it says which thread was read", known.get("id") == first["threadId"], got["readThreads"])
check("it counts the answers read there", known.get("answers") in (0, 1), known)

check("a file of another matter is not found", ask(question, fileIds=[elsewhere["other.pdf"]])[0] == 404)
check("a thread of another matter is not found", ask(question, other, readThreads=[first["threadId"]])[0] == 404)
check(
    "files and the law only do not go together", ask(question, fileIds=[papers["letter.pdf"]], lookIn="law")[0] == 400
)

clearer = base + "/clearer-question"
code, proposed = asha.call("POST", clearer, {"text": "warranty loom how long our case"})
check("a clearer wording is proposed, or none", code == 200 and proposed["outcome"] in ("clearer", "same"), proposed)
check("a wording comes only with a proposal", bool(proposed["text"]) == (proposed["outcome"] == "clearer"), proposed)
check(
    "what is not legal work is refused",
    asha.call("POST", clearer, {"text": "Draw me a picture of a cat"})[1]["outcome"] == "refused",
)
check("a colleague cannot use it here", bilal.call("POST", clearer, {"text": question})[0] == 404)

tasks = f"/api/agents/v1/matters/{loom}/tasks"


def work(**more):
    return asha.call("POST", tasks, {"id": str(uuid.uuid4()), "text": question, "confirmed": True, **more})


check("the agent is refused a file of another matter", work(fileIds=[elsewhere["other.pdf"]])[0] == 404)
check("the agent is refused an unknown thread", work(readThreads=[str(uuid.uuid4())])[0] == 404)
code, made = work(fileIds=[papers["warranty.pdf"]], readThreads=[first["threadId"]], length="short")
check("the agent takes the same choices", code == 202, (code, made))
seen = [e for kind, e in asha.stream(f"/api/agents/v1/tasks/{made['taskId']}/events") if kind != "end"]
cited = {s["title"] for e in seen if e["kind"] == "paragraph" for s in e["sources"] if s["kind"] == "file"}
check("the agent cites only the chosen file", cited <= {"warranty.pdf"}, cited)
_, saved = asha.call("GET", f"/api/agents/v1/matters/{loom}/threads/{made['threadId']}/tasks")
task = saved["tasks"][0]
check(
    "the agent's choices are kept",
    task["fileIds"] == [papers["warranty.pdf"]] and task["readThreads"] == [first["threadId"]],
    task,
)
finish()
