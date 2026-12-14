package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Decision is the outcome of resolving one identifier: the action to apply
// and the matched text (for the {matched} placeholder).
type Decision struct {
	Action  Action
	Matched string
}

// ResolveBare resolves a NAAN-Said value (the form registered with the ARK
// Alliance) by walking the ordered rule chain. The health-check pseudo-value
// short-circuits the chain.
func (c *Config) ResolveBare(naansaid string) Decision {
	if c.HealthProbeEnabled() && naansaid == c.HealthCheck.Naansaid {
		return Decision{Action: Action{Type: "json", Body: c.HealthResponse()}}
	}
	for i, r := range c.Rules {
		if matched, ok := c.matches(i, r.Match, naansaid); ok {
			return Decision{Action: r.Target, Matched: matched}
		}
	}
	return Decision{Action: c.NoMatch}
}

// ResolveFull resolves a full ARK identifier ("ark:<naan>/<naansaid>").
// Identifiers of a foreign NAAN or in an unknown form are handled by the
// notOurs action.
func (c *Config) ResolveFull(ark string) Decision {
	if !strings.HasPrefix(ark, c.Prefix()) {
		return Decision{Action: c.NotOursAction()}
	}
	return c.ResolveBare(strings.TrimPrefix(ark, c.Prefix()))
}

// matches reports whether the NAAN-Said value satisfies the match clause and
// returns the matched text.
func (c *Config) matches(i int, m Match, naansaid string) (string, bool) {
	value, pattern := naansaid, m.Value
	if m.IgnoreCase {
		value, pattern = strings.ToLower(value), strings.ToLower(pattern)
	}

	switch m.By {
	case "exact":
		if value == pattern {
			return naansaid, true
		}
	case "prefix", "shoulder":
		if strings.HasPrefix(value, pattern) {
			return m.Value, true
		}
	case "regex":
		re := c.CompiledRegexp(i)
		if loc := re.FindStringIndex(naansaid); loc != nil {
			return naansaid[loc[0]:loc[1]], true
		}
	case "glob":
		if globMatch(pattern, value, m.IgnoreCase) {
			return m.Value, true
		}
	}
	return "", false
}

// globMatch implements '*' and '?' wildcards over a path segment.
func globMatch(pattern, name string, ignoreCase bool) bool {
	// Dynamic-programming wildcard match, linear in pattern*name.
	p, n := []rune(pattern), []rune(name)
	pi, ni := 0, 0
	star, mark := -1, 0
	for ni < len(n) {
		switch {
		case pi < len(p) && (p[pi] == '?' || equalFoldRune(p[pi], n[ni], ignoreCase)):
			pi++
			ni++
		case pi < len(p) && p[pi] == '*':
			star = pi
			mark = ni
			pi++
		case star != -1:
			pi = star + 1
			mark++
			ni = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func equalFoldRune(a, b rune, ignoreCase bool) bool {
	if a == b {
		return true
	}
	if !ignoreCase {
		return false
	}
	return strings.ToLower(string(a)) == strings.ToLower(string(b))
}

// Expand replaces the URL/header template placeholders:
// {naansaid}, {naansaidEncoded}, {ark}, {naan}, {matched}. In the bare form
// {ark} is reconstructed from the local prefix.
func (c *Config) Expand(tmpl, naansaid, matched string) string {
	return c.expand(tmpl, naansaid, c.Prefix()+naansaid, matched)
}

// ExpandFull is Expand for the full-identifier form: {ark} is always the
// received identifier verbatim; {naansaid*} carries the local NAAN-Said part
// for identifiers of this resolver and the raw remainder for foreign ones
// (a notOurs template should prefer {ark}).
func (c *Config) ExpandFull(tmpl, raw, matched string) string {
	return c.expand(tmpl, strings.TrimPrefix(raw, c.Prefix()), raw, matched)
}

func (c *Config) expand(tmpl, naansaid, ark, matched string) string {
	r := strings.NewReplacer(
		"{naansaidEncoded}", url.PathEscape(naansaid),
		"{naansaid}", naansaid,
		"{ark}", ark,
		"{naan}", strconv.Itoa(c.NAAN),
		"{matched}", matched,
	)
	return r.Replace(tmpl)
}

// apply writes the decision to the response writer. naansaid is the resolved
// local NAAN-Said part (or the raw identifier for foreign full ARKs); full is
// the received identifier when the request used the full form, empty for the
// bare form.
func (c *Config) apply(w http.ResponseWriter, d Decision, naansaid, full string) {
	expand := func(tmpl string) string {
		if full != "" {
			return c.ExpandFull(tmpl, full, d.Matched)
		}
		return c.Expand(tmpl, naansaid, d.Matched)
	}

	for name, tmpl := range d.Action.Headers {
		w.Header().Set(name, expand(tmpl))
	}

	switch d.Action.Type {
	case "redirect":
		code := d.Action.StatusCode
		if code == 0 {
			code = http.StatusFound
		}
		target := expand(d.Action.URL)
		w.Header().Set("Location", target)
		w.WriteHeader(code)
		// Minimal body for clients that do not follow redirects automatically.
		_, _ = w.Write([]byte("<a href=\"" + htmlEscape(target) + "\">" + htmlEscape(target) + "</a>"))
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(expandBody(d.Action.Body, expand))
	case "status":
		w.WriteHeader(d.Action.HTTPStatus)
	default:
		w.WriteHeader(http.StatusInternalServerError)
	}
}

// expandBody applies placeholder expansion to all string values of a JSON
// action body, recursively.
func expandBody(body map[string]any, expand func(string) string) map[string]any {
	if body == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(body))
	for k, v := range body {
		out[k] = expandValue(v, expand)
	}
	return out
}

func expandValue(v any, expand func(string) string) any {
	switch t := v.(type) {
	case string:
		return expand(t)
	case map[string]any:
		return expandBody(t, expand)
	case []any:
		items := make([]any, len(t))
		for i, item := range t {
			items[i] = expandValue(item, expand)
		}
		return items
	}
	return v
}
