"""Fills one invented matter in the second local firm, for screenshots and demos.

Everything goes through the real gateway, search and model, so a picture shows what
the app really gives. Only the approved library items are put in directly, because
approving needs a second person who can sign in. Prints the addresses to visit.
"""

import json
import subprocess
import sys
import uuid

from checks import wait
from person import Person
from samples import add, scanned_pdf, word

FIRM, NINA = "00000000-0000-4000-8000-000000000002", "44444444-4444-4444-8444-444444444444"
CORE, AGENTS, RESEARCH = "/api/core/v1", "/api/agents/v1", "/api/research/v1"
new = lambda: str(uuid.uuid4())
nina = Person().sign_in("nina@north.test", email="nina@north.test")


def post(path, body, *ok):
    code, made = nina.call("POST", path, body)
    assert code in (ok or (200, 201, 202, 204)), (path, code, made)
    return made


have = {p["email"]: p["id"] for p in nina.call("GET", CORE + "/people")[1]["people"]}
for mail, name in (
    ("arjun@north.test", "Arjun Example"),
    ("kavya@north.test", "Kavya Example"),
    ("devika@north.test", "Devika Example"),
):
    if mail not in have:
        have[mail] = new()
        post(CORE + "/people", {"id": have[mail], "email": mail, "name": name, "isAdmin": False})
nina.call("PUT", f"{CORE}/people/{NINA}", {"name": "Nina Example", "isAdmin": True, "active": True})
copy = f"""WITH src AS (SELECT i.kind, v.title, v.about, v.body, gen_random_uuid() item, gen_random_uuid() ver FROM core.library_items i JOIN core.library_versions v ON v.id=i.live_version
 WHERE i.id IN ('aaaaaaaa-0000-4000-8000-000000000001','aaaaaaaa-0000-4000-8000-000000000002','aaaaaaaa-0000-4000-8000-000000000003') AND NOT EXISTS (SELECT 1 FROM core.library_items x WHERE x.firm_id='{FIRM}')),
 a AS (INSERT INTO core.library_items (id,firm_id,kind,owner_id) SELECT item,'{FIRM}',kind,'{NINA}' FROM src RETURNING id),
 b AS (INSERT INTO core.library_versions (id,firm_id,item_id,number,title,about,body,state,made_by,decided_by,decided_at,review_by) SELECT ver,'{FIRM}',item,1,title,about,body,'approved','{NINA}','{have["arjun@north.test"]}',now(),(now()+interval '1 year')::date FROM src RETURNING item_id, id)
 SELECT count(*) FROM b;
 UPDATE core.library_items i SET live_version=v.id FROM core.library_versions v WHERE v.item_id=i.id AND i.firm_id='{FIRM}' AND i.live_version IS NULL AND v.state='approved';"""
subprocess.run(
    [
        "docker",
        "exec",
        "-i",
        "legalai-postgres-1",
        "psql",
        "-U",
        "postgres",
        "-d",
        "legalai",
        "-v",
        "ON_ERROR_STOP=1",
        "-q",
    ],
    input="SET CONSTRAINTS ALL DEFERRED;" + copy,
    text=True,
    check=True,
    stdout=subprocess.DEVNULL,
)
items = {i["kind"]: i["id"] for i in nina.call("GET", CORE + "/library")[1]["items"]}

