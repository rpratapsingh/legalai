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
	// Prices are in US dollars for a million tokens. Without them a call has no cost.
	InputPrice  float64 `yaml:"input_price"`
	CachedPrice float64 `yaml:"cached_price"` // of input read from the provider's cache
	OutputPrice float64 `yaml:"output_price"`
	// CacheWritePrice is of input the provider put into its cache.
	CacheWritePrice float64 `yaml:"cache_write_price"`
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
		MostDollars    float64  `yaml:"most_dollars"` // for a Claude trial: nothing is called past this
	} `yaml:"defaults"`
	Routes map[string]Route `yaml:"routes"`
}

// trial is the direct line to Claude. It leaves India, so it exists for one thing:
// to judge answers on invented papers and public judgments, on a developer's computer.
const trial = "claude-trial"

// abilities lists what each provider can do. "docproc" runs inside the document
// worker and "none" means the job is switched off, so neither is called here.
var abilities = map[string][]string{
	"fake": {"tools", "json", "vision"}, "ollama": {"tools", "json"}, "bedrock": {"tools", "json", "vision"}, trial: {"tools", "json"},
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
	var table Table
	if err := yaml.UnmarshalWithOptions(raw, &table, yaml.Strict()); err != nil {
		return nil, fmt.Errorf("routes: %w", err)
	}
	var errs []error
	bad := func(job, format string, a ...any) {
		errs = append(errs, fmt.Errorf("routes: %s: "+format, append([]any{job}, a...)...))
	}
	for job, route := range table.Routes {
		if route.Provider == "" {
			route.Provider = table.Defaults.Provider
		}
		if route.TimeoutSeconds == 0 {
			route.TimeoutSeconds = max(table.Defaults.TimeoutSeconds, 60)
		}
		if route.MaxOutputTokens == 0 {
			route.MaxOutputTokens = 1024
		}
		if route.ContextTokens == 0 {
			route.ContextTokens = 8192
		}
		table.Routes[job] = route
		can, known := abilities[route.Provider]
		if !known {
			bad(job, "unknown provider %q", route.Provider)
			continue
		}
		if route.Provider == "none" || route.Provider == "docproc" {
			continue
		}
		if route.Model == "" || route.Model == "UNCONFIRMED" {
			bad(job, "the model is not confirmed yet (intended: %s)", route.Intended)
		}
		// Claude runs where the first part of its name says. Only "in." keeps client
		// data in India: "global." can send it anywhere, and no prefix is refused.
		if route.Provider == "bedrock" && job != "embedding" && route.Model != "" && route.Model != "UNCONFIRMED" && !strings.HasPrefix(route.Model, "in.anthropic.") {
			bad(job, "model %q is not on the India route; it must start with in.anthropic.", route.Model)
		}
		if route.Provider == trial && (table.Profile != trial || table.Defaults.MostDollars <= 0 || route.OutputPrice <= 0) {
			bad(job, "the direct line to Claude is only for the trial, with a limit in dollars and every price")
		}
		if !slices.Contains([]string{"", "low", "medium", "high"}, route.Effort) || route.Thinking != "" && route.Thinking != "off" {
			bad(job, "effort must be low, medium or high, and thinking can only be off")
		}
		for _, n := range route.Needs {
			if !slices.Contains(can, n) {
				bad(job, "needs %q, which %s cannot do", n, route.Provider)
			}
		}
		// A missing price would count as free, so there are four or none. A model
		// that makes vectors writes nothing and has no cache: it has the first alone.
		if prices := []float64{route.InputPrice, route.CachedPrice, route.CacheWritePrice, route.OutputPrice}; route.Dimensions == 0 && slices.Max(prices) != 0 && slices.Min(prices) <= 0 || slices.Min(prices) < 0 {
			bad(job, "needs all four prices, each above zero, or none")
		}
		if job == "embedding" && route.Dimensions <= 0 {
			bad(job, "dimensions must be set")
		}
		if route.Fallback != "" {
			if f, ok := table.Routes[route.Fallback]; !ok || route.Fallback == job || f.Fallback != "" {
				bad(job, "fallback %q must be another route without a fallback of its own", route.Fallback)
			} else if slices.Contains(route.Needs, "tools") && !slices.Contains(f.Needs, "tools") {
				bad(job, "fallback %q cannot use tools", route.Fallback)
			}
		}
	}
	// A model that checks its own work misses its own mistakes. Test models are exempt.
	if second, ok := table.Routes["second_reader"]; ok && second.Provider != "fake" {
		if first := table.Routes["research_answer"]; second.Provider == first.Provider && second.Model == first.Model && (second.Model != "UNCONFIRMED" || second.Intended == first.Intended) {
			bad("second_reader", "must not be the model that writes answers")
		}
	}
	if len(table.Routes) == 0 {
		errs = append(errs, errors.New("routes: no routes"))
	}
	if table.Defaults.MaxParallel <= 0 {
		table.Defaults.MaxParallel = 8
	}
	return &table, errors.Join(errs...)
}

// For returns the route for a job. Jobs that are not listed do not exist.
func (t *Table) For(job string) (Route, bool) {
	r, ok := t.Routes[job]
	return r, ok && r.Provider != "none" && r.Provider != "docproc"
}
