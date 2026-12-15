package main

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// landingPage renders the human-readable index served on "/" so that both kube
// probes and humans see something useful. The NAAN, the fallback target and the
// configured URL forms are read from cfg; every identifier example is a working
// relative link built around the health-check pseudo value, so the page doubles
// as a manual tester on any host it is served from.
func landingPage(cfg *Config) string {
	bareTmpl, fullTmpl := cfg.EndpointPaths()
	barePath := "/" + strings.Trim(bareTmpl, "/")
	fullPath := "/" + strings.Trim(fullTmpl, "/")

	// A known-good identifier to try: the configured health-check value always
	// answers, so every example link resolves. Fall back to a neutral sample.
	example := "servicestatus"
	if cfg.HealthCheck != nil && cfg.HealthCheck.Naansaid != "" {
		example = cfg.HealthCheck.Naansaid
	}
	bareExample := examplePath(barePath, example)
	fullExample := examplePath(fullPath, cfg.Prefix()+example)

	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n")
	b.WriteString("<html lang=\"en\"><head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">" +
		"<title>ARK resolver</title>" +
		"<style>body{font-family:system-ui,sans-serif;max-width:44rem;margin:2rem auto;padding:0 1rem;line-height:1.5}" +
		"code{background:#f2f2f2;padding:.1em .35em;border-radius:.2em}" +
		"h2{margin-top:1.6rem}ul{padding-left:1.3rem}</style></head>\n<body>\n")

	// Heading: the NAAN, linked to its arks.org listing. NAAN is an int, so it
	// needs no escaping.
	fmt.Fprintf(&b, "<h1>ARK resolver <a href=\"https://arks.org/ark:%d\">%d</a></h1>\n",
		cfg.NAAN, cfg.NAAN)

	// Sub-line: the fallback target this resolver answers for (noMatch).
	if u := cfg.NoMatch.URL; u != "" {
		fmt.Fprintf(&b, "<p>ARK resolver for the <a href=\"%s\">%s</a></p>\n",
			htmlEscape(u), htmlEscape(u))
	} else {
		fmt.Fprintf(&b, "<p>ARK resolver; unmatched identifiers get a <code>%s</code> response.</p>\n",
			htmlEscape(cfg.NoMatch.Type))
	}

	// Identifier forms, each with a short help and a working example link.
	b.WriteString("<h2>Identifier forms</h2>\n<ul>\n")
	fmt.Fprintf(&b, "<li><code>%s</code> &ndash; resolves the ARK value part "+
		"(without the <code>ark:</code> scheme and the <code>ark:%d/</code> prefix). "+
		"Try <a href=\"%s\"><code>%s</code></a></li>\n",
		htmlEscape(barePath), cfg.NAAN, htmlEscape(bareExample), htmlEscape(bareExample))
	fmt.Fprintf(&b, "<li><code>%s</code> &ndash; resolves the whole ARK PID. "+
		"Try <a href=\"%s\"><code>%s</code></a></li>\n",
		htmlEscape(fullPath), htmlEscape(fullExample), htmlEscape(fullExample))
	b.WriteString("</ul>\n")

	// Liveness and readiness probes.
	b.WriteString("<h2>Health</h2>\n<ul>\n")
	b.WriteString("<li><a href=\"/healthz\"><code>/healthz</code></a> &ndash; liveness probe</li>\n")
	b.WriteString("<li><a href=\"/readyz\"><code>/readyz</code></a> &ndash; readiness probe</li>\n")
	b.WriteString("</ul>\n")

	b.WriteString("</body></html>")
	return b.String()
}

