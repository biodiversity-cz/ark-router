package main

import (
	"encoding/json"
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

// Landing page served on "/" so that kube probes and humans see something.
const landingPage = `<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>ARK resolver</title></head>
<body><h1>ARK resolver</h1><p>See <code>/healthz</code> for liveness and <code>/readyz</code> for readiness.</p></body></html>`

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
		_, _ = w.Write([]byte(landingPage))
	})

	// Identifier endpoints. Default paths match the NRP conventions; they can
	// be re-declared in identifierForms.endpoints of the JSON configuration.
	barePath, fullPath := "resolve/{naansaid...}", "full/{ark...}"
	if cfg.IdentifierForms != nil {
		for _, e := range cfg.IdentifierForms.Endpoints {
			switch e.Form {
			case "bare":
				barePath = toServeMuxPattern(e.Path)
			case "full":
				fullPath = toServeMuxPattern(e.Path)
			}
		}
	}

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
