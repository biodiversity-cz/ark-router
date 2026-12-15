package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testConfig = `{
  "naan": 12661,
  "identifierForms": {
    "arkPattern": "ark:{naan}/{naansaid}",
    "endpoints": [
      { "form": "bare", "path": "resolve/{naansaid}" },
      { "form": "full", "path": "full/{ark}" }
    ]
  },
  "healthCheck": { "naansaid": "servicestatus", "response": { "status": "OK" } },
  "rules": [
    { "name": "herbarium", "match": { "by": "shoulder", "value": "nrp1HERB" },
      "target": { "type": "redirect", "url": "https://herbarium.example/ark/{naansaidEncoded}" } },
    { "name": "fungarium", "match": { "by": "glob", "value": "nrp2FUNG*" },
      "target": { "type": "redirect", "url": "https://fungarium.example/ark/{naansaidEncoded}" } },
    { "name": "entomology", "match": { "by": "regex", "value": "^nrp3ENT[0-9]+" },
      "target": { "type": "redirect", "url": "https://ento.example/{matched}" } },
    { "name": "tombstone", "match": { "by": "exact", "value": "gone" },
      "target": { "type": "status", "httpStatus": 410 } },
    { "name": "meta", "match": { "by": "prefix", "value": "meta" },
      "target": { "type": "json", "body": { "ark": "ark:{naan}/{naansaid}", "resolved": false }, "headers": { "Cache-Control": "public, max-age=60" } } }
  ],
  "noMatch": { "type": "redirect", "url": "https://example.org" },
  "notOurs": { "type": "redirect", "url": "https://n2t.net/{ark}" }
}`

func loadTestConfig(t *testing.T) *Config {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "router.json")
	if err := os.WriteFile(path, []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	return cfg
}

func TestResolveBare(t *testing.T) {
	cfg := loadTestConfig(t)
	cases := []struct {
		in        string
		wantType  string
		wantURLor string // url/status/json hint
	}{
		{"nrp1HERB123", "redirect", "https://herbarium.example/ark/nrp1HERB123"},
		{"nrp2FUNG77", "redirect", "https://fungarium.example/ark/nrp2FUNG77"},
		{"nrp3ENT0012", "redirect", "https://ento.example/nrp3ENT0012"},
		{"gone", "status", "410"},
		{"meta:xyz", "json", ""},
		{"servicestatus", "json", ""},
		{"whatever", "redirect", "https://example.org"},
	}
	for _, tc := range cases {
		d := cfg.ResolveBare(tc.in)
		if string(d.Action.Type) != tc.wantType {
			t.Errorf("ResolveBare(%q): type = %q, want %q", tc.in, d.Action.Type, tc.wantType)
			continue
		}
		if tc.wantType == "redirect" {
			got := cfg.Expand(d.Action.URL, tc.in, d.Matched)
			if got != tc.wantURLor {
				t.Errorf("ResolveBare(%q): url = %q, want %q", tc.in, got, tc.wantURLor)
			}
		}
		if tc.wantType == "status" && d.Action.HTTPStatus != 410 {
			t.Errorf("ResolveBare(%q): status = %d, want 410", tc.in, d.Action.HTTPStatus)
		}
	}
}

func TestResolveFull(t *testing.T) {
	cfg := loadTestConfig(t)
	d := cfg.ResolveFull("ark:12661/nrp1HERB123")
	if d.Action.Type != "redirect" {
		t.Fatalf("own NAAN should redirect, got %q", d.Action.Type)
	}
	if got := cfg.Expand(d.Action.URL, "nrp1HERB123", d.Matched); got != "https://herbarium.example/ark/nrp1HERB123" {
		t.Errorf("expanded url = %q", got)
	}

	d = cfg.ResolveFull("ark:9999/x")
	if got := cfg.ExpandFull(cfg.NotOursAction().URL, "ark:9999/x", d.Matched); got != "https://n2t.net/ark:9999/x" {
		t.Errorf("notOurs url = %q", got)
	}

}