// examplePath turns a path template such as "/full/{ark}" into a concrete
// example by dropping the trailing "{placeholder}" and appending value.
func examplePath(tmpl, value string) string {
	if i := strings.IndexByte(tmpl, '{'); i >= 0 {
		tmpl = tmpl[:i]
	}
	return tmpl + value
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("ark-resolver: ")

	configPath := getenv("ARK_ROUTER_CONFIG", "/etc/ark-resolver/router.json")
	cfg, err := LoadConfig(configPath)
	if err != nil {
		// A broken configuration must prevent the pod from starting.
		log.Fatalf("invalid configuration: %v", err)
	}
	log.Printf("loaded routing configuration for NAAN %d from %s (%d rules)", cfg.NAAN, configPath, len(cfg.Rules))

	mux := newMux(cfg)

	addr := getenv("ARK_RESOLVER_ADDR", ":8080")
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Graceful shutdown on SIGTERM (k8s pod termination) / SIGINT.
	shutdownSignal := make(chan os.Signal, 1)
	signal.Notify(shutdownSignal, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-shutdownSignal
		log.Printf("received %s, shutting down", sig)
		ready.Store(false)
		// Give endpoint deregistration a moment before draining connections.
		time.Sleep(time.Second)
		if err := srv.Close(); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	ready.Store(true)
	log.Printf("listening on %s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

// ready backs the /readyz endpoint; it flips to false on SIGTERM so that the
// kubelet removes the pod from service endpoints before connections close.
var ready atomicBool

func newMux(cfg *Config) http.Handler {
	mux := http.NewServeMux()

	// k8s probes
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"status": "alive"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("shutting down"))
			return
		}
		writeJSON(w, cfg.HealthResponse())
	})

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(landingPage(cfg)))
	})

	// Identifier endpoints. Default paths match the NRP conventions; they can
	// be re-declared in identifierForms.endpoints of the JSON configuration.
	bareTmpl, fullTmpl := cfg.EndpointPaths()
	barePath := toServeMuxPattern(bareTmpl)
	fullPath := toServeMuxPattern(fullTmpl)

	mux.HandleFunc("GET /"+barePath, func(w http.ResponseWriter, r *http.Request) {
		// The captured wildcard is URL-escaped; identifiers must be used
		// decoded, both for rule matching and for expansion.
		naansaid := cleanIdentifier(r.PathValue("naansaid"))
		cfg.apply(w, cfg.ResolveBare(naansaid), naansaid, "")
	})
	mux.HandleFunc("GET /"+fullPath, func(w http.ResponseWriter, r *http.Request) {
		ark := cleanIdentifier(r.PathValue("ark"))
		decision := cfg.ResolveFull(ark)
		naansaid := ark
		if strings.HasPrefix(ark, cfg.Prefix()) {
			naansaid = strings.TrimPrefix(ark, cfg.Prefix())
		}
		cfg.apply(w, decision, naansaid, ark)
	})

	return logRequests(mux)
}

// toServeMuxPattern turns a configuration path template such as
// "resolve/{naansaid}" into an http.ServeMux pattern. A trailing "..." is
// appended to wildcards so that identifiers containing "/" still match.
func toServeMuxPattern(path string) string {
	path = strings.Trim(path, "/")
	switch {
	case strings.HasSuffix(path, "{ark}"):
		return strings.TrimSuffix(path, "{ark}") + "{ark...}"
	case strings.HasSuffix(path, "{naansaid}"):
		return strings.TrimSuffix(path, "{naansaid}") + "{naansaid...}"
	}
	return path
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = jsonEncoder(w).Encode(v)
}

func jsonEncoder(w io.Writer) *json.Encoder {
	return json.NewEncoder(w)
}

func htmlEscape(s string) string { return html.EscapeString(s) }

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// cleanIdentifier normalises a captured path wildcard: ServeMux hands over the
// still-encoded segment, and a leading slash (full form of "ark:...//x" is not
// expected, but be tolerant) is dropped.
func cleanIdentifier(v string) string {
	if decoded, err := url.PathUnescape(v); err == nil {
		v = decoded
	}
	return strings.TrimPrefix(v, "/")
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s -> %d (%s)", r.Method, r.URL.RequestURI(), rec.status, time.Since(start).Round(time.Microsecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
