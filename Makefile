# Homebrew installs buildx as its own program; Docker Desktop and CI have it as a plugin.
BAKE := $(shell command -v docker-buildx || echo docker buildx) bake --load
SHELL := /bin/bash
export PATH := /opt/homebrew/bin:$(PATH)
COMPOSE := docker-compose -f infra/local/compose.yaml

.PHONY: help table-models lint format observe observe-down reset-firms load-firm load-report load-firm-drop setup up down check-stack test dev restart test-flow test-signin load-sample evals evals-agent evals-contracts evals-drafts evals-tables evals-misleading evals-relations evals-related pictures load index-law test-big word-manifest
help:        ## Show commands
	@grep -hE '^[a-z-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/\t/' | column -t -s $$'\t'
setup:       ## Create .env and start the container engine
	@python3 infra/local/setup_env.py
	@colima status >/dev/null 2>&1 || colima start --cpu 4 --memory 6 --disk 60
up: setup    ## Start the local stack and wait until it is healthy
	$(COMPOSE) up -d --wait
down:        ## Stop the local stack (data is kept)
	$(COMPOSE) down
observe:     ## Start the observe kit: Grafana, Prometheus, Loki, Jaeger, pgweb, OpenSearch Dashboards, Swagger UI
	$(COMPOSE) --profile observe up -d --wait prometheus loki alloy jaeger grafana pgweb search-ui api-docs
	@echo "started; restart make dev so traces go to Jaeger. Addresses and logins: the guide's Walkthrough tab"
observe-down: ## Stop the observe kit (what it collected is kept)
	$(COMPOSE) --profile observe stop prometheus loki alloy jaeger grafana pgweb search-ui api-docs
table-models: ## Fetch the two models that find tables on a page (365 MB, once)
	cd services/docproc && .venv/bin/python -m docproc.models ../../data/docling-models
lint:        ## Check Go, TypeScript and Python, names included. CI runs the same and fails on any error
	go tool -modfile=tools/go.mod golangci-lint run ./...
	go tool -modfile=tools/go.mod golangci-lint run -c .golangci-names.yml ./...
	pnpm exec biome ci .
	cd services/docproc && .venv/bin/ruff check docproc tests ../../infra/local && .venv/bin/ruff format --check docproc tests ../../infra/local
format:      ## Format Go, TypeScript and Python in place
	gofmt -w services libs recipes infra
	pnpm exec biome check --write .
	cd services/docproc && .venv/bin/ruff check --fix docproc tests ../../infra/local && .venv/bin/ruff format docproc tests ../../infra/local
reset-firms: ## Delete every firm's data here and start empty; keeps the law library: make reset-firms CONFIRM=yes
	CONFIRM=$(CONFIRM) services/docproc/.venv/bin/python infra/local/reset_firms.py
check-stack: ## Check every local service answers
	@bash infra/local/check.sh
test:        ## Run all Go checks and tests (needs `make up`)
	go vet ./... && go test ./...
dev:         ## Build and run every service (needs `make up` and Ollama)
	python3 infra/local/dev.py
restart:     ## Rebuild and restart some services: make restart S="research web"
	python3 infra/local/dev.py restart $(S)
word-manifest: ## Write the file that adds the panel to Word: make word-manifest HOST=app.example.in
	@test -n "$(HOST)" || { echo "say HOST=..., without https://"; exit 1; }
	@mkdir -p data && sed 's/ADDIN-HOST/$(HOST)/g' apps/word-addin/manifest.xml > data/legalai-word.xml && echo "data/legalai-word.xml"
images:      ## Build a container image for every service
	$(BAKE) -f infra/docker/bake.hcl
cluster-up:  ## Install the chart on a throwaway local cluster (needs `make up` and `make images`)
	infra/kind/up.sh
cluster-test: ## Run the flows, network, crash and live update checks in that cluster
	infra/kind/test.sh
cluster-down: ## Delete the throwaway cluster and everything in it
	kind delete cluster --name legalai
infra-check: ## Check the Terraform module and the chart. Nothing reaches AWS
	terraform fmt -recursive -check infra/terraform
	cd infra/terraform/cells/example && terraform init -backend=false -input=false >/dev/null && terraform validate
	cd infra/terraform/modules/cell && terraform init -backend=false -input=false >/dev/null && terraform test
	helm lint infra/helm/legalai --set secretName=legalai
	helm template legalai infra/helm/legalai --set secretName=legalai | python3 infra/helm/check_names.py
	docker run --rm --entrypoint promtool -v "$(CURDIR)/infra/monitoring:/m:ro" -w /m prom/prometheus:v3.17.0 check rules alerts.yaml
	docker run --rm --entrypoint promtool -v "$(CURDIR)/infra/monitoring:/m:ro" -w /m prom/prometheus:v3.17.0 test rules alerts.test.yaml