there = {c["name"]: c["id"] for c in nina.call("GET", CORE + "/clients")[1]["clients"]}
matters = {p["name"]: p["id"] for p in nina.call("GET", CORE + "/matters")[1]["matters"]}
client = lambda name: there.get(name) or post(CORE + "/clients", {"name": name})["id"]
matter = lambda client, name, kind: (
    matters.get(name) or post(CORE + "/matters", {"clientId": client, "name": name, "kind": kind})["id"]
)
mills, other = client("Example Textiles"), client("Farah Example")
filled = "Lease of 21 River Street" in matters
matter(mills, "Purchase of the Jaipur mill", "due_diligence")
lease = matter(other, "Lease of 21 River Street", "contract")
name = "".join(sys.argv[1:]) or "Loom supply dispute"
assert name not in matters, "this matter is there already; give another name"
m = matter(mills, name, "litigation")
docs, base = f"{CORE}/matters/{m}/files", f"{AGENTS}/matters/{m}"
FILES = {
    "supply agreement.docx": word(
        [
            "Invented supply agreement of 9 January 2024 between Example Textiles (buyer) and Sample Looms (supplier).",
            "1. The supplier delivers six looms to the buyer's mill in Jaipur on or before 1 March 2024.",
            "2. The buyer pays Rs. 12,00,000 within forty five days of delivery.",
            "3. The supplier's liability under this agreement is not limited in any way other than by law.",
            "4. Either side may end this agreement on sixty days' written notice.",
            "5. Disputes go to a sole arbitrator sitting in Jaipur.",
        ]
    ),
    "amendment.docx": word(
        [
            "Invented amendment of 20 February 2024 between Example Textiles and Sample Looms.",
            "This amends the supply agreement dated 9 January 2024.",
            "The buyer pays Rs. 10,50,000 in place of Rs. 12,00,000. Nothing else changes.",
        ]
    ),
    "delivery record.docx": word(
        [
            "Invented delivery record of the Jaipur mill.",
            "Six looms arrived on 18 April 2024. The loom on line three stopped on 2 May 2024 and was never repaired.",
        ]
    ),
    "letter from the supplier.docx": word(
        [
            "Invented letter of Sample Looms to Example Textiles, dated 6 May 2024.",
            "All six looms were delivered on 1 March 2024 and work without fault.",
            "The buyer must pay within fifteen days of receipt of this letter.",
        ]
    ),
    "notice scan.pdf": scanned_pdf(
        [
            "Invented legal notice dated 14 June 2024.",
            "The cheque for four lakh fifty thousand rupees was returned unpaid.",
            "The bank gave the reason as insufficient funds.",
            "Pay the full amount within fifteen days of this notice.",
        ]
    ),
}
ids = {name: add(nina, docs, name, data) for name, data in FILES.items()}
LEASE = {
    "lease.docx": word(
        [
            "Invented lease between Farah Example, 7 Hill Road, Pune (landlord) and Dev Sample, 21 River Street, Pune (tenant), dated 9 January 2022.",
            "1. It covers the first floor of 21 River Street, Pune.",
            "2. Dev Sample pays a monthly rent of Rs. 30,000.",
        ]
    ),
    "rent record.docx": word(
        [
            "Invented rent record of Farah Example, made on 1 August 2026.",
            "Dev Sample has not paid the rent for June and July 2026. The total sum owed is Rs. 60,000.",
        ]
    ),
}
for name, data in () if filled else LEASE.items():
    add(nina, f"{CORE}/matters/{lease}/files", name, data)
for at in (docs, f"{CORE}/matters/{lease}/files"):
    wait("the files", lambda: all(d["status"] == "ready" for d in nina.call("GET", at)[1]["files"]) or None)
# The same scan uploaded twice: the second is marked as a copy and not read.
again = add(nina, docs, "notice scan.pdf", FILES["notice scan.pdf"])
wait(
    "the copy",
    lambda: any(d["id"] == again and d["status"] == "duplicate" for d in nina.call("GET", docs)[1]["files"]) or None,
)
for mail, role in (("arjun@north.test", "editor"), ("kavya@north.test", "viewer")):
    nina.call("PUT", f"{CORE}/matters/{m}/members/{have[mail]}", {"role": role})
teams = {g["name"]: g["id"] for g in nina.call("GET", CORE + "/groups")[1]["groups"]}
team = teams.get("Disputes team") or new()
nina.call("PUT", f"{CORE}/groups/{team}", {"name": "Disputes team"})
nina.call("PUT", f"{CORE}/groups/{team}/members/{have['arjun@north.test']}")
if not filled:
    post(
        CORE + "/ethical-walls",
        {
            "id": new(),
            "personId": have["devika@north.test"],
            "clientId": mills,
            "reason": "acted for the supplier before joining",
        },
    )
    post(CORE + "/legal-holds", {"id": new(), "clientId": other, "reason": "a court ordered the papers to be kept"})
