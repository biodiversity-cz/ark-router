// Package main implements a small k8s-ready ARK PID resolver driven entirely
// by the framework-neutral JSON routing definition
// (docs/ark-router.schema.json).
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Action is a terminal operation applied to an identifier.
type Action struct {
	Type string `json:"type"` // redirect | json | status
	URL  string `json:"url,omitempty"`
	// StatusCode is the redirect status (3xx, default 302).
	StatusCode int `json:"statusCode,omitempty"`
	// Body is the JSON payload for type "json".
	Body map[string]any `json:"body,omitempty"`
	// HTTPStatus is the response code for type "status" (e.g. 404, 410).
	HTTPStatus int `json:"httpStatus,omitempty"`
	// Headers are extra response headers; values may use URL placeholders.
	Headers map[string]string `json:"headers,omitempty"`
}

// Match selects identifiers by their NAAN-Said value.
type Match struct {
	By         string `json:"by"` // exact | prefix | shoulder | regex | glob
	Value      string `json:"value"`
	IgnoreCase bool   `json:"ignoreCase,omitempty"`
}

// Rule is a single entry of the ordered routing chain.
type Rule struct {
	Name   string `json:"name,omitempty"`
	Match  Match  `json:"match"`
	Target Action `json:"target"`
}

// HealthCheck answers a liveness probe on a pseudo-ARK value.
type HealthCheck struct {
	Naansaid string         `json:"naansaid"`
	Response map[string]any `json:"response,omitempty"`
}

// Endpoint documents one accepted URL form ("full" or "bare").
type Endpoint struct {
	Form string `json:"form"`
	Path string `json:"path"`
}

// IdentifierForms describes how identifiers reach the resolver. Only
// ArkPattern is semantically significant; endpoints are annotations that
// the server also uses to register its URL forms when present.
type IdentifierForms struct {
	ArkPattern string     `json:"arkPattern,omitempty"`
	Endpoints  []Endpoint `json:"endpoints,omitempty"`
}

// Config is the whole routing configuration.
type Config struct {
	NAAN            int              `json:"naan"`
	IdentifierForms *IdentifierForms `json:"identifierForms,omitempty"`
	HealthCheck     *HealthCheck     `json:"healthCheck,omitempty"`
	Rules           []Rule           `json:"rules"`
	NoMatch         Action           `json:"noMatch"`
	NotOurs         *Action          `json:"notOurs,omitempty"`

	// compiledRegex holds compiled patterns for rules with by == "regex",
	// indexed like Rules.
	compiledRegex map[int]*regexp.Regexp
}

// NotOursAction returns the foreign-identifier action, defaulting to NoMatch.
func (c *Config) NotOursAction() Action {
	if c.NotOurs != nil {
		return *c.NotOurs
	}
	return c.NoMatch
}

// HealthProbeEnabled reports whether the pseudo-ARK probe is configured.
func (c *Config) HealthProbeEnabled() bool {
	return c.HealthCheck != nil && c.HealthCheck.Naansaid != ""
}

// HealthResponse returns the probe body, defaulting to {"status":"OK"}.
func (c *Config) HealthResponse() map[string]any {
	if c.HealthCheck != nil && len(c.HealthCheck.Response) > 0 {
		return c.HealthCheck.Response
	}
	return map[string]any{"status": "OK"}
}

// CompiledRegexp returns the compiled pattern for rule index i (by == "regex").
func (c *Config) CompiledRegexp(i int) *regexp.Regexp {
	return c.compiledRegex[i]
}

// Prefix is the full ARK prefix served by this resolver, e.g. "ark:12661/".
func (c *Config) Prefix() string {
	return fmt.Sprintf("ark:%d/", c.NAAN)
}

// EndpointPaths returns the bare and full identifier path templates (without a
// leading slash), defaulting to "resolve/{naansaid}" and "full/{ark}" when not
// configured. It is the single source of truth for the URL forms this resolver
// serves and is shared by newMux (which turns them into ServeMux patterns) and
// the landing page.
func (c *Config) EndpointPaths() (bare, full string) {
	bare, full = "resolve/{naansaid}", "full/{ark}"
	if c.IdentifierForms != nil {
		for _, e := range c.IdentifierForms.Endpoints {
			switch e.Form {
			case "bare":
				bare = e.Path
			case "full":
				full = e.Path
			}
		}
	}
	return bare, full
}

