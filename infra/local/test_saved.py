"""Case facts and preferences, through the real gateway.

A saved fact guides every answer in its matter and keeps its pages. One that
disagrees is not saved until the lawyer says which is right. Preferences and the
choice to leave a fact out of a thread belong to one person.
"""

import uuid

from checks import check, finish, wait
from person import Person
from samples import add, typed_pdf

asha, bilal = Person().sign_in("asha"), Person().sign_in("bilal")
_, client = asha.call("POST", "/api/core/v1/clients", {"name": "Facts Test Client"})
FACT = "The warranty for the loom runs for eighteen months from delivery."


def matter(name, line):
    _, made = asha.call("POST", "/api/core/v1/matters", {"clientId": client["id"], "name": name, "kind": "litigation"})
    files = f"/api/core/v1/matters/{made['id']}/files"
    add(asha, files, "warranty.pdf", typed_pdf(["Invented paper.", line]))
    wait(
        f"the file of {name}",
        lambda: all(f["status"] == "ready" for f in asha.call("GET", files)[1]["files"]) or None,
    )
    return made["id"]


loom, other = matter("Saved loom", FACT), matter("Other saved loom", "This other loom has no warranty at all.")
facts = f"/api/agents/v1/matters/{loom}/facts"


def save(text, fact=None, **more):
    return asha.call("POST", facts, {"id": fact or str(uuid.uuid4()), "text": text, **more})


def ask(text, matter_id=loom, **more):
    body = {"id": str(uuid.uuid4()), "text": text, "confirmed": True, "lookIn": "files", **more}
    code, made = asha.call("POST", f"/api/research/v1/matters/{matter_id}/questions", body)
    check("a question starts", code == 202, (code, made))
    list(asha.stream(f"/api/research/v1/questions/{made['questionId']}/events"))
    return made["threadId"], asha.call("GET", f"/api/research/v1/threads/{made['threadId']}")[1]["questions"][-1]


question = "How long does the warranty for the loom run?"
_, plain = ask(question)
check("the question is dealt with", plain["status"] in ("answered", "nothing_found"), plain["status"])
check("without facts an answer uses none", plain["facts"] == 0 and not plain["fromFacts"], plain)
_, elsewhere = ask("Has this other loom a warranty?", other)
passage, foreign = plain["sourcesRead"][0]["passageId"], elsewhere["sourcesRead"][0]["passageId"]

first = str(uuid.uuid4())
code, got = save(FACT, first, passageIds=[passage])
check("a fact is saved with its page", code == 200 and got["saved"], (code, got))
check("the same request again changes nothing", save(FACT, first, passageIds=[passage])[1]["saved"])
check("a page of another matter is not found", save("Something else.", passageIds=[foreign])[0] == 404)
_, listed = asha.call("GET", facts)
check(
    "it is listed once, with its file and passage",
    [[(s["title"], s["passageId"]) for s in f["sources"]] for f in listed["facts"]] == [[("warranty.pdf", passage)]],
    listed,
)
check("a colleague outside the matter finds nothing", bilal.call("GET", facts)[0] == 404)

thread, got = ask(question)
check("the answer takes the fact into account", got["facts"] == 1, got)
check(
    "read only the page behind the fact, when it says so",
    not got["fromFacts"] or {s["passageId"] for s in got["sourcesRead"]} == {passage},
    got,
)
_, got = ask(question, lookDeeper=True)
check("looking deeper is never from the facts alone", got["facts"] == 1 and not got["fromFacts"], got)
_, got = ask("Has this other loom a warranty?", other)
check("another matter does not use the fact", got["facts"] == 0, got)

here = f"/api/agents/v1/facts/{first}/threads/{thread}"
check("a colleague cannot change what a thread uses", bilal.call("PUT", here)[0] == 404)
check("a fact is left out of one thread", asha.call("PUT", here)[0] == 204)
_, got = ask(question, threadId=thread)
check("that thread no longer uses it", got["facts"] == 0, got)
_, got = ask(question)
check("a new thread does", got["facts"] == 1, got)
asha.call("DELETE", here)

second, eighteen, shorter = (
    str(uuid.uuid4()),
    str(uuid.uuid4()),
    "The warranty for the loom runs for 12 months from delivery.",
)
code, got = save("The warranty for the loom runs for 18 months from delivery.", eighteen)
if not got["saved"]:  # the words "eighteen" and 18 look different to our code; the lawyer says both are right
    both = [{"factId": got["against"]["id"], "how": "both"}]
    code, got = save("The warranty for the loom runs for 18 months from delivery.", eighteen, settled=both)
check("two facts can both be right", code == 200 and got["saved"], (code, got))
settled = []
code, got = save(shorter, second)
check("a fact that disagrees is not saved", code == 200 and not got["saved"] and got["against"], (code, got))
while not got["saved"]:
    settled.append({"factId": got["against"]["id"], "how": "replace"})
    code, got = save(shorter, second, settled=settled)
left = {f["text"] for f in asha.call("GET", facts)[1]["facts"]}
check(
    "the new one takes its place",
    shorter in left and "The warranty for the loom runs for 18 months from delivery." not in left,
    left,
)
check("a colleague cannot delete it", bilal.call("DELETE", f"/api/agents/v1/facts/{second}")[0] == 404)
check("a fact is deleted", asha.call("DELETE", f"/api/agents/v1/facts/{second}")[0] == 204)

mine, own = "/api/core/v1/preferences", str(uuid.uuid4())
check("a preference is saved", asha.call("POST", mine, {"id": own, "text": "Begin with the conclusion."})[0] == 204)
check("nobody else sees it", own not in [p["id"] for p in bilal.call("GET", mine)[1]["preferences"]])
check("nobody else can delete it", bilal.call("DELETE", f"{mine}/{own}")[0] == 404)
_, got = ask(question)
check("a question is answered with it", got["status"] in ("answered", "nothing_found"), got["status"])
check("it is deleted", asha.call("DELETE", f"{mine}/{own}")[0] == 204)
finish()