post(base + "/facts", {"id": new(), "text": "We act for the buyer, Example Textiles."})
admin = Person().sign_in("admin")
for who in (nina, admin):  # saved once, however often this runs
    if "Begin with the conclusion." not in str(who.call("GET", CORE + "/preferences")[1]):
        said = {"id": new(), "text": "Begin with the conclusion."}
        assert who.call("POST", CORE + "/preferences", said)[0] < 300
kept = nina.call("GET", CORE + "/skills")[1]
SKILLS = {
    "Reply to a legal notice": (
        "Answer each point of the notice in turn. Say which paper supports each answer.",
        "To [[name of the advocate]]\nRe: your notice of [[date]]\n1. [[our answer to the first point]]\nYours faithfully",
    ),
    "List every date": ("List each date in the files, with what happened and the page it stands on.", ""),
    "Hearing note": ("Say what the hearing is for, what we ask, and what the other side will likely say.", ""),
}
for title, (text, layout) in SKILLS.items():
    if title not in [s["name"] for s in kept["skills"] + kept["firm"]]:
        body = {"name": title, "text": text, "format": layout, "fromMatter": False}
        assert nina.call("PUT", f"{CORE}/skills/{new()}", body)[0] == 204, title
rule = "Evidence before conclusions"
if rule not in [r["text"] for r in nina.call("GET", CORE + "/review-rules")[1]["rules"]]:
    post(CORE + "/review-rules", {"id": new(), "text": rule})

out = {
    "client": mills,
    "matter": m,
    "lease": lease,
    "files": ids,
    "playbook": items["playbook"],
    "template": items["template"],
    "threads": {},
}


def ask(name, look, *texts, **more):
    """The small local model finds nothing at times, so there are other ways to ask.
    Without a place to look it is a question of law without a matter."""
    for text in texts:
        said = {"id": new(), "text": text, "confirmed": True, **more}
        s = (
            post(f"{RESEARCH}/matters/{m}/questions", {**said, "lookIn": look})
            if look
            else post(f"{RESEARCH}/questions", said)
        )
        list(nina.stream(f"{RESEARCH}/questions/{s['questionId']}/events"))
        q = nina.call("GET", f"{RESEARCH}/threads/{s['threadId']}")[1]["questions"][-1]
        out["threads"][name] = s["threadId"]
        print(
            f"{name}: {q['status']} "
            + " | ".join(p["text"][:120] + (" (!)" if p.get("warning") else "") for p in q["paragraphs"]),
            file=sys.stderr,
        )
        if q["status"] == "answered":
            return
        if look == "files":
            out["threads"].setdefault("nothing", s["threadId"])