// LoadConfig reads the JSON configuration from path, validates it and
// compiles regular expressions used by the rules.
func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: cannot read %s: %w", path, err)
	}

	cfg := &Config{}
	// "$schema" (editor tooling pointer) and "_comment" are metadata keys
	// tolerated on load; any other unknown field is rejected.
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return nil, fmt.Errorf("config: %s is not valid JSON: %w", path, err)
	}
	delete(metadata, "$schema")
	delete(metadata, "_comment")
	for key := range metadata {
		switch key {
		case "naan", "identifierForms", "healthCheck", "rules", "noMatch", "notOurs":
		default:
			return nil, fmt.Errorf("config: %s: unknown field %q", path, key)
		}
	}

	clean, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	if err := json.Unmarshal(clean, cfg); err != nil {
		return nil, fmt.Errorf("config: %s is not a valid ARK router definition: %w", path, err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	if err := cfg.compile(); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	return cfg, nil
}

func (c *Config) validate() error {
	if c.NAAN < 1 {
		return fmt.Errorf("naan must be a positive integer, got %d", c.NAAN)
	}
	if len(c.Rules) == 0 {
		return fmt.Errorf("at least one routing rule is required")
	}
	if err := validateAction(c.NoMatch, "noMatch"); err != nil {
		return err
	}
	if c.NotOurs != nil {
		if err := validateAction(*c.NotOurs, "notOurs"); err != nil {
			return err
		}
	}
	if c.HealthCheck != nil && c.HealthCheck.Naansaid == "" {
		return fmt.Errorf("healthCheck.naansaid must be a non-empty string")
	}
	for i, r := range c.Rules {
		where := fmt.Sprintf("rules[%d]", i)
		if r.Name != "" {
			where = fmt.Sprintf("rules[%d] (%s)", i, r.Name)
		}
		switch r.Match.By {
		case "exact", "prefix", "shoulder", "regex", "glob":
		default:
			return fmt.Errorf("%s: match.by must be one of exact|prefix|shoulder|regex|glob, got %q", where, r.Match.By)
		}
		if r.Match.Value == "" {
			return fmt.Errorf("%s: match.value must be a non-empty string", where)
		}
		if err := validateAction(r.Target, where+".target"); err != nil {
			return err
		}
	}
	if c.IdentifierForms != nil {
		for _, e := range c.IdentifierForms.Endpoints {
			if e.Form != "full" && e.Form != "bare" {
				return fmt.Errorf("identifierForms.endpoints: form must be full or bare, got %q", e.Form)
			}
			if e.Path == "" {
				return fmt.Errorf("identifierForms.endpoints: path must be non-empty")
			}
		}
	}
	return nil
}

func validateAction(a Action, where string) error {
	switch a.Type {
	case "redirect":
		if a.URL == "" {
			return fmt.Errorf("%s: redirect requires a non-empty url", where)
		}
		if a.StatusCode != 0 && (a.StatusCode < 300 || a.StatusCode > 399) {
			return fmt.Errorf("%s: statusCode must be a 3xx code, got %d", where, a.StatusCode)
		}
	case "json":
		// body is optional (an empty JSON object is fine)
	case "status":
		if a.HTTPStatus < 400 || a.HTTPStatus > 599 {
			return fmt.Errorf("%s: status requires httpStatus in 400..599, got %d", where, a.HTTPStatus)
		}
	default:
		return fmt.Errorf("%s: type must be redirect|json|status, got %q", where, a.Type)
	}
	return nil
}

func (c *Config) compile() error {
	c.compiledRegex = map[int]*regexp.Regexp{}
	for i, r := range c.Rules {
		if r.Match.By != "regex" {
			continue
		}
		pattern := r.Match.Value
		if r.Match.IgnoreCase && !strings.HasPrefix(pattern, "(?i)") {
			pattern = "(?i)" + pattern
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("rules[%d]: invalid regexp %q: %w", i, r.Match.Value, err)
		}
		c.compiledRegex[i] = re
	}
	return nil
}