func TestNotOursDefaultsToNoMatch(t *testing.T) {
	cfg := loadTestConfig(t)
	cfg.NotOurs = nil
	if cfg.NotOursAction().URL != "https://example.org" {
		t.Errorf("notOurs should default to noMatch")
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	bad := []string{
		`{"naan": 0, "rules": [{"match": {"by": "exact", "value": "a"}, "target": {"type": "json"}}], "noMatch": {"type": "json"}}`,
		`{"naan": 1, "rules": [], "noMatch": {"type": "json"}}`,
		`{"naan": 1, "rules": [{"match": {"by": "typo", "value": "a"}, "target": {"type": "json"}}], "noMatch": {"type": "json"}}`,
		`{"naan": 1, "rules": [{"match": {"by": "regex", "value": "([", }, "target": {"type": "json"}}], "noMatch": {"type": "json"}}`,
		`{"naan": 1, "rules": [{"match": {"by": "exact", "value": "a"}, "target": {"type": "redirect"}}], "noMatch": {"type": "json"}}`,
		`{"naan": 1, "rules": [{"match": {"by": "exact", "value": "a"}, "target": {"type": "unknown"}}], "noMatch": {"type": "json"}}`,
		`{"naan": 1, "rules": [{"match": {"by": "exact", "value": "a"}, "target": {"type": "json"}}], "noMatch": {"type": "json"}, "typoKey": 1}`,
	}
	for _, content := range bad {
		dir := t.TempDir()
		path := filepath.Join(dir, "router.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); err == nil {
			t.Errorf("expected error for config: %s", content)
		}
	}
}

func TestSchemaMetadataTolerated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "router.json")
	content := `{"$schema": "./ark-router.schema.json", "naan": 1, "rules": [{"match": {"by": "exact", "value": "a"}, "target": {"type": "json"}}], "noMatch": {"type": "json"}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Errorf("$schema should be tolerated, got: %v", err)
	}
}

func TestHTTPServer(t *testing.T) {
	cfg := loadTestConfig(t)
	h := newMux(cfg)

	cases := []struct {
		path       string
		wantStatus int
		wantLoc    string
	}{
		{"/resolve/nrp1HERB123", http.StatusFound, "https://herbarium.example/ark/nrp1HERB123"},
		{"/resolve/nrp2FUNG77", http.StatusFound, "https://fungarium.example/ark/nrp2FUNG77"},
		{"/resolve/gone", http.StatusGone, ""},
		{"/resolve/whatever", http.StatusFound, "https://example.org"},
		{"/full/ark:12661/nrp1HERB123", http.StatusFound, "https://herbarium.example/ark/nrp1HERB123"},
		{"/full/ark:12661/whatever", http.StatusFound, "https://example.org"},
		{"/full/ark:9999/x", http.StatusFound, "https://n2t.net/ark:9999/x"},
		{"/healthz", http.StatusOK, ""},
		{"/", http.StatusOK, ""},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d", tc.path, rec.Code, tc.wantStatus)
		}
		if tc.wantLoc != "" && rec.Header().Get("Location") != tc.wantLoc {
			t.Errorf("%s: Location = %q, want %q", tc.path, rec.Header().Get("Location"), tc.wantLoc)
		}
	}

	// health-check pseudo value answers JSON on the bare endpoint
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/resolve/servicestatus", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"OK"`) {
		t.Errorf("probe response = %d %s", rec.Code, rec.Body.String())
	}

	// configured extra headers flow through
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/resolve/meta123", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ark":"ark:12661/meta123"`) {
		t.Errorf("json action = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Errorf("header not expanded: %q", rec.Header().Get("Cache-Control"))
	}
}

func TestLandingPage(t *testing.T) {
	cfg := loadTestConfig(t)
	rec := httptest.NewRecorder()
	newMux(cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	body := rec.Body.String()
	wants := []string{
		`<a href="https://arks.org/ark:12661">12661</a>`,      // NAAN linked in the heading
		`ARK resolver for the <a href="https://example.org">`, // noMatch target sub-line
		`/resolve/{naansaid}`,                                 // bare endpoint template
		`resolves the ARK value part`,                         // bare help text
		`/full/{ark}`,                                         // full endpoint template
		`resolves the whole ARK PID`,                          // full help text
		`href="/resolve/servicestatus"`,                       // working bare example link
		`href="/full/ark:12661/servicestatus"`,                // working full example link
		`href="/healthz"`,                                     // liveness link
		`href="/readyz"`,                                      // readiness link
	}
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("landing page missing %q\nbody:\n%s", w, body)
		}
	}
}

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"nrp2FUNG*", "nrp2FUNG77", true},
		{"nrp2?UNG*", "nrp2XUNG77", true},
		{"nrp2?UNG*", "nrp2UNG77", false},
		{"*", "anything", true},
		{"a*b*c", "axxbyyc", true},
		{"a*b*c", "axxc", false},
	}
	for _, tc := range cases {
		if got := globMatch(tc.pattern, tc.name, false); got != tc.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}
}
