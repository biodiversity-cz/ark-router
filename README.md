# ark-resolver (Go)

A dependency-free, k8s-ready ARK PID resolver in Go, driven entirely by the
framework-neutral routing definition (`docs/ark-router.schema.json`).

## Layout

Code at the root, configuration in `conf/`, description in `docs/`.

| Path | Purpose |
|---|---|
| `config.go` | JSON configuration loading, validation, regexp compilation |
| `resolver.go` | rule-chain evaluation, placeholder expansion, response writing |
| `server.go` | `main`, HTTP server, identifier endpoints, probes, graceful shutdown |
| `atomic.go` | tiny readiness-flag helper |
| `main_test.go` | tests for loading, resolution and the HTTP surface |
| `conf/router.json` | the routing configuration mounted into the container |
| `conf/deploy.yaml` | ConfigMap + Deployment + Service + PDB for Kubernetes |
| `docs/ark-router.schema.json` | JSON Schema of the routing configuration |
| `Dockerfile` | multi-stage build -> static binary on distroless nonroot |
| `build.sh` | static build helper (Go locally or via Docker) |
| `.github/workflows/build.yml` | CI: fmt, vet, build, race tests, image build + smoke test |
| `.github/dependabot.yml` | weekly updates for Go modules, base images and actions |

## Endpoints

- `GET /resolve/{naansaid}` — bare NAAN-Said form (as registered with the ARK Alliance)
- `GET /full/{ark}` — full `ark:<naan>/<naansaid>` form
- `GET /healthz` — liveness probe
- `GET /readyz` — readiness probe (503 once SIGTERM is received)

Paths can be re-declared through `identifierForms.endpoints` in the JSON
configuration.

## Configuration

`ARK_ROUTER_CONFIG` points to the JSON definition (default
`/etc/ark-resolver/router.json`). An invalid configuration makes the process
exit at startup, so a pod with a broken routing table never becomes ready.

## Build & test

```sh
./build.sh                                  # requires local Go >= 1.22
go test ./...
# or without a local Go toolchain:
docker run --rm -v "$PWD:/src" -w /src -e GOCACHE=/tmp/go-build golang:1.23 go test ./...
```

## CI

`.github/workflows/build.yml` runs on every pull request and on `main`:
`gofmt`, `go vet`, `go build`, `go test -race`, then builds the image and probes
it (`/healthz`, `/readyz`, one redirect). Pushing a tag additionally publishes the
image to the GitHub Container Registry (`ghcr.io`) tagged as both the tag name and
`latest`, but only after the build and smoke tests pass. Dependabot opens weekly
PRs for Go modules, the Dockerfile base images and the action versions.

## Kubernetes

`conf/deploy.yaml` is production-minded: non-root security context, read-only root
filesystem, dropped capabilities, startup/liveness/readiness probes, resource
requests/limits, PDB and a ConfigMap holding `router.json`. The routing table
lives only in the ConfigMap — deploying a new shoulder means editing YAML only.
