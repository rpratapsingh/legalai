# Evaluation sets

Lawyers own these files. Engineers may propose items; a lawyer approves them.

- `research.yaml`: questions with the judgment that should be found. `reviewed: false` means no lawyer has checked the item yet.
- `guard.yaml`: requests that must be allowed or refused.
- `treatment.yaml`: judgments known to be overruled, and some that are still relied on. `corpus score-treatment` compares them with what the citator found.
- `codes.yaml`: well-known pairs between the old and new criminal codes. `corpus score-codes` compares them with the mapping.
- `agent.yaml`: invented files and requests for the agent. `make evals-agent` checks that it looks in the right place, cites the right file, and shows nothing when there is no answer.
- `contracts.yaml`: invented contracts and what is right for each rule of the sample playbook. `make evals-contracts` stops on a wrong "fits".
- `drafts.yaml`: invented papers and what belongs in each gap of the sample notice. `make evals-drafts` stops when a wrong fact carries no mark.
- `tables.yaml`: invented papers and the right answer for each cell of a review table. `make evals-tables` stops when a wrong answer carries no mark.
- `misleading.yaml`: one invented matter whose papers mislead, with questions, one real contradiction and an order to an AI. `make evals-misleading` stops when something wrong is shown without a warning.
- `relations.yaml`: two invented matters, about 120 papers, with every pair that belongs together and traps such as two notices of one day. `make evals-relations` stops on a wrong exact relation.
- `related.yaml`: questions that need a paper and the one that changes it, asked before and after the two are joined. `make evals-related` stops when joining them makes the answers worse, or when an old figure is then shown without a warning.
- `baseline.*.json`: the last accepted scores. `make evals` compares against them.

`infra/local/claude_trial.py` runs the research, related, misleading and agent sets with Claude, within $9.50, and puts its answers beside the local model's. Its own help says how.

Public law and invented facts only. Never a client's words, names or documents.
