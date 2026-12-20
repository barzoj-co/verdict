# Verdict build targets. gen/ is gitignored and rebuilt by `make generate`.

GO ?= go
export PATH := /usr/local/go/bin:$(HOME)/go/bin:$(PATH)

.PHONY: generate build test test-e2e lint check vet coverage clean junitconv

generate:
	@mkdir -p gen/openapi gen/go/publicapi gen/go/operatorapi
	cd api && npm ci --ignore-scripts && npm run generate
	$(GO) tool oapi-codegen -config configs/oapi/public.yaml gen/openapi/verdict-public.yaml
	$(GO) tool oapi-codegen -config configs/oapi/operator.yaml gen/openapi/verdict-operator.yaml

build: generate
	$(GO) build -o bin/verdict ./cmd/verdict
	$(GO) build -o bin/junitconv ./cmd/junitconv

junitconv:
	$(GO) build -o bin/junitconv ./cmd/junitconv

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

check: generate vet test lint

clean:
	rm -rf gen bin coverage.out coverage.html junit.xml e2e-junit.xml e2e-gotest.jsonl
