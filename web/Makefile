COVERAGE ?= 90
SITE := ../internal/site/files
BUDGET ?= 180
BROWSERS ?= chromium firefox webkit
SHELL := bash
recorded = jq --argjson recorded "$$(cat .github/licenses.json 2> /dev/null || echo '{}')" -f .github/recorded.jq
shipped = directory=$$(mktemp -d) && trap 'rm -rf "$$directory"' EXIT && mkdir "$$directory/sendroom" && cp package.json package-lock.json .npmrc "$$directory/sendroom" && (cd "$$directory/sendroom" && npm pkg delete devDependencies && npm install --package-lock-only --ignore-scripts --no-audit --no-fund > /dev/null && npm sbom --package-lock-only --sbom-format cyclonedx)

.PHONY: check setup dev fmt lint test audit lock build sbom

check: lint test audit

setup:
	npm ci
	$(if $(strip $(BROWSERS)),npx --no -- playwright install $(if $(CI),--with-deps) $(BROWSERS))

dev:
	npx --no -- vite

fmt:
	npx --no -- biome check --write

lint:
	npx --no -- biome check --error-on-warnings
	npx --no -- tsc
	npx --no -- tsc -p tsconfig.tools.json
	npx --no -- knip
	$(MAKE) build
	git ls-files --others --modified --deleted -- $(SITE) | awk '{ print $$0, "is not what the build makes, commit it"; old = 1 } END { exit old }'
	npx --no -- html-validate --max-warnings 0 $(SITE)
	size=$$(find $(SITE) -type f ! -name '*.map' ! -name licenses.md -exec gzip -c {} + | wc -c) && echo "$$((size)) of $(BUDGET)000 bytes" && test $$size -le $(BUDGET)000

test: build
	npx --no -- vitest run --coverage.thresholds.lines=$(COVERAGE) --coverage.thresholds.branches=$(COVERAGE) --coverage.thresholds.functions=$(COVERAGE)
	cd .. && CGO_ENABLED=0 go build -o web/test-results/sendroom ./cmd/sendroom
	npx --no -- playwright test

audit:
	npm audit
	npm audit signatures
	set -o pipefail; $(shipped) | $(recorded) | jq -f .github/licenses.jq

lock:
	npm install --package-lock-only
	npm ci

build:
	npx --no -- vite build
	ENTRY=download npx --no -- vite build

sbom:
	mkdir -p dist-package
	$(shipped) > dist-package/sendroom.cdx.json

-include project.mk
