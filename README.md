# ark-resolver (Go)

A dependency-free, k8s-ready ARK PID resolver in Go, driven entirely by the
framework-neutral routing definition (`docs/ark-router.schema.json`).

## Files

| File | Purpose |
|---|---|
| `config.go` | JSON configuration loading, validation, regexp compilation |
| `resolver.go` | rule-chain evaluation, placeholder expansion, response writing |
| `server.go` | HTTP server, identifier endpoints, probes, graceful shutdown |
| `router.json` | the routing configuration mounted into the container |
| `deploy.yaml` | ConfigMap + Deployment + Service + PDB for Kubernetes |
| `Dockerfile` | multi-stage build -> static binary on distroless nonroot |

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

## Kubernetes

`deploy.yaml` is production-minded: non-root security context, read-only root
filesystem, dropped capabilities, startup/liveness/readiness probes, resource
requests/limits, PDB and a ConfigMap holding `router.json`. The routing table
lives only in the ConfigMap — deploying a new shoulder means editing YAML only.
