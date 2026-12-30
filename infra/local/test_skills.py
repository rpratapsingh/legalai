"""A skill through the real gateway: whose it is, how its format is taken from a Word file,
how the firm comes to share it, and that a question and the agent both run it.

With MUST_PROPOSE=1 the model is the played one.
"""

import sys
import uuid

from checks import check, failures, wait
from person import Person
from samples import add, word

CORE = "/api/core/v1"
new = lambda: str(uuid.uuid4())
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
nina = Person().sign_in("nina@north.test", email="nina@north.test")
_, client = asha.call("POST", CORE + "/clients", {"name": "Quillfeather Looms"})
_, matter = asha.call(
    "POST",
    CORE + "/matters",
    {"clientId": client["id"], "name": "Skill test", "kind": "litigation", "opposingParty": "Marrowby Mills"},
)
docs = f"{CORE}/matters/{matter['id']}/files"
LETTER = [
    "14 August 2026",
    "To Marrowby Mills, Plot No. 18, Zedpur 560058",
    "Dear Sirs,",
    "Under instructions from Quillfeather Looms and Mr. Rohan Tamsworth, we write about the invoice of Rs. 18,40,000/-.",
    "The warranty for the loom runs for eighteen months from the day of delivery.",
    "Yours faithfully,",
]
add(asha, docs, "letter.docx", word(LETTER))
file = wait("the file", lambda: next((f for f in asha.call("GET", docs)[1]["files"] if f["status"] == "ready"), None))

at = f"{docs}/{file['id']}/format"
code, taken = asha.call("GET", at)
text = taken.get("text", "")
print("       ", text.replace("\n", "\n        "))
check("a format is taken from the Word file", code == 200 and "Dear Sirs," in text and "[[" in text, (code, taken))
left = [w for w in ("Quillfeather", "Marrowby", "Tamsworth", "Zedpur", "18,40", "2026", "560058") if w in text]
check("no name, date, amount or number is left", not left, left)
check("a colleague outside the matter cannot take it", bilal.call("GET", at)[0] == 404)
check("nor can an admin", admin.call("GET", at)[0] == 404)

one, first, name = new(), new(), "Warranty note " + new()[:6]
path = f"{CORE}/skills/{one}"
skill = {"name": name, "text": "Say how long the warranty for the loom runs.", "format": "", "fromMatter": False}
check("a lawyer saves a skill", asha.call("PUT", path, skill)[0] == 204)
check("a second one with the name is refused", asha.call("PUT", f"{CORE}/skills/{new()}", skill)[0] == 409)
mine = lambda who: [s["id"] for s in who.call("GET", CORE + "/skills")[1]["skills"]]
firm = lambda who: [s["id"] for s in who.call("GET", CORE + "/skills")[1]["firm"]]
check("it is theirs alone", one in mine(asha) and not any(one in mine(p) + firm(p) for p in (bilal, admin, nina)))

bilal_id = bilal.call("GET", CORE + "/me")[1]["id"]
asha.call("PUT", f"{CORE}/matters/{matter['id']}/members/{bilal_id}", {"role": "editor"})
research, agents = (f"/api/{s}/v1/matters/{matter['id']}" for s in ("research", "agents"))
ask = lambda: {"id": new(), "text": name, "confirmed": True, "lookIn": "files", "skillId": one}
code, asked = asha.call("POST", research + "/questions", ask())
check("a question runs it", code == 202, (code, asked))
end = list(asha.stream(f"/api/research/v1/questions/{asked['questionId']}/events"))[-1]
code, thread = bilal.call("GET", f"/api/research/v1/threads/{asked['threadId']}")
q = thread["questions"][0]
check("the search looks for what the skill says, not for its name", len(q["sourcesRead"]) > 0, (end, q["status"]))
check("a colleague on the matter sees only its name", q.get("skill") == {"id": one, "name": name}, q.get("skill"))
check("its words are not in the thread", skill["text"] not in str(thread))
check("a colleague cannot run it", bilal.call("POST", research + "/questions", ask())[0] == 404)
task = lambda: {"id": new(), "text": name, "confirmed": True, "skillId": one}
check("nor hand it to the agent", bilal.call("POST", agents + "/tasks", task())[0] == 404)
code, made = asha.call("POST", agents + "/tasks", task())
check("the agent runs it", code == 202, (code, made))
status = list(asha.stream(f"/api/agents/v1/tasks/{made['taskId']}/events"))[-1][1]["status"]
ran = bilal.call("GET", f"{agents}/threads/{made['threadId']}/tasks")[1]["tasks"][0]
check(f"and comes to an end: {status}", status in ("answered", "nothing_found"), status)
check("its task names the skill and no more", ran.get("skill") == {"id": one, "name": name}, ran.get("skill"))

asha.call("POST", CORE + "/preferences", {"id": new(), "text": "Zebra style " + name})
_, liked = asha.call("POST", research + "/questions", ask())
list(asha.stream(f"/api/research/v1/questions/{liked['questionId']}/events"))


def record(who):
    """Every word the AI record shows this person about this matter."""
    calls = who.call("GET", research + "/model-calls")[1]["calls"]
    return " ".join(str(who.call("GET", f"{research}/model-calls/{c['id']}")[1]) for c in calls)


seen = record(bilal)
check("the AI record shows a colleague neither the skill's words", skill["text"] not in seen and name in seen)
check("nor the asker's preferences", "Zebra style" not in seen and "Only the person who asked can read this" in seen)
seen = record(asha)
check("and shows the asker both", skill["text"] in seen and "Zebra style" in seen and "own words}}" not in seen)
for p in asha.call("GET", CORE + "/preferences")[1]["preferences"]:
    if p["text"].startswith("Zebra style"):
        asha.call("DELETE", f"{CORE}/preferences/{p['id']}")

check("its owner shares it", asha.call("POST", path + "/share", {"versionId": first})[0] == 204)
decide = lambda who: who.call(
    "POST", f"{CORE}/library-versions/{first}/decision", {"approve": True, "note": "", "reviewBy": "2099-01-01"}
)[0]
check("nobody is offered it yet", one not in firm(bilal))
check("neither its owner nor an admin can approve it", (decide(asha), decide(admin)) == (400, 404))
check("a library approver does", decide(bilal) == 204 and one in firm(bilal) and one in firm(admin))
check("another firm is not offered it", one not in firm(nina))
code, asked = bilal.call("POST", research + "/questions", ask())
check("now a colleague runs it", code == 202, (code, asked))
list(bilal.stream(f"/api/research/v1/questions/{asked['questionId']}/events"))
check("its owner deletes it and the firm keeps its copy", asha.call("DELETE", path)[0] == 204 and one in firm(asha))
bilal.call("PUT", f"{CORE}/library/{one}/retired", {"retired": True})
check("a retired one runs no more", bilal.call("POST", research + "/questions", ask())[0] == 404)

print(f"\n{len(failures)} failed")
sys.exit(1 if failures else 0)
