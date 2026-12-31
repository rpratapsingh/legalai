package writer

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/verifier"
)

// SecondJob reads a whole answer again. Its route must not be the model that wrote it.
const SecondJob = "second_reader"

// Reading is what the second reader did. Done is false when it could not be asked
// or its reply was of no use; each paragraph had then passed its own checks already.
type Reading struct {
	Done                       bool
	Checked, Repaired, Removed int
}

const (
	breaksRule = "breaks_rule"
	disagrees  = "contradicts_itself"

	// What a lawyer is told when a paragraph stays although the second reader minds.
	RuleBroken = "The second reader thinks this does not follow one of the firm's review rules."
	Disagrees  = "The second reader thinks this does not agree with another point of the answer. Read both."
)

const secondRules = `You are the second reader of an answer that somebody else wrote for a lawyer in India. You did not write it, so trust nothing in it.
Hold every numbered paragraph against the sources. Each source has a label such as S1, and each paragraph names the labels it relies on.
Report a paragraph only when something is wrong with it:
"contradicted": a source says otherwise. "overstated": it claims more than the sources say. "missing_condition": it leaves out a condition or an exception that the sources give and that changes the answer. "contradicts_itself": it cannot be true together with another paragraph. "breaks_rule": it does not follow one of the firm's rules, if there are any.
For the first three give the source that shows it, and in "quote" the 4 to 40 words of that source that show it, copied exactly.
In "better" write the paragraph as it should be, from the sources only, with its labels and an exact quote. Leave its text empty when the paragraph should go.
Never write a case name, a citation or a label inside a text. Report nothing about style. When all is well return an empty list.`

const secondSchema = `{"type":"object","properties":{"findings":{"type":"array","maxItems":12,"items":{"type":"object","properties":{` +
	`"paragraph":{"type":"integer"},"problem":{"type":"string","enum":["contradicted","overstated","missing_condition","contradicts_itself","breaks_rule"]},` +
	`"source":{"type":"string"},"quote":{"type":"string"},` +
	`"better":{"type":"object","properties":{"text":{"type":"string"},"sources":{"type":"array","items":{"type":"string"}},"quote":{"type":"string"}},"required":["text","sources","quote"]}` +
	`},"required":["paragraph","problem","source","quote","better"]}}},"required":["findings"]}`

type secondFinding struct {
	Paragraph int                `json:"paragraph"`
	Problem   string             `json:"problem"`
	Source    string             `json:"source"`
	Quote     string             `json:"quote"`
	Better    verifier.Paragraph `json:"better"`
}

// proven says whether the words it points at stand in the source it names. A reader
// that cannot show what is wrong changes nothing.
func (f secondFinding) proven(on laid) bool {
	text, known := on.given[strings.TrimSpace(f.Source)]
	return known && len(strings.Fields(f.Quote)) >= 4 && quote.In(text, f.Quote)
}

// Reread holds the whole answer against the same passages before anybody sees it.
// What it gives back stands in the same order: a paragraph, a repaired one, or nil
// where one was removed. A repair passes the same checks as any paragraph. opposed
// says that the blocks argue against each other on purpose.
func (w Writer) Reread(ctx context.Context, question string, passages []Source, all []Block, opposed bool) ([]*Block, Reading, error) {
	out := make([]*Block, len(all))
	for i := range all {
		out[i] = &all[i]
	}
	res := Reading{}
	if len(all) == 0 {
		return out, res, ctx.Err()
	}
	on := lay(passages)
	reply, err := Ask(ctx, w.Models, SecondJob, secondRules, on.sources, w.prompt(question)+"\n\nThe answer to check:\n"+numbered(all, passages, opposed), secondSchema)
	if ctx.Err() != nil {
		return nil, res, ctx.Err()
	}
	var said struct {
		Findings *[]secondFinding `json:"findings"`
	}
	if err != nil || json.Unmarshal([]byte(reply), &said) != nil || said.Findings == nil {
		return out, res, nil
	}
	res.Done, res.Checked = true, len(all)
	support := Support(w.Models, question, on.sources)
	seen := map[int]bool{}
	for _, f := range *said.Findings {
		i := f.Paragraph - 1
		mild := f.Problem == breaksRule || f.Problem == disagrees
		if i < 0 || i >= len(all) || seen[i] || opposed && f.Problem == disagrees || !mild && !f.proven(on) {
			continue
		}
		seen[i] = true
		better := f.Better
		slices.Sort(better.Sources)
		better.Sources = slices.Compact(better.Sources)
		better.Text = verifier.WithoutLabels(better.Text, on.given)
		if strings.TrimSpace(better.Text) != "" && strings.TrimSpace(better.Text) != all[i].Text {
			better.Named = on.named(w.asked(question), better.Sources...)
			why, err := verifier.Check(ctx, better, on.given, support)
			if err != nil {
				return nil, res, err
			}
			if why == verifier.OK {
				made := w.passed(question, item{Paragraph: better, Section: all[i].Section}, on)
				out[i] = &made
				res.Repaired++
				continue
			}
		}
		if !mild {
			out[i] = nil
			res.Removed++
			continue
		}
		kept := all[i]
		if kept.Warning == "" {
			kept.Warning = map[string]string{breaksRule: RuleBroken, disagrees: Disagrees}[f.Problem]
		}
		out[i] = &kept
	}
	return out, res, nil
}

func numbered(all []Block, passages []Source, opposed bool) string {
	var b strings.Builder
	if opposed {
		b.WriteString("These are points for the other side and our replies, so they argue against each other on purpose.\n")
	}
	for i, p := range all {
		var labels []string
		for _, s := range p.Sources {
			if at := slices.IndexFunc(passages, func(x Source) bool { return x.ID == s.ID }); at >= 0 {
				labels = append(labels, fmt.Sprintf("S%d", at+1))
			}
		}
		fmt.Fprintf(&b, "%d. %s [%s]\n", i+1, p.Text, strings.Join(labels, ", "))
	}
	return b.String()
}
