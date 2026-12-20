# syntax=docker/dockerfile:1

FROM node:22-bookworm AS node

FROM golang:1.26.12-bookworm AS build
WORKDIR /src

# Copy only the Node 22 toolchain. Overlaying /usr/local would remove the Go install.
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -sf ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
	&& ln -sf ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
	&& node -v && npm -v && go version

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
