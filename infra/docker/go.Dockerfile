# syntax=docker/dockerfile:1
# One recipe for every Go service: docker build --build-arg SERVICE=core ...
FROM golang:1.27-alpine AS build
ARG SERVICE
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY contracts/gen contracts/gen
COPY libs/go libs/go
COPY recipes recipes
COPY services services
# -p 2 keeps memory low on a developer's computer.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -p 2 -trimpath -ldflags="-s -w" -o /out/service ./services/${SERVICE}/cmd/${SERVICE}

# No shell and no package manager, so a break-in finds nothing to use.
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY config config
COPY --from=build /out/service /app/service
USER 65532:65532
ENTRYPOINT ["/app/service"]
