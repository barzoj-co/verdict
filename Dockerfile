# syntax=docker/dockerfile:1

FROM golang:1.26.12-bookworm AS build
WORKDIR /src

RUN apt-get update && apt-get install -y --no-install-recommends nodejs npm \
	&& rm -rf /var/lib/apt/lists/*

COPY go.mod go.sum ./
COPY configs ./configs
COPY api ./api
COPY migrations ./migrations
COPY cmd ./cmd
COPY internal ./internal
COPY Makefile ./

ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod \
	--mount=type=cache,target=/root/.cache/go-build \
	make build

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=build /src/bin/verdict /verdict
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/verdict"]
