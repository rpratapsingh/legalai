package provider

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// The finder is the fake model for tests at full size. It answers from the text
// by plain word matching, so a test that plants facts knows every right answer.
const finderModel = "finder"

var (
	anySource = regexp.MustCompile(`(?s)<source id="([^"]+)">\n(?:\([^)\n]*\)\n)?(.*?)\n?</source>`)
	ending    = regexp.MustCompile(`[.?!](?:\s+|$)`)
	questions = regexp.MustCompile(`(?s)Question:\n(.*?)(?:\n|$)`)
	wordy     = regexp.MustCompile(`[a-z]{4,}`)
	ignored   = []string{"what", "which", "when", "this", "that", "does", "with", "from", "have", "document", "file"}
)

type said struct{ source, sentence string }

func spoken(system string) (out []said) {
	for _, m := range anySource.FindAllStringSubmatch(system, -1) {
		text, from := strings.Join(strings.Fields(m[2]), " "), 0
		for _, e := range ending.FindAllStringIndex(text, -1) {
			if strings.HasSuffix(text[:e[0]], "Rs") {
				continue // "Rs. 500" does not end a sentence
			}
			if s := strings.TrimSpace(text[from:e[1]]); len(strings.Fields(s)) > 3 {
				out = append(out, said{m[1], s})
			}
			from = e[1]
		}
	}
	return out
}

func found(p Prompt) string {
	schema := string(p.Schema)
	reply := map[string]any{}
	all := spoken(p.System)
	switch {
	case strings.Contains(schema, `"verdict"`):
		return `{"verdict":"supported","answers_question":true}`
	case strings.Contains(schema, `"answers"`):
		answers := []map[string]string{}
		if m := questions.FindStringSubmatch(p.Messages[len(p.Messages)-1].Text()); m != nil {
			need := slices.DeleteFunc(wordy.FindAllString(strings.ToLower(m[1]), -1), func(w string) bool { return slices.Contains(ignored, w) })
			for _, s := range all {
				low := strings.ToLower(s.sentence)
				if len(need) > 0 && len(answers) < 5 && !slices.ContainsFunc(need, func(w string) bool { return !strings.Contains(low, w) }) {
					answers = append(answers, map[string]string{"answer": "Yes. " + s.sentence, "source": s.source, "quote": s.sentence})
				}
			}
		}
		reply["answers"] = answers
	case strings.Contains(schema, `"problems"`):
		problems, statements := []map[string]string{}, []map[string]string{}
		for _, s := range all {
			low := strings.ToLower(s.sentence)
			if kind := map[bool]string{true: "risk"}[strings.Contains(low, "penalty")]; kind != "" {
				problems = append(problems, map[string]string{"kind": kind, "title": s.sentence, "serious": "high", "source": s.source, "quote": s.sentence})
			}
			if strings.Contains(low, "annexure") {
				problems = append(problems, map[string]string{"kind": "missing_paper", "title": s.sentence, "serious": "medium", "source": s.source, "quote": s.sentence})
			}
			if strings.Contains(low, "delivered on") {
				statements = append(statements, map[string]string{"source": s.source, "quote": s.sentence})
			}
		}
		reply["problems"], reply["statements"] = problems[:min(len(problems), 5)], statements[:min(len(statements), 8)]
	case strings.Contains(schema, `"pairs"`):
		pairs := []map[string]string{}
		for i, a := range all {
			what, day, ok := strings.Cut(a.sentence, " on ")
			for _, b := range all[i+1:] {
				if other, later, _ := strings.Cut(b.sentence, " on "); ok && other == what && later != day && len(pairs) < 10 {
					pairs = append(pairs, map[string]string{"first": a.source, "second": b.source, "disagree": "They give two days for one delivery."})
				}
			}
		}
		reply["pairs"] = pairs
	}
	b, _ := json.Marshal(reply)
	return string(b)
}
