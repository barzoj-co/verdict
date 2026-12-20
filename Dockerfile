# syntax=docker/dockerfile:1

# Emit OpenAPI with Node 22 (TypeSpec 1.19 requires Node >=22).
FROM node:22-bookworm-slim AS openapi
WORKDIR /src
COPY api/package.json api/package-lock.json ./api/
RUN cd api && npm ci --ignore-scripts
COPY api ./api
RUN mkdir -p gen/openapi && cd api && npm run generate

FROM golang:1.26.12-bookworm AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY configs ./configs
COPY --from=openapi /src/gen/openapi ./gen/openapi
COPY migrations ./migrations
COPY cmd ./cmd
COPY internal ./internal

ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod \
	--mount=type=cache,target=/root/.cache/go-build \
	mkdir -p gen/go/publicapi gen/go/operatorapi \
	&& go tool oapi-codegen -config configs/oapi/public.yaml gen/openapi/verdict-public.yaml \
	&& go tool oapi-codegen -config configs/oapi/operator.yaml gen/openapi/verdict-operator.yaml \
	&& go build -o /out/verdict ./cmd/verdict

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=build /out/verdict /verdict
USER nonroot:nonroot
EXPOSE 8080
# -healthcheck probes the local HTTP /healthz endpoint (no shell/curl in distroless).
HEALTHCHECK --interval=10s --timeout=5s --start-period=20s --retries=3 \
	CMD ["/verdict", "-healthcheck"]
ENTRYPOINT ["/verdict"]