load:        ## Measure through the gateway, nothing else running. MIX=reading|working|admin uses the load firm
	@if [ -n "$(MIX)" ]; then go run ./infra/load/firm run -mix $(MIX); else go run ./infra/load; fi
load-firm:   ## Make legalai_load, an invented firm of 2,000 people, for make load MIX=...
	go run ./infra/load/firm seed
load-report: ## What took the load database's time in the last make load MIX=...
	go run ./infra/load/firm report
load-firm-drop: ## Delete legalai_load and everything in it: make load-firm-drop CONFIRM=yes
	CONFIRM=$(CONFIRM) go run ./infra/load/firm drop
test-flow:   ## Use the whole product through the real gateway (needs `make dev`)
	python3 infra/local/test_signin.py && python3 infra/local/test_ways.py && python3 infra/local/test_firms.py && python3 infra/local/test_people.py && python3 infra/local/test_library.py && python3 infra/local/test_research.py
	cd infra/local && python3 automatic.py off  # each flow looks at its own work; the two about it switch it on
	cd infra/local && MUST_ANSWER=1 ../../services/docproc/.venv/bin/python test_upload.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_kinds.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_reading.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_dashboard.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_chronology.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_facts.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_review.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_requisitions.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_relations.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_answers.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_asking.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_saved.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_plans.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_documents.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_skills.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_twomatters.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_technical.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_outside.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_sharepoint.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_navigation.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_tables.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_drafts.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_contracts.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_walls.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_log.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_deletion.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_usage.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_problems.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_agent.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_proposals.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_addin.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_reference.py
	cd infra/local && ../../services/docproc/.venv/bin/python test_records.py
	cd infra/local && python3 automatic.py on
test-big:     ## Read 10,000 invented pages and check every answer (needs `MODEL_PROFILE=big make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python -u test_big.py
evals:       ## Measure search, guardrails and answers against evals/ (needs `make dev`)
	go build -o bin/evals ./services/research/cmd/evals
	set -a; . ./.env; set +a; ./bin/evals
evals-contracts: ## Score contract reviews on evals/contracts.yaml (needs `make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python score_contracts.py
evals-drafts: ## Score drafts on evals/drafts.yaml (needs `make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python score_drafts.py
evals-tables: ## Score review tables on evals/tables.yaml (needs `make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python score_tables.py
evals-misleading: ## Score answers, findings and the chronology on papers that mislead (needs `make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python score_misleading.py
evals-relations: ## Score how files are found to belong together on evals/relations.yaml (needs `make dev`)
	set -a; . ./.env; set +a; SCORE_RELATIONS=1 go test -count=1 -timeout 30m -run TestScore -v ./services/agents/internal/relations
evals-related: ## Score answers that need a paper and the one that changes it, evals/related.yaml (needs `make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python score_related.py
pictures: ## New screenshots for the guide; NAME gives the invented matter a new name (needs `make dev` and Chrome)
	cd infra/local && ../../services/docproc/.venv/bin/python demo.py "$(NAME)" > ../../data/demo.json && node screenshots.mjs ../../data/demo.json ../../docs/screens
evals-agent: ## Score the agent on evals/agent.yaml (needs `make dev`)
	cd infra/local && ../../services/docproc/.venv/bin/python score_agent.py
load-sample: ## Download, load and index about 1,000 public judgments (needs `make dev`)
	go run ./services/corpus/cmd/fetch-sample
	cd services/docproc && uv run python -m docproc.extract ../../data/sc-sample ../../data/sc-text
	go build -o bin/corpus ./services/corpus/cmd/corpus
	set -a; . ./.env; set +a; ./bin/corpus migrate && ./bin/corpus load data/sc-sample data/sc-text && ./bin/corpus index
load-all:    ## Download every Supreme Court judgment (21 GB) and find later treatment
	go run ./services/corpus/cmd/fetch-sample -out data/sc-full -per-year 100000 -from 1950 -to 2025 -max-mb 500
	-cd services/docproc && uv run python -m docproc.extract ../../data/sc-full ../../data/sc-full-text
	go build -o bin/corpus ./services/corpus/cmd/corpus
	set -a; . ./.env; set +a; ./bin/corpus migrate && ./bin/corpus load data/sc-full data/sc-full-text && ./bin/corpus check-treatment && ./bin/corpus score-treatment
index-law:   ## Make the 10,000 most-cited judgments searchable; stop and run again at any time (needs `make dev`)
	set -a; . ./.env; set +a; ./bin/corpus index -most-cited 10000
test-signin: ## Sign in through the real gateway and test access (needs `make dev`)
	python3 infra/local/test_signin.py
