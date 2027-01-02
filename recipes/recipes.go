// Package recipes holds the task recipes the agents service can run. They are
// part of the build, so a run always matches a reviewed version.
package recipes

import (
	"embed"
	"errors"
	"fmt"
	"path"

	"github.com/goccy/go-yaml"
)

//go:embed *.yaml
var files embed.FS

type Recipe struct {
	Name    string `yaml:"name"`
	Version int    `yaml:"version"`
	Title   string `yaml:"title"`
	Goal    string `yaml:"goal"`
	Job     string `yaml:"job"`
	Rules   string `yaml:"rules"`
	Limits  Limits `yaml:"limits"`
}

type Limits struct {
	Files         int `yaml:"files"`
	AskAbovePages int `yaml:"ask_above_pages"`
	ModelCalls    int `yaml:"model_calls"`
	Parallel      int `yaml:"parallel"`
	Batch         int `yaml:"batch"`
}

// Load reads and checks every recipe, so a mistake stops the service at start.
func Load() (map[string]Recipe, error) {
	names, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	out := map[string]Recipe{}
	for _, n := range names {
		raw, err := files.ReadFile(n.Name())
		if err != nil {
			return nil, err
		}
		var r Recipe
		if err := yaml.UnmarshalWithOptions(raw, &r, yaml.Strict()); err != nil {
			return nil, fmt.Errorf("recipe %s: %w", n.Name(), err)
		}
		l := r.Limits
		if r.Name+".yaml" != path.Base(n.Name()) || r.Version < 1 || r.Title == "" || r.Job == "" || r.Rules == "" || min(l.Files, l.AskAbovePages, l.ModelCalls, l.Parallel, l.Batch) < 1 {
			return nil, errors.New("recipe " + n.Name() + " has a wrong name or a missing setting")
		}
		out[r.Name] = r
	}
	return out, nil
}

//go:embed agents/*.yaml
var agentFiles embed.FS

// Agent is a recipe in which the model chooses the steps. It can use only the
// tools named here.
type Agent struct {
	Name    string      `yaml:"name"`
	Version int         `yaml:"version"`
	Title   string      `yaml:"title"`
	Job     string      `yaml:"job"`
	Tools   []string    `yaml:"tools"`
	Rules   string      `yaml:"rules"`
	Limits  AgentLimits `yaml:"limits"`
	// Plan is what this recipe does in any case. A lawyer who asked for a plan sees it
	// when the model gives none that can be used.
	Plan []string `yaml:"plan"`
}

type AgentLimits struct {
	Turns     int `yaml:"turns"`
	Calls     int `yaml:"calls"`
	Minutes   int `yaml:"minutes"`
	Questions int `yaml:"questions"`
	Parallel  int `yaml:"parallel"`
	Parts     int `yaml:"parts"`
	Segments  int `yaml:"segments"`
}

func LoadAgents() (map[string]Agent, error) {
	names, err := agentFiles.ReadDir("agents")
	if err != nil {
		return nil, err
	}
	out := map[string]Agent{}
	for _, n := range names {
		raw, err := agentFiles.ReadFile("agents/" + n.Name())
		if err != nil {
			return nil, err
		}
		var r Agent
		if err := yaml.UnmarshalWithOptions(raw, &r, yaml.Strict()); err != nil {
			return nil, fmt.Errorf("recipe %s: %w", n.Name(), err)
		}
		l := r.Limits
		if r.Name+".yaml" != n.Name() || r.Version < 1 || r.Title == "" || r.Job == "" || r.Rules == "" || len(r.Tools) == 0 || len(r.Plan) == 0 || min(l.Turns, l.Calls, l.Minutes, l.Questions, l.Parallel, l.Parts, l.Segments) < 1 {
			return nil, errors.New("recipe " + n.Name() + " has a wrong name or a missing setting")
		}
		out[r.Name] = r
	}
	return out, nil
}

//go:embed tables/review_table.yaml
var tableFile []byte

// Table is the recipe for review tables: one question for each column, asked of
// one file at a time.
type Table struct {
	Name        string                `yaml:"name"`
	Version     int                   `yaml:"version"`
	Job         string                `yaml:"job"`
	Rules       string                `yaml:"rules"`
	Limits      TableLimits           `yaml:"limits"`
	Suggestions map[string][]Question `yaml:"suggestions"` // by kind of matter
}

type TableLimits struct {
	Files    int `yaml:"files"`
	Columns  int `yaml:"columns"`
	Cells    int `yaml:"cells"`
	Parallel int `yaml:"parallel"`
}

// Question is one column.
type Question struct {
	Title    string   `yaml:"title"`
	Question string   `yaml:"question"`
	Kind     string   `yaml:"kind"`
	Choices  []string `yaml:"choices"`
}

func LoadTable() (t Table, err error) {
	if err = yaml.UnmarshalWithOptions(tableFile, &t, yaml.Strict()); err != nil {
		return t, fmt.Errorf("recipe review_table: %w", err)
	}
	l := t.Limits
	if t.Name != "review_table" || t.Version < 1 || t.Job == "" || t.Rules == "" || min(l.Files, l.Columns, l.Cells, l.Parallel) < 1 || len(t.Suggestions) == 0 {
		return t, errors.New("recipe review_table has a missing setting")
	}
	return t, nil
}

//go:embed drafts/write_draft.yaml
var draftFile []byte

// Draft is the recipe that writes a draft from a template: one rule for filling
// its gaps, one for a section without fixed wording, and one for finding a source.
type Draft struct {
	Name    string `yaml:"name"`
	Version int    `yaml:"version"`
	Job     string `yaml:"job"`
	Fill    string `yaml:"fill"`
	Write   string `yaml:"write"`
	Find    string `yaml:"find"`
	// Document is for a whole document without a template.
	Document string      `yaml:"document"`
	Limits   DraftLimits `yaml:"limits"`
}

