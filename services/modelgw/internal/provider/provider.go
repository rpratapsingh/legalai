// Package provider talks to the places models run.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

// ErrBusy means trying again, or elsewhere, may work.
var ErrBusy = errors.New("provider: busy or unavailable")

type Message struct {
	Role   string // "user" or "assistant"
	Blocks []Block
}

// Block has exactly one part set.
type Block struct {
	Text   string
	Call   *Call
	Result *Result
	State  []byte // what this model gave us to send back unchanged
}

type Call struct {
	ID, Name string
	Input    json.RawMessage // always an object
}

type Result struct {
	CallID, Name, Text string
	Failed             bool
}

type Tool struct {
	Name, Description string
	Schema            json.RawMessage
}

type Prompt struct {
	System   string
	Tools    []Tool
	Messages []Message
	Schema   json.RawMessage
}

// Text joins the written parts of a message.
func (m Message) Text() string {
	var b strings.Builder
	for _, x := range m.Blocks {
		b.WriteString(x.Text)
	}
	return b.String()
}

// Event is one thing a model sent. Exactly one part is set.
type Event struct {
	Text  string
	Call  *Call
	State []byte
}

// Emit hands an event on at once.
type Emit func(Event) error

type Usage struct {
	Input, Output, Cached int64
	CutShort, Declined    bool
}

type Provider interface {
	Generate(ctx context.Context, r routes.Route, p Prompt, emit Emit) (Usage, error)
	// Embed also says how many tokens it read, 0 when the model does not tell.
	Embed(ctx context.Context, r routes.Route, texts []string) ([][]float32, int64, error)
}

// Fake gives fixed answers for tests. It repeats what it was asked. Given tools,
// it asks for each reading tool it knows once, in a fixed order, and then stops.
type Fake struct{}

func (Fake) Generate(_ context.Context, r routes.Route, p Prompt, emit Emit) (Usage, error) {
	last := p.Messages[len(p.Messages)-1].Text()
	if p.Schema != nil && r.Model == finderModel {
		return Usage{Input: 1, Output: 1}, emit(Event{Text: found(p)})
	}
	if p.Schema != nil {
		return Usage{Input: 1, Output: 1}, emit(Event{Text: played(p)})
	}
	if len(p.Tools) > 0 {
		return Usage{Input: int64(len(p.System) / 4), Output: 8}, emit(nextStep(p))
	}
	words := strings.Fields("fake answer to: " + last)
	for i, w := range words {
		if i > 0 {
			w = " " + w
		}
		if err := emit(Event{Text: w}); err != nil {
			return Usage{}, err
		}
	}
	return Usage{Input: int64(len(p.System) / 4), Output: int64(len(words))}, nil
}

var firstSource = regexp.MustCompile(`<source id="([^"]+)">\n(?:\([^)\n]*\)\n)?((?:\S+\s+){5,9})`)

// played fills the two forms an answer needs, so tests cover the whole path: a
// paragraph quoting the first source, and a check that accepts it.
func played(prompt Prompt) string {
	if strings.Contains(string(prompt.Schema), `"verdict"`) {
		return `{"verdict":"supported","answers_question":true}`
	}
	m := firstSource.FindStringSubmatch(prompt.System)
	if m == nil {
		return "{}"
	}
	quote := strings.TrimSpace(m[2])
	if strings.Contains(string(prompt.Schema), `"court_order"`) { // what a file is: its title from its first words, no date
		b, _ := json.Marshal(map[string]string{"title": strings.Join(strings.Fields(quote)[:min(6, len(strings.Fields(quote)))], " "), "date": "", "kind": "other"})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"answers"`) { // one cell of a review table
		b, _ := json.Marshal(map[string]any{"answers": []map[string]string{{"answer": "Yes, it begins: " + quote, "source": m[1], "quote": quote}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"places"`) { // what a contract says on one topic
		b, _ := json.Marshal(map[string]any{"places": []map[string]string{{"source": m[1], "quote": quote}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"fallback"`) { // one rule of a playbook held against it: always differs, so a test sees an edit
		b, _ := json.Marshal(map[string]string{"result": "differs", "reason": "The contract begins with these words: " + quote, "source": m[1], "quote": quote})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"old"`) { // the change that would make it meet the rule
		b, _ := json.Marshal(map[string]string{"old": quote, "new": "Other words"})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"gaps"`) { // the gaps of one section of a draft: the first is filled, the others stay open
		b, _ := json.Marshal(map[string]any{"gaps": []map[string]any{{"gap": 1, "value": quote, "source": m[1], "quote": quote}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"source"`) && strings.Contains(string(prompt.Schema), `"required":["source","quote"]`) && !strings.Contains(string(prompt.Schema), `"problems"`) { // a source for one paragraph
		b, _ := json.Marshal(map[string]string{"source": m[1], "quote": quote})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"problems"`) { // one reading of the search for problems
		b, _ := json.Marshal(map[string]any{"problems": []map[string]string{{"kind": "risk", "title": "The file begins with words worth a look.", "serious": "low", "source": m[1], "quote": quote}}, "statements": []map[string]string{{"source": m[1], "quote": quote}}})
		return string(b)
	}
	if !strings.Contains(string(prompt.Schema), `"paragraphs"`) {
		return "{}"
	}
	b, _ := json.Marshal(map[string]any{"paragraphs": []map[string]any{{"text": "The source begins with these words: " + quote, "sources": []string{m[1]}, "quote": quote}}})
	return string(b)
}

func nextStep(p Prompt) Event {
	asked, done := "", map[string]bool{}
	for _, m := range p.Messages {
		if asked == "" {
			asked = m.Text()
		}
		for _, b := range m.Blocks {
			if b.Call != nil {
				done[b.Call.Name] = true
			}
		}
	}
	query, _ := json.Marshal(map[string]string{"query": asked})
	question, _ := json.Marshal(map[string]string{"question": asked})
	script := []Call{{Name: "list_files", Input: json.RawMessage("{}")}, {Name: "search_files", Input: query}, {Name: "search_law", Input: query}}
	if strings.Contains(strings.ToLower(asked), "every file") {
		script = []Call{{Name: "review_files", Input: question}}
	}
	if slices.ContainsFunc(p.Tools, func(t Tool) bool { return t.Name == "propose_draft" }) { // a request for a document, with the invented samples
		script = []Call{{Name: "search_library", Input: json.RawMessage("{}")}, {Name: "propose_draft", Input: json.RawMessage(`{"title":"Notice to the tenant","item":"Notice for unpaid rent (sample)"}`)}}
		if strings.Contains(strings.ToLower(asked), "playbook") {
			script[1] = Call{Name: "propose_contract_review", Input: json.RawMessage(`{"file":"supply agreement.docx","item":"Supply agreement, buyer's side (sample)"}`)}
		}
	}
	for _, step := range script {
		if !done[step.Name] && slices.ContainsFunc(p.Tools, func(t Tool) bool { return t.Name == step.Name }) {
			step.ID = fmt.Sprintf("call_%d", len(done)+1)
			return Event{Call: &step}
		}
	}
	return Event{Text: "I have read enough to answer."}
}

func (Fake) Embed(_ context.Context, r routes.Route, texts []string) ([][]float32, int64, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = make([]float32, r.Dimensions)
		for _, w := range strings.Fields(strings.ToLower(t)) {
			h := uint32(2166136261)
			for _, b := range []byte(w) {
				h = (h ^ uint32(b)) * 16777619
			}
			out[i][h%uint32(r.Dimensions)]++
		}
	}
	return out, int64(len(texts)), nil
}
