# Everything below runs inside the image builder — no local Go toolchain needed.
#
#   docker build --target verify .   # gofmt + vet + tests only
#   docker build .                   # verify, then build the runtime image
#
# --- verify stage ------------------------------------------------------------
FROM golang:1 AS verify
WORKDIR /src
COPY go.mod ./
COPY *.go ./
# Keep the module/build caches warm across runs (BuildKit, the default in Docker 23+).
# `go test -race` needs cgo, which the golang image ships with; leave CGO alone here.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    test -z "$(gofmt -l .)" || { gofmt -l .; echo "not gofmt-clean" >&2; exit 1; } && \
    go vet ./... && \
    go test -race -count=1 ./...

# --- build stage -------------------------------------------------------------
# Inherits the verified sources, so an image cannot be produced from failing code.
FROM verify AS build
# Static binary: no libc, no DNS shared objects -> runs on scratch/distroless.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ark-resolver .

# --- runtime stage -----------------------------------------------------------
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/ark-resolver /usr/local/bin/ark-resolver
# Default routing configuration; mount a ConfigMap over this path in production.
COPY conf/router.json /etc/ark-resolver/router.json

ENV ARK_ROUTER_CONFIG=/etc/ark-resolver/router.json \
    ARK_RESOLVER_ADDR=:8080

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/ark-resolver"]
