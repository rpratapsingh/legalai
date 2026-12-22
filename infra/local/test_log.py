"""Uses a matter full of one odd word, and checks the activity log tells who did what and never that word."""

import io
import uuid
import zipfile

from checks import check, finish, wait
from person import BASE, Person
from samples import TYPED, add, typed_pdf

CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
ODD = "Quixomber"
asha, bilal, admin = (Person().sign_in(n) for n in ("asha", "bilal", "admin"))
_, client = asha.call("POST", CORE + "/clients", {"name": f"Log Test Client {uuid.uuid4().hex[:6]}"})
_, matter = asha.call("POST", CORE + "/matters", {"clientId": client["id"], "name": "Loom papers", "kind": "contract"})
at = f"{CORE}/matters/{matter['id']}"
docs = at + "/files"
add(asha, docs, f"{ODD} agreement.pdf", typed_pdf([*TYPED, f"The {ODD} loom is delivered within ten days of notice."]))
file = wait("the file", lambda: (d := asha.call("GET", docs)[1]["files"][0])["status"] == "ready" and d or None)
asha.call("POST", at + "/folders", {"name": f"{ODD} folder"})
code, hits = asha.call("POST", at + "/files/search", {"query": f"{ODD} loom"})
check("the file is found by its words", code == 200 and hits["hits"], (code, hits))
passage = hits["hits"][0]["passageId"]
for _ in range(2):
    check("a source opens", asha.call("GET", f"{RESEARCH}/matters/{matter['id']}/file-passages/{passage}")[0] == 200)
check("the file opens", asha.call("POST", f"{docs}/{file['id']}/link")[0] == 200)
question = str(uuid.uuid4())
code, _ = asha.call(
    "POST",
    f"{RESEARCH}/matters/{matter['id']}/questions",
    {"id": question, "text": f"When is the {ODD} loom delivered under the contract?", "lookIn": "files"},
)
check("a question is asked", code == 202, code)
table = str(uuid.uuid4())
code, _ = asha.call(
    "POST",
    f"{AGENTS}/matters/{matter['id']}/tables",
    {
        "id": table,
        "title": f"{ODD} table",
        "columns": [{"title": ODD, "question": f"What about the {ODD} loom?", "kind": "text"}],
    },
)
check("a table is started", code == 202, code)
wait("the table", lambda: not asha.call("GET", f"{AGENTS}/tables/{table}")[1]["working"] or None)


def save(who, path):
    with who.web.open(BASE + path, timeout=30) as r:
        return zipfile.ZipFile(io.BytesIO(r.read()))


save(asha, f"{AGENTS}/tables/{table}/export?as=word")
code, log = admin.call("GET", f"{CORE}/activity?matter={matter['id']}")
said = [e["what"] for e in log["entries"]]
for what in (
    "Created the matter",
    "Uploaded a file",
    "Created a folder",
    "Searched the files",
    "Opened a source in a file",
    "Opened a file",
    "Asked a question",
    "Started filling a table",
    "Saved a table as Word",
):
    check(f"the log says: {what}", said.count(what) == 1, said)
check(
    "with the person, the matter and the client",
    {(e["who"], e["matter"], e["client"]) for e in log["entries"]}
    == {("asha@example.test", "Loom papers", client["name"])},
    log["entries"][:2],
)
check("the admin still cannot open the matter", admin.call("GET", at)[0] == 404)
check(
    "the owner reads the matter's own log",
    [e["what"] for e in asha.call("GET", at + "/activity")[1]["entries"]][-1] == "Created the matter",
)
check(
    "others do not",
    bilal.call("GET", at + "/activity")[0] == 404
    and bilal.call("GET", CORE + "/activity")[0] == 404
    and asha.call("GET", CORE + "/activity")[0] == 404,
)
book = save(admin, f"{CORE}/activity/export?matter={matter['id']}")
words = " ".join(book.read(n).decode(errors="replace") for n in book.namelist())
check("the Excel file holds the same", "Started filling a table" in words and "Loom papers" in words)
check("the odd word is nowhere in the log or the file", ODD.lower() not in (str(log) + words).lower())
latest = admin.call("GET", CORE + "/activity?kind=exports")[1]["entries"][0]
# One more than above: the owner read the log in between, which is an entry too.
check(
    "saving it is in the log",
    latest["what"] == f"Saved the activity log as Excel, {len(log['entries']) + 1} entries",
    latest,
)
finish()
