# Build a static binary (needs Go >= 1.22 locally, or run via Docker):
#   docker run --rm -v "$PWD:/src" -w /src -e GOCACHE=/tmp/go-build golang:1.23 \
#     go build -trimpath -ldflags='-s -w' -o ark-resolver .
#
# Test:
#   docker run --rm -v "$PWD:/src" -w /src -e GOCACHE=/tmp/go-build golang:1.23 go test ./...
#
# Run locally with the example configuration:
#   ARK_ROUTER_CONFIG=conf/router.json ./ark-resolver
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ark-resolver .
