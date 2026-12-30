// Package verifier lets a paragraph reach a lawyer only when its sources hold
// up. Models point to passages; they are never trusted to write a citation.
package verifier

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/quote"
)

type Paragraph struct {
	Text    string   `json:"text"`
	Sources []string `json:"sources"` // labels we gave the model, such as "S2"
	Quote   string   `json:"quote"`   // exact words from a source, may be empty
}

type Reason string

const (
	OK             Reason = ""
	Empty          Reason = "no text"
	NoSource       Reason = "no source"
	UnknownSource  Reason = "source was not provided"
	WroteCitation  Reason = "wrote its own citation"
	QuoteMissing   Reason = "quote is not in the source"
	NotSupported   Reason = "source does not support the claim"
	OffTopic       Reason = "does not answer the question"
	CouldNotVerify Reason = "could not be verified"
	OnlyAbsence    Reason = "says only that the sources are silent"
	NoFigure       Reason = "figure is not in the source"
	NoSum          Reason = "could not be worked out"
	BadTable       Reason = "table could not be used"
)

// Verdict is a separate model call's view of one claim. Both must hold: a true
// sentence from an unrelated case is as misleading as a false one.
type Verdict struct{ Supported, Relevant bool }

// Support asks whether the sources back the claim and it helps with the question.
type Support func(ctx context.Context, claim string, sources map[string]string) (Verdict, error)

var (
	// A small model at times writes "The source" and stops.
	nothing = regexp.MustCompile(`(?i)^\W*(?:the |this |these )?(?:sources?|passages?|documents?|files?|judgments?|answer)(?: (?:says?|states?|shows?)(?: that)?)?\W*$`)
	quoted  = regexp.MustCompile(`["“”]([^"“”]{12,})["“”]`)
	// Finding nothing in a few passages does not show that a file is silent. A
	// sentence about "the agreement" is about the document and stays.
	silent   = regexp.MustCompile(`(?i)\b(?:sources?|passages?|(?:provided|given|available) (?:documents?|files?|texts?|information|judgments?))\b[^.;]{0,30}\b(?:(?:do|does|did)(?:n't| not)|(?:is|are) silent|(?:contains?|has|have|provides?|gives?) no)\b|\bno (?:information|mention)\b[^.;]{0,60}\b(?:sources?|passages?|provided)\b`)
	caseName = regexp.MustCompile(`\b[A-Z][\w.&']*(?:\s+(?:[A-Z][\w.&']*|of|and|the|&))*\s+(?:(?:v|vs)\.\s*|(?:v|vs|versus)\s+)(?:the\s+)?[A-Z]`)
)

// Check runs the exact checks first, because they are free and certain.
// An error means the answer must stop, not that the paragraph failed.
func Check(ctx context.Context, p Paragraph, given map[string]string, support Support) (Reason, error) {
	if strings.TrimSpace(p.Text) == "" || nothing.MatchString(p.Text) {
		return Empty, nil
	}
	if len(p.Sources) == 0 {
		return NoSource, nil
	}
	used := map[string]string{}
	for _, s := range p.Sources {
		text, ok := given[s]
		if !ok {
			return UnknownSource, nil
		}
		used[s] = text
	}
	if silent.MatchString(p.Text) {
		return OnlyAbsence, nil
	}
	if len(citation.Find(p.Text)) > 0 || caseName.MatchString(p.Text) {
		return WroteCitation, nil
	}
	quotes := []string{}
	if strings.TrimSpace(p.Quote) != "" {
		quotes = append(quotes, p.Quote)
	}
	for _, m := range quoted.FindAllStringSubmatch(p.Text, -1) {
		quotes = append(quotes, m[1])
	}
	for _, q := range quotes {
		if !Contains(used, q) {
			return QuoteMissing, nil
		}
	}
	v, err := support(ctx, p.Text, used)
	switch {
	case ctx.Err() != nil:
		return CouldNotVerify, ctx.Err()
	case err != nil:
		return CouldNotVerify, nil
	case !v.Supported:
		return NotSupported, nil
	case !v.Relevant:
		return OffTopic, nil
	}
	return OK, nil
}

// MayStand says whether a text without a source may stay in a draft, marked for a
// lawyer to check. It may not name a case or a citation, or claim to quote.
func MayStand(text string) bool {
	return strings.TrimSpace(text) != "" && !silent.MatchString(text) && len(citation.Find(text)) == 0 && !caseName.MatchString(text) && !quoted.MatchString(text)
}

// Contains reports whether one source holds the quote, ignoring spacing,
// punctuation and capitals, which scans often change. Every word must match.
func Contains(sources map[string]string, words string) bool {
	for _, s := range sources {
		if quote.In(s, words) {
			return true
		}
	}
	return false
}

const SupportRules = `You check one claim from a research answer against source passages from court judgments.
First decide "verdict". Reply "supported" only when the passages state the claim or it follows directly from them.
Reply "partly" when only some of it is stated. Reply "not_supported" when it is missing, reversed or overstated.
Then decide "answers_question": true only when the claim helps answer the question that was asked. A correct statement about a different subject is false.
Use only the passages. Do not use what you know.`

const SupportSchema = `{"type":"object","properties":{"verdict":{"type":"string","enum":["supported","partly","not_supported"]},"answers_question":{"type":"boolean"}},"required":["verdict","answers_question"]}`

// ParseVerdict reads the support reply. Anything unexpected is an error.
func ParseVerdict(reply string) (Verdict, error) {
	var r struct {
		Verdict string `json:"verdict"`
		Answers *bool  `json:"answers_question"`
	}
	if err := json.Unmarshal([]byte(reply), &r); err != nil || r.Answers == nil {
		return Verdict{}, errors.New("verifier: unreadable verdict")
	}
	switch r.Verdict {
	case "supported":
		return Verdict{true, *r.Answers}, nil
	case "partly", "not_supported":
		return Verdict{false, *r.Answers}, nil
	}
	return Verdict{}, errors.New("verifier: unknown verdict")
}
