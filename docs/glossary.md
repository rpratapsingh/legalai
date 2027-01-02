# Glossary: one name for each thing

Each thing in legalAI has one name, and that name is used on screen, in the code,
in the API and contracts, in the database and in the guide. Where the screen and
the code would differ, the screen's word wins.

| Thing | Screen | API | Database | Go and TypeScript |
|---|---|---|---|---|
| A case of a client | matter | `/matters/{matterId}`, `matterId` | `core.matters`, `matter_id`, `matter_members`, `matter_groups`, `matter_access` | `Matter`, `matterID` |
| A person in a firm | person, People | `/people/{personId}`, `personId` | `core.people`, `person_id` | `Person`, `PersonID()` |
| A file of a matter | file, Files tab | `/matters/{id}/files`, `fileId`, `fileIds`, `fileName` | `core.files`, `file_id`, `file_name` | `MatterFile` |
| A problem in the files | Problems, under Findings | `/matters/{id}/problems`, `/problem-runs/{runId}`, agent tool `propose_problem` | `agents.problems`, `problem_runs`, `problem_files` | `Problem`, package `problems` |
| A date to check | Dates to check, under Findings | `/matters/{id}/date-checks`, `/date-checks/{id}`, `dateChecks` | `agents.date_checks` | `DateCheck` |
| A time limit | time limit | `/time-limits/{id}`, `timeLimits`, `timeLimit` | `agents.time_limits`, `time_limit_id` | `TimeLimit` |
| The activity log | Activity | `/activity`, `/matters/{id}/activity`, action `activity.opened` | `core.activity` | `Activity`, `ActivityEntry`, `ActivityKind` |
| A contract review | Contract reviews tab, `/matters/{id}/contract-reviews` | `/matters/{id}/contract-reviews`, `/contract-reviews/{reviewId}` | `agents.contract_reviews` | `ContractReview` |
| A paragraph of a draft | paragraph | `/draft-sections/{id}/paragraphs`, `/draft-paragraphs/{paragraphId}`, `paragraphs` | `agents.draft_paragraphs`, `paragraph_id` | `DraftParagraph` |
| A model call | AI record lists model calls | `/matters/{id}/model-calls`, action `model_call.opened` | `modelgw.model_calls`, `model_call_sources` | package `modelcalls` |
| Building a chronology | chronology | `/matters/{id}/chronology-runs`, `/chronology-runs/{runId}`, `chronologyRuns` | `agents.chronology_runs` | `ChronologyRun` |
| An ethical wall | Ethical walls | `/ethical-walls` | `core.ethical_walls` | `EthicalWall` |
| A legal hold | Legal holds | `/legal-holds` | `core.legal_holds` | `LegalHold` |
| A sum in an answer | the sum with its working | `calculation` | `research.paragraphs.calculation` | `Calculation`, package `sums` |
| A table in an answer | the table in the answer | `table` | `research.paragraphs.answer_table` | `AnswerTable`, `writer.Table` |
| A saved instruction a person runs | skill, My skills, `/` in the ask box | `/skills/{skillId}`, `skillId`, `skill`, library kind `skill` | `core.skills`, `research.questions.skill`, `agents.tasks.skill` | `Skill`, package `skills` |
| The layout a skill follows | format | `format`, `/files/{fileId}/format` | `core.skills.format` | `Format`, `WordFormat`, package `format` |
| The files a question may read | Sources | `fileIds` | `file_ids` | `Files`, `fileIds` |
| A thread a question names | the thread, after an `@` | `readThreads` | `read_threads` | `Threads`, `readThreads` |
| A better wording of a question | a clearer way to ask it | `/clearer-question` | not kept | package `clearer` |
| A plan the lawyer approves | the plan, Plan it first | `planFirst`, `/tasks/{taskId}/plan`, `proposedPlan`, `planDecision` | `agents.tasks.plan_first`, events `proposed_plan`, `plan_decision` | `ProposedPlan`, `tasks.Plan` |
| A rule of the firm for every answer | Review rules, in the Control center | `/review-rules`, `reviewRules` | `core.review_rules` | `ReviewRule`, package `reviewrules` |
| What the other side could argue | Counterview | `kind: counterview`, `counterpoint` | event `counterpoint`, recipe `counterview` | `Counterpoint`, `writer.Against` |
| The check of a whole answer by another model | a second reader | `secondReading` | event `second_reading`, model job `second_reader` | `SecondReading`, `writer.Reread` |
| A document written without a template | document, Made by legalAI | `kind: document`, `/matters/{id}/written-documents`, `/written-documents/{documentId}`, `writtenDocument` | `agents.written_documents`, `written_versions`, event and recipe `written_document` | `WrittenDocument`, package `written` |
| A thread without a matter | a question of law, No matter | `/questions`, no `matterId` | `research` rows whose `matter_id` is empty | `uuid.Nil` as the matter |
| Another matter a thread may read | a second matter, Add a matter, Compare with another matter; Two matters in one thread in the Control center | `secondMatterId`, `/two-matters`, `twoMatters` | `second_matter_id`, `core.firms.two_matters`, `core.matters_read_together` | `Second`, `secondMatterId` |
| A search that leaves the firm | an outside search, Outside searches in the Control center | `/outside-searches`, `outsideSearches`, `searches` on a plan | `core.firms.outside_searches`, `core.firms.outside_sources`, `core.outside_searches` | package `outside`, `OutsideSearch` |
| What an outside search found | a lead, never a source | `leads` | event `outside_search` | `Lead`, `OutsideLead` |
| The only service that reaches the internet | not shown | none | none | service and package `outbound` |
| Files from SharePoint or OneDrive | SharePoint link; SharePoint and OneDrive in Settings and under Sign-in | `/microsoft`, `/matters/{matterId}/link` | `core.microsoft_firms`, `core.microsoft_accounts`, `core.microsoft_sign_ins` | package `microsoft`, `libs/go/graph` |
| Where such a file came from | from firm.sharepoint.com | `cameFrom` | `core.file_origins` | `CameFrom` |
| A matter for which nothing is searched outside | Never search outside | `/matters/{matterId}/kept-inside`, `keptInside` | `core.matters_kept_inside` | `KeptInside` |
| A case as its court's site shows it | the court's record, Start from a court record | `/courts`, `/court-record` | not kept | `CourtRecord` |
| Figures about questions and tasks, without their words | Technical | `/technical/questions`, `/technical/tasks`, `/technical/models` | views `admin_questions`, `admin_tasks`, `admin_task_tools`, `admin_calls` | `Technical` |
| One kind of work a model does for a question | stage | `stages`, `job` | `job` | `WorkStage` |
| A thread kept at the top | pinned, the star | `/threads/{threadId}/pin`, `pinned` | `research.thread_pins` | `ListedThread` |
| Everything a person can find | Search | `/search`, `/threads/search` | not kept | `Search`, `SearchThreads` |
| What waits for a person, and what is new for them | the bell, Waiting for you | `/waiting`, `news`, `/waiting/seen` | `agents.waiting_seen` | `News` |
| What a person sets for themselves | Settings | `/preferences`, `/sessions`, `/auth/password` | `core.preferences`, `core.sessions` | `Settings` |
| How two files of a matter belong together | Related files, Find related files, Map | `/file-relations`, `/relation-runs/{runId}` | `agents.file_relations`, `relation_runs`, `relation_files` | `FileRelation`, package `relations` |
| Words in a file that name another paper | not shown by itself | none | `agents.mentions` | `mention` |
| The law review | Law review | `/law-review`, `/law-review-codes` | `corpus` tables | `LawReview`, package `lawreview` |
| A firm | firm | firm | firm | package `firmdb` |

These have one name too: client, thread, question, answer paragraph,
table with its rows, columns and cells, draft and section, case fact, preference, group, the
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
- On screen, a document legalAI wrote without a template is a document, because that is what a
  lawyer calls a letter. Everywhere else its full name is written document.
- Words sent to a model may say "document", as a lawyer would; the screen says file.
- "Link" stays a download link, a SharePoint link or a link on a page. Two files that
  belong together have a file relation. Only an exact or confirmed one guides an answer,
  a draft or the agent, through package `related`.
- The Claude trial is the run that judges answers with Claude directly, on invented papers and public
  law. Its model profile is `claude-trial`. "Trial" stays a court's trial everywhere else.
- A new thing gets its name here first, then on screen, in the contracts, the
  database and the code, all the same.