ask(
    "files",
    "files",
    "How many days' notice are needed to end the agreement?",
    "Where do disputes under the supply agreement go?",
    "What happened to the loom on line three?",
)
ask(
    "law",
    "law",
    "Can an employer withhold gratuity without an order?",
    "When may a court quash criminal proceedings?",
    "Is a confession made to a police officer admissible?",
)
ask(
    "warning",
    "files",
    "What sum does the buyer pay for the six looms?",
    "How much does the buyer pay under the supply agreement?",
)
ask(
    "own",
    None,
    "When may a court quash criminal proceedings?",
    "When is an arbitration award set aside?",
    "Can an employer withhold gratuity without an order?",
)
# On only while this one thread is made: the other pictures show the firm as it starts.
nina.call("PUT", CORE + "/two-matters", {"on": True})
ask(
    "both",
    "files",
    "What sum is owed or must be paid, and by whom?",
    "How much money must be paid?",
    "What sum must be paid under the agreement or the lease?",
    secondMatterId=lease,
)
nina.call("PUT", CORE + "/two-matters", {"on": False})
assert nina.call("PUT", f"{RESEARCH}/threads/{out['threads']['law']}/pin")[0] == 204
t = post(
    base + "/tasks",
    {"id": new(), "text": "When were the looms delivered, and when must the buyer pay?", "confirmed": True},
)
out["threads"]["agent"] = t["threadId"]
argued = {"text": "Must the buyer pay for the six looms?", "kind": "counterview"}
out["threads"]["counterview"] = post(base + "/tasks", {"id": new(), "confirmed": True, **argued})["threadId"]
letter = {"kind": "document", "length": "short"}
letter["text"] = "Write a letter to the supplier about the late delivery of the looms"
t = post(base + "/tasks", {"id": new(), "confirmed": True, **letter})
out["threads"]["document"] = t["threadId"]
planned = {"text": "Was the notice to the supplier sent in time?", "planFirst": True}
out["threads"]["plan"] = post(base + "/tasks", {"id": new(), "confirmed": True, **planned})["threadId"]
# As above: on only while this plan is drawn up.
sources = [s["id"] for s in nina.call("GET", CORE + "/outside-searches")[1]["sources"]]
nina.call("PUT", CORE + "/outside-searches", {"on": True, "sources": sources})
planned["text"] = (
    "Look outside for judgments on late delivery of machinery that Example Textiles bought for Rs 10,50,000"
)
t = post(base + "/tasks", {"id": new(), "confirmed": True, **planned})
out["threads"]["outside"] = t["threadId"]
wait(
    "the plan with a search",
    lambda: (
        nina.call("GET", f"{base}/threads/{t['threadId']}/tasks")[1]["tasks"][-1]["status"] not in ("queued", "working")
        or None
    ),
)
nina.call("PUT", CORE + "/outside-searches", {"on": False, "sources": []})
out["run"], out["table"], out["draft"], out["review"] = new(), new(), new(), new()
post(base + "/chronology-runs", {"id": out["run"], "recipe": "chronology"})
wait(
    "the chronology",
    lambda: (
        nina.call("GET", f"{AGENTS}/chronology-runs/{out['run']}")[1]["run"]["status"]
        in ("finished", "failed", "stopped")
        or None
    ),
)
post(base + "/relation-runs", {"id": new()}, 202, 400)  # 400: as below
wait(
    "the related files",
    lambda: nina.call("GET", base + "/file-relations")[1].get("run", {}).get("status", "working") != "working" or None,
    600,
)
post(base + "/problems", {"id": new()}, 202, 400)  # 400: legalAI is going over the matter by itself already
post(
    base + "/tables",
    {
        "id": out["table"],
        "title": "Terms in the papers",
        "columns": [
            {"title": "Date", "question": "What is the date of this document?", "kind": "date"},
            {"title": "Sum", "question": "What sum must the buyer pay?", "kind": "amount"},
            {"title": "Delivery", "question": "When were the looms delivered?", "kind": "date"},
            {"title": "Time to pay", "question": "Within how many days must the buyer pay?", "kind": "text"},
        ],
    },
)
post(
    base + "/contract-reviews",
    {"id": out["review"], "fileId": ids["supply agreement.docx"], "playbookId": items["playbook"]},
)
post(
    f"{AGENTS}/matters/{lease}/drafts",
    {"id": out["draft"], "title": "Notice to Dev Sample", "templateId": items["template"]},
)
post(f"{AGENTS}/drafts/{out['draft']}/write", {"id": new()})
quiet = lambda path: wait(path, lambda: (x := nina.call("GET", path)[1]) and not x["working"] and x or None, 600)
(
    quiet(f"{AGENTS}/tables/{out['table']}"),
    quiet(f"{AGENTS}/contract-reviews/{out['review']}"),
    quiet(f"{AGENTS}/drafts/{out['draft']}"),
)
wait("the problems", lambda: nina.call("GET", base + "/problems")[1]["run"]["status"] != "working" or None, 600)
wait(
    "the agent",
    lambda: all(w["status"] not in ("queued", "working") for w in nina.call("GET", base + "/work")[1]["work"]) or None,
    600,
)
print(json.dumps(out, indent=1))
