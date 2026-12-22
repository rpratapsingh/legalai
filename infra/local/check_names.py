"""Finds names that docs/glossary.md replaced, in code, contracts, migrations and
settings. Prose, generated code and outside standards are left alone.

It fails CI when one comes back. An exception is written next to its name, with
the reason the old word is right there.
"""

import pathlib
import re
import sys

root = pathlib.Path(__file__).resolve().parents[2]
WHERE = ["services", "libs", "apps", "contracts", "infra", "recipes", "config", "evals", "Makefile", ".env.example"]
# The SCIM package speaks the SCIM standard, whose resource is a User.
SKIP = re.compile(
    r"(/scim/|\.terraform/|/gen/|\.gen\.ts$|\.pb\.go$|/gen\.go$|node_modules|/\.venv/|/dist/|__pycache__|check_names\.py$|\.(webp|png|pdf|docx|lock|sum)$)"
)

# Old name: what replaces it, the pattern, and lines where the old word is right,
# such as a message's "user" role in a model's API or SCIM's User resource.
OLD = {
    "project": (
        "matter",
        r"\b[Pp]roject(s|_id|Id|ID|IDs|_access|_members|_groups|Access|Members|Groups)?\b",
        r"go\.mod|legalai\.local|module |pyproject|\[project\]|no-install-project|vbaProject|opensearchproject",
    ),
    "user": (
        "person",
        r"\b([Uu]sers?|user_id|userId|UserID|user_ids)\b",
        # Standards keep their word: a model's user turn, SCIM and its "user sync" on
        # screen, OpenID Connect, a PDF's user password, a server's login user.
        r"ROLE_USER|role.{0,4}user|\"user\"|scim|SCIM|userName|userinfo|[Uu]ser-[Aa]gent|User:|Users,|app_|USER|getpass|aws"
        r"|[Uu]ser sync|user turn|user-event|userEvent|user, owner|name: users|user=\$!|\$user|User clamav|user-data-dir|url\.UserPassword",
    ),
    "document": (
        "file",
        r"\b(core\.documents|document_id|document_ids|documentId|DocumentId|DocumentID|document_name|documentName|DocumentName"
        r"|ListReadyDocuments|DocumentJobService|document\.(added|moved|opened|saved|trashed|restored|erased|unlocked|edited))\b"
        r"|/matters/[^/\s\"'`]+/documents\b",
        r"",
    ),
    # A key is issued at sign-in, and court papers speak of "the issue of process"
    # and "facts in issue": those are not a problem found in the files.
    "issue": (
        "problem",
        r"\b([Ii]ssues?|issue_runs|issue_files|issue_id|IssueRun|IssueKind|IssueList|find_issues|propose_finding)\b|/issue-runs\b",
        r"[Ii]ssuer|issued|GitHub|authz\.Issue|\bIssue(Reviewer)?\(|\bissue\(key|// Issue|issue of|issue the|in issue|\|issue\|",
    ),
    # The Findings tab is a place and keeps its name, and the corpus has findings
    # of its own: what a judgment says happened to an older one.
    "finding": (
        "date check",
        r"\b(agents\.findings|findings_\w+|FindingList|FindingKind|listFindings|reviewFinding)\b|/findings/\{|/v1/matters/\{matterId\}/findings[\"`]",
        r"",
    ),
    "audit_events": ("activity", r"\baudit_events\b|/v1/log\b|/matters/[^/\s\"'`]+/log\b|\blog\.opened\b", r""),
    "draft block": (
        "draft paragraph",
        r"\b(draft_blocks|block_id|blockId|BlockId|BlockID|DraftBlock\w*)\b|/draft-blocks\b|/draft-sections/[^/\s]+/blocks\b",
        r"",
    ),
    "limits": ("time limits", r"\bagents\.limits\b|/v1/limits/|\blimit_id\b", r""),
    "runs": ("chronology runs", r"\bagents\.runs\b|/v1/runs/|/v1/matters/\{matterId\}/runs\b", r""),
    "contracts": (
        "contract reviews",
        r"/v1/contracts/|/v1/matters/\{matterId\}/contracts\b|\$matterId/contracts\b",
        r"",
    ),
    "review": ("law review", r"/v1/review(-codes)?\b", r""),
    "holds": ("legal holds", r"\bcore\.holds\b|/v1/holds\b", r""),
    "walls": ("ethical walls", r"/v1/walls\b", r""),
    "tenantdb": ("firmdb", r"\btenantdb\b", r""),
    "records": (
        "model calls",
        r"\bmodelgw/internal/records\b|\brecords\.(Store|Server|Call)\b|\bmodelgw\.(calls|call_sources)\b|\brecord\.opened\b",
        r"",
    ),
}


def main():
    found = {k: {} for k in OLD}
    for top in WHERE:
        base = root / top
        paths = [base] if base.is_file() else base.rglob("*")
        for p in paths:
            rel = str(p.relative_to(root))
            if not p.is_file() or SKIP.search(rel):
                continue
            try:
                text = p.read_text()
            except (UnicodeDecodeError, OSError):
                continue
            for line in text.splitlines():
                for name, (_, pattern, allowed) in OLD.items():
                    if re.search(pattern, line) and not (allowed and re.search(allowed, line)):
                        found[name][rel] = found[name].get(rel, 0) + 1
    total = 0
    for name, files in found.items():
        n = sum(files.values())
        total += n
        if n:
            worst = ", ".join(f"{f} {c}" for f, c in sorted(files.items(), key=lambda x: -x[1])[:3])
            print(f"{name:13} -> {OLD[name][0]:16} {n:6} lines in {len(files):4} files  e.g. {worst}")
    print(f"\n{total} lines still use an old name")
    sys.exit(1 if total else 0)


main()
