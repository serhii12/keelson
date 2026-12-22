SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

export GOTOOLCHAIN := go1.27.5
GOLANGCI_LINT_VERSION := v2.16.0
# setup.sh installs golangci-lint there, so it wins over an older copy elsewhere.
export PATH := $(shell go env GOPATH)/bin:$(PATH)

ifneq (,$(wildcard .env))
include .env
export $(shell sed -nE 's/^([A-Z_][A-Z0-9_]*)=.*/\1/p' .env)
endif

TEST_DATABASE_URL ?= postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable
export TEST_DATABASE_URL

GIT_SHA := $(shell git rev-parse HEAD 2>/dev/null || echo dev)
WEB := api/frontends/web
COMPOSE := docker compose -f zarf/compose/compose.yaml
IMAGE ?= keelson:dev

.PHONY: help setup dev-db fakeidp run web web-check test evals lint antislop lint-plugin deps secrets check deploy-check map image metrics

help:
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-12s %s\n", $$1, $$2}'

setup: ## prepare a clean clone: tools, Postgres, roles, migrations, seed data, web app, then app doctor
	GOLANGCI_LINT_VERSION=$(GOLANGCI_LINT_VERSION) scripts/setup.sh

dev-db: ## start local Postgres 18 on 127.0.0.1:5432; make setup creates the database and its roles
	$(COMPOSE) up -d --wait db

fakeidp: ## run the development identity provider on 127.0.0.1:9999
	go run ./api/tooling/fakeidp

run: ## run the app against the local database and fakeidp
	go run ./api/services/app

# web:start
web: ## install and build the web app into api/frontends/web/dist
	pnpm --dir $(WEB) install --frozen-lockfile
	pnpm --dir $(WEB) build
# web:end

test: ## Go tests with the race detector; unchanged packages come from the test cache
	go test -race ./...

evals: ## replay the agent eval set against the fake model
	go test -count=1 -run 'Test_Evals|Test_FeedbackBecomesRegressionCase|TestReplay' ./api/services/app/tests/ ./business/domain/agentbus/evals/

lint: ## golangci-lint, the antislop analyzers and govulncheck
	golangci-lint run
	$(MAKE) --no-print-directory antislop
	go tool govulncheck ./...

antislop: ## the Go anti-slop analyzers in tools/antislop
	go -C tools/antislop build -o $(CURDIR)/bin/antislop ./cmd/antislop
	bin/antislop ./...

lint-plugin: ## the antislop analyzers as a golangci-lint module plugin
	golangci-lint custom
	bin/golangci-lint-antislop run -c .golangci.antislop.yml

deps: ## compare deps.allow with go.mod and package.json
	scripts/deps-check.sh

secrets: ## grep the tree for known secret key prefixes
	scripts/secret-scan.sh

check: deps secrets ## the CI steps that run on this machine; docs/rules/workflow.md lists the rest
	go mod verify
	go mod tidy -diff
	@# The steps below do not depend on each other, so they run at the same
	@# time. parallel.sh prints each output whole and fails if any step fails.
	scripts/parallel.sh \
	  'go vet ./...' \
	  'golangci-lint run' \
	  'go -C tools/antislop test ./... && $(MAKE) --no-print-directory antislop' \
	  'go tool govulncheck ./...' \
	  'CI=true go test -race -shuffle=on -count=1 ./...'
	@# Not in the parallel steps: the web build empties web/dist while the Go
	@# compiles embed it, so they would fail at random.
	$(if $(wildcard $(WEB)/package.json),$(MAKE) --no-print-directory web-check)
	scripts/ci-local.sh

# web:start
web-check: ## the CI web job: lint, types, unit tests, React Doctor, build, size budget, client regen
	pnpm --dir $(WEB) install --frozen-lockfile
	pnpm --dir $(WEB) check
	pnpm --dir $(WEB) build
	scripts/budget.sh
	tmp=$$(mktemp) && pnpm --dir $(WEB) exec openapi-typescript $(CURDIR)/api/openapi.json -o $$tmp >/dev/null \
	  && if cmp -s $$tmp $(WEB)/src/client/api/schema.d.ts; then rm -f $$tmp; \
	  else rm -f $$tmp; echo "src/client/api/schema.d.ts is stale: run pnpm --dir $(WEB) gen:api" >&2; exit 1; fi
# web:end

deploy-check: ## kamal config and config/deploy.yml against the Config struct; needs Ruby and Kamal 2.13.0
	env $$(sed -nE 's/^([A-Z][A-Z0-9_]*)=.*/\1=placeholder/p' .kamal/secrets) kamal config >/dev/null
	scripts/deploy-config-check.sh

map: ## exported interfaces and types per package
	scripts/map.sh

image: ## build the production image
	docker build --build-arg GIT_SHA=$(GIT_SHA) -t $(IMAGE) .

metrics: ## print one metrics JSON line
	scripts/metrics.sh
