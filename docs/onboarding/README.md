# First day

1. `make setup`, then `make up`, then `make check-stack`. `make table-models` fetches the two models that find tables on a page (365 MB, once); without them tables are read as plain lines.
2. `make load-sample` fetches about 1,000 public Supreme Court judgments. It needs `make dev` running, and indexing takes about 40 minutes on an M3. `make index-law` then adds the 10,000 most-cited judgments after `make load-all`; it can be stopped and run again.
3. `make dev`, then open http://127.0.0.1:8080. Sign in as `asha@example.test` with the password `local-only`.
4. `make evals-agent` scores the agent on invented files, after any change to its rules, tools or model.
5. `make lint` checks Go, TypeScript and Python as CI does; `make format` fixes the format. `make test` runs every test. `make test-flow` uses the product through the real gateway, and kills services on the way.

Changing the chart or Terraform? `make infra-check` takes seconds. `make images cluster-up cluster-test` runs the product on a throwaway cluster, and `make cluster-down` deletes it. Image builds fill the container engine's disk over time; `docker-buildx prune` frees it.

Uploads are not scanned for malware locally, because the scanner needs about 1 GB. To turn it on, see `scanner` in `infra/local/compose.yaml`.

While working: `make restart S="research web"` rebuilds only those. Logs are in `data/logs`.

## What to expect from local answers
The local models are tiny. They show that the parts work together, not how good the answers are. Two things look like bugs and are not:
- About half of the questions about judgments end with "nothing found", because the model misquotes its source and the checker removes the paragraph.
- The chronology sorts nearly every date as an event.

## Where things are
| You want to change | Look in |
|---|---|
| Who can see what | `services/core/migrations`, then the row rules in each service's own migrations |
| How an answer is written and checked | `services/research/internal/answer`, `internal/verifier` |
| How a file is read | `services/ingest/internal/reading` (order of steps), `services/docproc` (`extract.py` picks the way, `ocr.py` reads, `tables.py` finds cells, `figures.py` reads figures again). `infra/local/score_ocr.py` measures it |
| Folders, search and passwords in Files | `services/core/internal/api/vault.go` (who may do it), `services/ingest/internal/unlock` (opening a locked file), `apps/web/src/files.tsx` |
| Word files: reading, tracked changes, drafts | `libs/go/docx` (the engine), `services/ingest/internal/word` (the service, in a process of its own) |
| How a file is scanned for malware | `services/ingest/internal/scan` (the scanner), `reading.go` (what happens next) |
| How a file is shown | `apps/web/src/viewer.tsx` (the page), `pdf.ts` (pdf.js), `marks.ts` (finding the cited words) |
| What the agent can do | `recipes/agents` (rules and limits), `services/agents/internal/tasks` (tools and loop), `apps/web/src/task.tsx` (how it is shown) |
| A long task | `recipes/` (what it does), `services/agents/internal/runs` (how it runs) |
| The panel inside Word | `apps/word-addin` (`place.ts` decides where edits belong, `word.ts` makes them; `make dev` shows it beside a stand-in for Word at /word-addin/index.html), `services/core/internal/signin/addin.go` (its key) |
| How the screens look | `libs/ts/ui` (colours, type, shared parts), then `apps/web/src/shell.tsx` (sidebar) and `matter.tsx` (tabs) |
| Which model does a job | `config/models.*.yaml` |
| What later judgments did to a case | `services/corpus/internal/citator` (the rules), `services/corpus/internal/lawreview` and `apps/web/src/lawreview.tsx` (the queue for our own lawyers; sign in as `reviewer@example.test`) |
| What an old criminal law section became | `services/corpus/codes` (the rows), then `corpus load-codes` and `corpus score-codes`; `library/othercode.go` uses them in search |
| What a section of an Act said on a day | `services/corpus/internal/acts` (what a file must hold), `library/acts.go` (the lookup), `evals/acts` (an invented Act). Load one with `corpus load-act` |
| What one service says to another | `contracts/`, then `go generate ./...` and `pnpm run generate` |
