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
	CacheWritten          int64 // part of Input, like Cached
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

// outsideSource is the first source outside the firm that a planner is told of, and its first court.
var outsideSource = regexp.MustCompile(`Sources outside the firm, by ID:\n- ([^:\n]+): [^;\n]*(?:; courts: (\S+) \()?`)

var firstSource = regexp.MustCompile(`<source id="([^"]+)">\n(?:\([^)\n]*\)\n)?((?:\S+\s+){5,9})`)

// played fills the two forms an answer needs, so tests cover the whole path: a
// paragraph quoting the first source, and a check that accepts it.
func played(prompt Prompt) string {
	if strings.Contains(string(prompt.Schema), `"verdict"`) {
		return `{"verdict":"supported","answers_question":true}`
	}
	if strings.Contains(string(prompt.Schema), `"disagree"`) { // case facts held against a new one: our code finds the plain clashes
		return `{"disagree":[]}`
	}
	if strings.Contains(string(prompt.Schema), `"clearer"`) { // the same question, worded politely
		_, asked, _ := strings.Cut(prompt.Messages[len(prompt.Messages)-1].Text(), "Question:\n")
		b, _ := json.Marshal(map[string]string{"clearer": "Please answer this: " + asked})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"assumptions"`) { // a plan for the lawyer to approve
		asked := prompt.Messages[len(prompt.Messages)-1].Text()
		steps := []string{"Search the case files.", "Search the law library.", "Write the answer from what was found."}
		if _, change, ok := strings.Cut(asked, "The lawyer wants it changed:\n"); ok {
			steps = append(steps, "Do this too: "+strings.TrimSpace(change))
		}
		plan := map[string]any{"steps": steps, "assumptions": []string{"The files hold the whole correspondence."}}
		// Asked to look outside, it repeats the whole question, names and all: our code has to clean it.
		_, question, _ := strings.Cut(asked, "The lawyer asks:\n")
		question, _, _ = strings.Cut(question, "\n")
		if from := outsideSource.FindStringSubmatch(asked); from != nil && strings.HasPrefix(question, "Look outside for ") {
			words := strings.TrimPrefix(question, "Look outside for ")
			plan["searches"] = []map[string]string{{"source": from[1], "court": from[2], "words": words}}
		}
		b, _ := json.Marshal(plan)
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"points_at_someone"`) { // the second check of a search
		b, _ := json.Marshal(map[string]bool{"points_at_someone": strings.Contains(prompt.Messages[len(prompt.Messages)-1].Text(), "our own warehouse")})
		return string(b)
	}
	found := firstSource.FindStringSubmatch(prompt.System)
	if found == nil {
		return "{}"
	}
	quote := strings.TrimSpace(found[2])
	if strings.Contains(string(prompt.Schema), `"findings"`) { // the second reader: all is well, unless the question asks it to mind
		findings := []map[string]any{}
		if asked := prompt.Messages[len(prompt.Messages)-1].Text(); strings.Contains(strings.ToLower(asked), "mind the first point") {
			findings = append(findings, map[string]any{"paragraph": 1, "problem": "overstated", "source": found[1], "quote": quote,
				"better": map[string]any{"text": "On a second reading the source begins with these words: " + quote, "sources": []string{found[1]}, "quote": quote}})
		}
		b, _ := json.Marshal(map[string]any{"findings": findings})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"strength"`) { // one point of the other side, with our reply
		b, _ := json.Marshal(map[string]any{"points": []map[string]any{{"text": "The other side could point to these words: " + quote, "sources": []string{found[1]}, "quote": quote, "strength": "strong",
			"reply": map[string]any{"text": "We can answer that the source only begins with these words: " + quote, "sources": []string{found[1]}, "quote": quote}}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"court_order"`) { // what a file is: its title from its first words, no date
		b, _ := json.Marshal(map[string]string{"title": strings.Join(strings.Fields(quote)[:min(6, len(strings.Fields(quote)))], " "), "date": "", "kind": "other"})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"answers"`) { // one cell of a review table
		b, _ := json.Marshal(map[string]any{"answers": []map[string]string{{"answer": "Yes, it begins: " + quote, "source": found[1], "quote": quote}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"places"`) { // what a contract says on one topic
		b, _ := json.Marshal(map[string]any{"places": []map[string]string{{"source": found[1], "quote": quote}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"fallback"`) { // one rule of a playbook held against it: always differs, so a test sees an edit
		b, _ := json.Marshal(map[string]string{"result": "differs", "reason": "The contract begins with these words: " + quote, "source": found[1], "quote": quote})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"old"`) { // the change that would make it meet the rule
		b, _ := json.Marshal(map[string]string{"old": quote, "new": "Other words"})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"gaps"`) { // the gaps of one section of a draft: the first is filled, the others stay open
		b, _ := json.Marshal(map[string]any{"gaps": []map[string]any{{"gap": 1, "value": quote, "source": found[1], "quote": quote}}})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"source"`) && strings.Contains(string(prompt.Schema), `"required":["source","quote"]`) && !strings.Contains(string(prompt.Schema), `"problems"`) { // a source for one paragraph
		b, _ := json.Marshal(map[string]string{"source": found[1], "quote": quote})
		return string(b)
	}
	if strings.Contains(string(prompt.Schema), `"problems"`) { // one reading of the search for problems
		b, _ := json.Marshal(map[string]any{"problems": []map[string]string{{"kind": "risk", "title": "The file begins with words worth a look.", "serious": "low", "source": found[1], "quote": quote}}, "statements": []map[string]string{{"source": found[1], "quote": quote}}})
		return string(b)
	}
	if !strings.Contains(string(prompt.Schema), `"paragraphs"`) {
		return "{}"
	}
	if strings.Contains(string(prompt.Schema), `"ask_next"`) {
		return composed(prompt, found[1], quote)
	}
	all := []map[string]any{{"text": "The source begins with these words: " + quote, "sources": []string{found[1]}, "quote": quote}}
	if strings.Contains(prompt.System, "write one whole document") { // with a greeting, a gap and a request around it
		plain := func(text string) map[string]any {
			return map[string]any{"text": text, "sources": []string{}, "quote": ""}
		}
		all = []map[string]any{plain("Dear Sir or Madam,"), plain("This letter is sent to you at [[your address]]."), all[0], plain("We ask you to reply within a reasonable time.")}
	}
	b, _ := json.Marshal(map[string]any{"paragraphs": all})
	return string(b)
}

var (
	eachSource = regexp.MustCompile(`(?s)<source id="([^"]+)">\n(.*?)</source>`)
	inRupees   = regexp.MustCompile(`((?:\p{L}+ ){1,3})[^.\d]{0,20}(Rs\. [\d,]*\d)`)
)

// composed plays an answer with a section and questions to go on with. Asked to "add
// up" or for a "table", it also uses the amounts the sources give.
func composed(prompt Prompt, label, quote string) string {
	asked := ""
	for _, m := range prompt.Messages {
		asked += strings.ToLower(m.Text())
	}
	figures, rows := []map[string]string{}, [][]map[string]string{}
	for _, source := range eachSource.FindAllStringSubmatch(prompt.System, -1) {
		if m := inRupees.FindStringSubmatch(source[2]); m != nil {
			what := strings.TrimSpace(m[1])
			figures = append(figures, map[string]string{"what": what, "value": m[2], "source": source[1]})
			rows = append(rows, []map[string]string{{"text": what, "source": source[1], "quote": what}, {"text": m[2], "source": source[1], "quote": m[2]}})
		}
	}
	paragraphs := []map[string]any{{"section": "conclusion", "text": "The source begins with these words: " + quote, "sources": []string{label}, "quote": quote}}
	if strings.Contains(asked, "add up") && len(figures) > 1 {
		paragraphs = append(paragraphs, map[string]any{"text": "Total of the amounts", "sources": []string{}, "quote": "", "calculation": map[string]any{"kind": "sum", "figures": figures}})
	}
	if strings.Contains(asked, "table") && len(rows) > 0 {
		paragraphs = append(paragraphs, map[string]any{"text": "Amounts in the files", "sources": []string{}, "quote": "", "table": map[string]any{"columns": []string{"Item", "Amount"}, "rows": rows, "total": "Amount"}})
	}
	b, _ := json.Marshal(struct { // in this order: the paragraphs are read first
		Paragraphs []map[string]any `json:"paragraphs"`
		AskNext    []string         `json:"ask_next"`
	}{paragraphs, []string{"What else does this file say?"}})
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
