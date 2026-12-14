# --- build stage -------------------------------------------------------------
FROM golang:1.23 AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
# Static binary: no libc, no DNS shared objects -> runs on scratch/distroless.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ark-resolver .

# --- runtime stage -----------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ark-resolver /usr/local/bin/ark-resolver
# Default routing configuration; mount a ConfigMap over this path in production.
COPY conf/router.json /etc/ark-resolver/router.json

ENV ARK_ROUTER_CONFIG=/etc/ark-resolver/router.json \
    ARK_RESOLVER_ADDR=:8080

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/ark-resolver"]
