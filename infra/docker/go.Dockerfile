# syntax=docker/dockerfile:1
# One recipe for every Go service: docker build --build-arg SERVICE=core ...
# The first stage compiles all of them together, so infra/docker/bake.hcl
# builds it once and each image only copies its own program out of it.
FROM golang:1.27-alpine AS build
# 2 keeps memory low on a developer's computer; CI gives it every core.
ARG GO_JOBS=2
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY contracts/gen contracts/gen
COPY libs/go libs/go
COPY recipes recipes
COPY services services
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -p ${GO_JOBS} -trimpath -ldflags="-s -w" -o /out/ \
    ./services/agents/cmd/agents ./services/core/cmd/core ./services/corpus/cmd/corpus ./services/ingest/cmd/ingest \
    ./services/modelgw/cmd/modelgw ./services/outbound/cmd/outbound ./services/outbound/cmd/standin ./services/research/cmd/research ./services/search/cmd/search

# No shell and no package manager, so a break-in finds nothing to use.
FROM gcr.io/distroless/static-debian12:nonroot
ARG SERVICE
WORKDIR /app
COPY config config
COPY --from=build /out/${SERVICE} /app/service
USER 65532:65532
ENTRYPOINT ["/app/service"]
