# ark-resolver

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
| `Dockerfile` | verify + multi-stage build -> static binary on distroless nonroot |

## Endpoints

- `GET /resolve/{naansaid}` — bare NAAN-Said form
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

Docker is the only toolchain needed: formatting, `go vet` and `go test -race`
run in the `verify` stage of the `Dockerfile`, and the runtime image is built
from the verified sources — a failing test means no image.

```sh
# tests (add --progress=plain to see go test output, Docker hides the output
# of successful steps otherwise)
docker build --target verify --progress=plain .

# verify + image
docker build -t ark-router .
docker run -it -p 8080:8080 ark-router
```

To iterate on one test without building anything, mount the sources into the
builder image (an ad-hoc loop; the caches live in the image):

```sh
docker run --rm -v "$PWD":/src -w /src golang:1 go test -race -count=1 -run TestResolve ./...
```

## CI

`.github/workflows/build.yml` runs on every pull request and on `main`: it runs
`docker build --target verify` (the same `gofmt`, `go vet` and `go test -race` as
locally), builds the image and probes it (`/healthz`, `/readyz`, one redirect).
Pushing a tag additionally publishes the image to the GitHub Container Registry
(`ghcr.io`) tagged as both the tag name and `latest`, but only after the build
and smoke tests pass. Dependabot opens weekly
PRs for Go modules, the Dockerfile base images and the action versions.

## Kubernetes

`conf/deploy.yaml` is production-minded: non-root security context, read-only root
filesystem, dropped capabilities, startup/liveness/readiness probes, resource
requests/limits, PDB and a ConfigMap holding `router.json`. The routing table
lives only in the ConfigMap — deploying a new shoulder means editing YAML only.

[//]: # (obligatory branding for EOSC.CZ)
<hr style="margin-top: 100px; margin-bottom: 20px">
<p style="text-align: center">
  <img src="biodiversity_cz.svg" alt="biodiversity.cz" width="400">
</p>

<hr style="margin-top: 100px; margin-bottom: 20px">
<p style="text-align: left"> <img src="https://webcentrum.muni.cz/media/3831863/seda_eosc.png" alt="EOSC CZ Logo" height="90"> </p>
This project output was developed with financial contributions from the EOSC CZ initiative throught the project National Repository Platform for Research Data (CZ.02.01.01/00/23_014/0008787) funded by Programme Johannes Amos Comenius (P JAC) of the Ministry of Education, Youth and Sports of the Czech Republic (MEYS).

<p style="text-align: left"> <img src="https://webcentrum.muni.cz/media/3832168/seda_eu-msmt_eng.png" alt="EU and MŠMT Logos" height="90"> </p>