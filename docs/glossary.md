# Glossary: one name for each thing

Each thing in legalAI has one name, and that name is used on screen, in the code,
in the API and contracts, in the database and in the guide. Where the screen and
the code used to differ, the screen's word won. `make check-names` fails, and so
does CI, when an old name comes back.

| Thing | Screen | API | Database | Go and TypeScript | Old name |
|---|---|---|---|---|---|
| A case of a client | matter | `/matters/{matterId}`, `matterId` | `core.matters`, `matter_id`, `matter_members`, `matter_groups`, `matter_access` | `Matter`, `matterID` | project |
| A person in a firm | person, People | `/people/{personId}`, `personId` | `core.people`, `person_id` | `Person`, `PersonID()` | user |
| A file of a matter | file, Files tab | `/matters/{id}/files`, `fileId`, `fileIds`, `fileName` | `core.files`, `file_id`, `file_name` | `MatterFile` | document |
| A problem in the files | Problems, under Findings | `/matters/{id}/problems`, `/problem-runs/{runId}`, agent tool `propose_problem` | `agents.problems`, `problem_runs`, `problem_files` | `Problem`, package `problems` | issue, finding (agent tool) |
| A date to check | Dates to check, under Findings | `/matters/{id}/date-checks`, `/date-checks/{id}`, `dateChecks` | `agents.date_checks` | `DateCheck` | finding |
| A time limit | time limit | `/time-limits/{id}`, `timeLimits`, `timeLimit` | `agents.time_limits`, `time_limit_id` | `TimeLimit` | limit |
| The activity log | Activity | `/activity`, `/matters/{id}/activity`, action `activity.opened` | `core.activity` | `Activity`, `ActivityEntry`, `ActivityKind` | audit event, log |
| A contract review | Contract reviews tab, `/matters/{id}/contract-reviews` | `/matters/{id}/contract-reviews`, `/contract-reviews/{reviewId}` | `agents.contract_reviews` | `ContractReview` | contracts |
| A paragraph of a draft | paragraph | `/draft-sections/{id}/paragraphs`, `/draft-paragraphs/{paragraphId}`, `paragraphs` | `agents.draft_paragraphs`, `paragraph_id` | `DraftParagraph` | draft block |
| A model call | AI record lists model calls | `/matters/{id}/model-calls`, action `model_call.opened` | `modelgw.model_calls`, `model_call_sources` | package `modelcalls` | record |
| Building a chronology | chronology | `/matters/{id}/chronology-runs`, `/chronology-runs/{runId}`, `chronologyRuns` | `agents.chronology_runs` | `ChronologyRun` | run |
| An ethical wall | Ethical walls | `/ethical-walls` | `core.ethical_walls` | `EthicalWall` | wall |
| A legal hold | Legal holds | `/legal-holds` | `core.legal_holds` | `LegalHold` | hold |
| The law review | Law review | `/law-review`, `/law-review-codes` | `corpus` tables | `LawReview`, package `lawreview` | review |
| A firm | firm | firm | firm | package `firmdb` | tenant |

These already had one name and keep it: client, thread, question, answer paragraph,
table with its rows, columns and cells, draft and section, memory note, group, the
firm library and its templates, clauses and playbooks, sign-in and usage.

## Rules
- A person's identity in a variable is `who`.
- The Findings and Work tabs, and the Workspaces page, name places on screen, not
  things in the data. The Findings tab holds problems and dates to check, and its
  export keeps the tab's name, `/matters/{id}/findings/export`.
- A lawyer's decision names its thing as the table above does: `time_limit`,
  `date_check`, `problem`, `paragraph`.
- On screen, the box that says a request failed is `ErrorNote`, so `Problem` means
  only a problem found in the files.
- "Issue" stays where it means something else: a key issued at sign-in
  (`authz.Issue`), and court words such as "issue of process" and "facts in issue".
- "Finding" stays in the corpus, where it is what a judgment says happened to an
  older one.
- Words from outside standards stay as the standard has them: a message's `user`
  role in a model's API, SCIM's `User`, OpenID Connect's `userinfo`.
- A file's type is `MatterFile` in code, since the browser already has its own `File`.
- "Document" stays where it means something else: the document open in Word, the
  parts of a `.docx`, a draft as a legal document, the `documents` agent recipe that
  writes them, and `contracts/document-format`, the shape of a file's text after reading.
  The storage bucket keeps its name, `S3_DOCUMENTS_BUCKET`, until the cloud set-up is made.
- Words sent to a model may say "document", as a lawyer would; the screen says file.
- A new thing gets its name here first, then on screen, in the contracts, the
  database and the code, all the same.
