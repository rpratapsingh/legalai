// Package routes decides which model does which job. It is configuration: a
// wrong setting stops the service at start, not in the middle of an answer.
package routes

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

type Route struct {
	Provider        string   `yaml:"provider"`
	Model           string   `yaml:"model"`
	Intended        string   `yaml:"intended"`
	Fallback        string   `yaml:"fallback"`
	Dimensions      int      `yaml:"dimensions"`
	QueryPrefix     string   `yaml:"query_prefix"`
	MaxOutputTokens int      `yaml:"max_output_tokens"`
	ContextTokens   int      `yaml:"context_tokens"` // the longest prompt and reply together
	Effort          string   `yaml:"effort"`         // how hard Claude works: low, medium or high
	Thinking        string   `yaml:"thinking"`       // "off" for short checks; otherwise the model decides
	TimeoutSeconds  int      `yaml:"timeout_seconds"`
	Needs           []string `yaml:"needs"`
}

func (r Route) Timeout() time.Duration { return time.Duration(r.TimeoutSeconds) * time.Second }

type Table struct {
	Profile  string `yaml:"profile"`
	Defaults struct {
		Provider       string   `yaml:"provider"`
		TimeoutSeconds int      `yaml:"timeout_seconds"`
		MaxParallel    int      `yaml:"max_parallel"`
		Region         string   `yaml:"region"`
		AllowedRegions []string `yaml:"allowed_regions"`
		PromptCache    bool     `yaml:"prompt_cache"`
	} `yaml:"defaults"`
	Routes map[string]Route `yaml:"routes"`
}

// abilities lists what each provider can do. "docproc" runs inside the document
// worker and "none" means the job is switched off, so neither is called here.
var abilities = map[string][]string{
	"fake": {"tools", "json", "vision"}, "ollama": {"tools", "json"}, "bedrock": {"tools", "json", "vision"},
	"docproc": nil, "none": nil,
}

func Load(path string) (*Table, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

func Parse(raw []byte) (*Table, error) {
	var t Table
	if err := yaml.UnmarshalWithOptions(raw, &t, yaml.Strict()); err != nil {
		return nil, fmt.Errorf("routes: %w", err)
	}
	var errs []error
	bad := func(job, format string, a ...any) {
		errs = append(errs, fmt.Errorf("routes: %s: "+format, append([]any{job}, a...)...))
	}
	for job, r := range t.Routes {
		if r.Provider == "" {
			r.Provider = t.Defaults.Provider
		}
		if r.TimeoutSeconds == 0 {
			r.TimeoutSeconds = max(t.Defaults.TimeoutSeconds, 60)
		}
		if r.MaxOutputTokens == 0 {
			r.MaxOutputTokens = 1024
		}
		if r.ContextTokens == 0 {
			r.ContextTokens = 8192
		}
		t.Routes[job] = r
		can, known := abilities[r.Provider]
		if !known {
			bad(job, "unknown provider %q", r.Provider)
			continue
		}
		if r.Provider == "none" || r.Provider == "docproc" {
			continue
		}
		if r.Model == "" || r.Model == "UNCONFIRMED" {
			bad(job, "the model is not confirmed yet (intended: %s)", r.Intended)
		}
		// Claude runs where the first part of its name says. Only "in." keeps client
		// data in India: "global." can send it anywhere, and no prefix is refused.
		if r.Provider == "bedrock" && job != "embedding" && r.Model != "" && r.Model != "UNCONFIRMED" && !strings.HasPrefix(r.Model, "in.anthropic.") {
			bad(job, "model %q is not on the India route; it must start with in.anthropic.", r.Model)
		}
		if !slices.Contains([]string{"", "low", "medium", "high"}, r.Effort) || r.Thinking != "" && r.Thinking != "off" {
			bad(job, "effort must be low, medium or high, and thinking can only be off")
		}
		for _, n := range r.Needs {
			if !slices.Contains(can, n) {
				bad(job, "needs %q, which %s cannot do", n, r.Provider)
			}
		}
		if job == "embedding" && r.Dimensions <= 0 {
			bad(job, "dimensions must be set")
		}
		if r.Fallback != "" {
			if f, ok := t.Routes[r.Fallback]; !ok || r.Fallback == job || f.Fallback != "" {
				bad(job, "fallback %q must be another route without a fallback of its own", r.Fallback)
			} else if slices.Contains(r.Needs, "tools") && !slices.Contains(f.Needs, "tools") {
				bad(job, "fallback %q cannot use tools", r.Fallback)
			}
		}
	}
	if len(t.Routes) == 0 {
		errs = append(errs, errors.New("routes: no routes"))
	}
	if t.Defaults.MaxParallel <= 0 {
		t.Defaults.MaxParallel = 8
	}
	return &t, errors.Join(errs...)
}

// For returns the route for a job. Jobs that are not listed do not exist.
func (t *Table) For(job string) (Route, bool) {
	r, ok := t.Routes[job]
	return r, ok && r.Provider != "none" && r.Provider != "docproc"
}
