# Verdict build targets. gen/ is gitignored and rebuilt by `make generate`.

GO ?= go
export PATH := /usr/local/go/bin:$(HOME)/go/bin:$(PATH)

.PHONY: generate build test test-e2e lint check vet coverage clean junitconv cisummary fmtcheck

generate:
	@mkdir -p gen/openapi gen/go/publicapi gen/go/operatorapi
	cd api && npm ci --ignore-scripts && npm run generate
	$(GO) tool oapi-codegen -config configs/oapi/public.yaml gen/openapi/verdict-public.yaml
	$(GO) tool oapi-codegen -config configs/oapi/operator.yaml gen/openapi/verdict-operator.yaml

build: generate
	$(GO) build -o bin/verdict ./cmd/verdict
	$(GO) build -o bin/junitconv ./cmd/junitconv
	$(GO) build -o bin/cisummary ./cmd/cisummary

junitconv:
	$(GO) build -o bin/junitconv ./cmd/junitconv

cisummary:
	$(GO) build -o bin/cisummary ./cmd/cisummary

# Fail when any tracked *.go file is not gofmt-clean (gen/ is gitignored).
fmtcheck:
	@unformatted=$$(gofmt -l $$(git ls-files '*.go')); \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt -l found unformatted Go files:" >&2; \
		printf '%s\n' "$$unformatted" >&2; \
		echo "Run: gofmt -w \$$(git ls-files '*.go')" >&2; \
		exit 1; \
	fi

vet: generate
	$(GO) vet ./...

test: generate
	$(GO) test -race -count=1 ./...

coverage: generate
	$(GO) test -race -count=1 -covermode=atomic -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out

test-e2e: generate
	$(GO) test -race -count=1 -tags=e2e ./test/e2e/...

lint: generate
	golangci-lint run ./...

check: generate fmtcheck vet test lint

clean:
	rm -rf gen bin coverage.out coverage.html junit.xml e2e-junit.xml e2e-gotest.jsonl \
		verdict-ingest.json verdict-pr-summary.md