type DraftLimits struct {
	Files      int `yaml:"files"`
	Sections   int `yaml:"sections"`
	Paragraphs int `yaml:"paragraphs"`
	Parallel   int `yaml:"parallel"`
	Sources    int `yaml:"sources"`
}

func LoadDraft() (d Draft, err error) {
	if err = yaml.UnmarshalWithOptions(draftFile, &d, yaml.Strict()); err != nil {
		return d, fmt.Errorf("recipe write_draft: %w", err)
	}
	l := d.Limits
	if d.Name != "write_draft" || d.Version < 1 || d.Job == "" || d.Fill == "" || d.Write == "" || d.Find == "" || d.Document == "" || min(l.Files, l.Sections, l.Paragraphs, l.Parallel, l.Sources) < 1 {
		return d, errors.New("recipe write_draft has a missing setting")
	}
	return d, nil
}

//go:embed contracts/review_contract.yaml
var contractFile []byte

// Contract is the recipe that holds a contract against a playbook: one rule for
// finding what the contract says on a topic, and one for judging it.
type Contract struct {
	Name    string         `yaml:"name"`
	Version int            `yaml:"version"`
	Job     string         `yaml:"job"`
	Judge   string         `yaml:"judge_job"`
	Read    string         `yaml:"read"`
	Compare string         `yaml:"compare"`
	Change  string         `yaml:"change"`
	Limits  ContractLimits `yaml:"limits"`
}

type ContractLimits struct {
	Parallel int `yaml:"parallel"`
	Sources  int `yaml:"sources"`
}

func LoadContract() (r Contract, err error) {
	if err = yaml.UnmarshalWithOptions(contractFile, &r, yaml.Strict()); err != nil {
		return r, fmt.Errorf("recipe review_contract: %w", err)
	}
	if r.Name != "review_contract" || r.Version < 1 || r.Job == "" || r.Judge == "" || r.Read == "" || r.Compare == "" || r.Change == "" || min(r.Limits.Parallel, r.Limits.Sources) < 1 {
		return r, errors.New("recipe review_contract has a missing setting")
	}
	return r, nil
}

//go:embed problems/find_problems.yaml
var problemsFile []byte

// Problems is the recipe that looks for problems: one rule for reading a file, and
// one for comparing what different files say.
type Problems struct {
	Name    string         `yaml:"name"`
	Version int            `yaml:"version"`
	Job     string         `yaml:"job"`
	Read    string         `yaml:"read"`
	Compare string         `yaml:"compare"`
	Limits  ProblemsLimits `yaml:"limits"`
}

type ProblemsLimits struct {
	Files      int `yaml:"files"`
	Statements int `yaml:"statements"`
	Parallel   int `yaml:"parallel"`
}

func LoadProblems() (r Problems, err error) {
	if err = yaml.UnmarshalWithOptions(problemsFile, &r, yaml.Strict()); err != nil {
		return r, fmt.Errorf("recipe find_problems: %w", err)
	}
	if r.Name != "find_problems" || r.Version < 1 || r.Job == "" || r.Read == "" || r.Compare == "" || min(r.Limits.Files, r.Limits.Statements, r.Limits.Parallel) < 1 {
		return r, errors.New("recipe find_problems has a missing setting")
	}
	return r, nil
}

//go:embed relations/find_relations.yaml
var relationsFile []byte

// Relations is the recipe that finds how files belong together: one rule for
// reading which papers a file names, and one for choosing the file that is meant.
type Relations struct {
	Name    string          `yaml:"name"`
	Version int             `yaml:"version"`
	Job     string          `yaml:"job"`
	Read    string          `yaml:"read"`
	Pick    string          `yaml:"pick"`
	Limits  RelationsLimits `yaml:"limits"`
}

type RelationsLimits struct {
	First    int `yaml:"first"`
	Choices  int `yaml:"choices"`
	Parallel int `yaml:"parallel"`
}

func LoadRelations() (r Relations, err error) {
	if err = yaml.UnmarshalWithOptions(relationsFile, &r, yaml.Strict()); err != nil {
		return r, fmt.Errorf("recipe find_relations: %w", err)
	}
	if r.Name != "find_relations" || r.Version < 1 || r.Job == "" || r.Read == "" || r.Pick == "" || min(r.Limits.First, r.Limits.Choices, r.Limits.Parallel) < 1 {
		return r, errors.New("recipe find_relations has a missing setting")
	}
	return r, nil
}

//go:embed brief/case_summary.yaml
var briefFile []byte

// Brief is the recipe for the case summary written when legalAI goes over a whole
// matter by itself.
type Brief struct {
	Name    string      `yaml:"name"`
	Version int         `yaml:"version"`
	Job     string      `yaml:"job"`
	Request string      `yaml:"request"`
	Limits  BriefLimits `yaml:"limits"`
}

type BriefLimits struct {
	Files      int `yaml:"files"`
	Passages   int `yaml:"passages"`
	Paragraphs int `yaml:"paragraphs"`
}

func LoadBrief() (r Brief, err error) {
	if err = yaml.UnmarshalWithOptions(briefFile, &r, yaml.Strict()); err != nil {
		return r, fmt.Errorf("recipe case_summary: %w", err)
	}
	if r.Name != "case_summary" || r.Version < 1 || r.Job == "" || r.Request == "" || min(r.Limits.Files, r.Limits.Passages, r.Limits.Paragraphs) < 1 {
		return r, errors.New("recipe case_summary has a missing setting")
	}
	return r, nil
}
