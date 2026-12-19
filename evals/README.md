# Evaluation sets

Lawyers own these files. Engineers may propose items; a lawyer approves them.

- `research.yaml`: questions with the judgment that should be found. `reviewed: false` means no lawyer has checked the item yet.
- `guard.yaml`: requests that must be allowed or refused.
- `baseline.*.json`: the last accepted scores. `make evals` compares against them.

Public law and invented facts only. Never a client's words, names or documents.
