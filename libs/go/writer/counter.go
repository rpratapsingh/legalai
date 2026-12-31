package writer

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"legalai.local/legalai/libs/go/verifier"
)

// How strong a point of the other side is.
const (
	Strong = "strong"
	Fair   = "fair"
	Weak   = "weak"
)

const maxPoints = 6

// Sides says who argues against whom, as the matter's people wrote it. Any may be empty.
type Sides struct{ Client, Ours, Other string }

func (s Sides) Told() string {
	line := "We act for " + cmp.Or(s.Client, "our client")
	if s.Ours != "" {
		line += " (" + s.Ours + ")"
	}
	return line + ". The other side is " + cmp.Or(s.Other, "whoever opposes our client") + "."
}

// Point is one thing the other side could argue. Reply is nil when no reply of ours
// held up against a source, which a lawyer should know.
type Point struct {
	Claim    Block
	Strength string
	Reply    *Block
}

const counterRules = `You prepare a lawyer in India for the other side's case. You think as the best lawyer of the other side would, and then answer them.
Each source says whether it is a judgment, a section of an Act or a document from the case. Case documents show only what that document says, so never present their claims as proven facts or as law.
Use only the sources. Each has a label such as S1.
Give up to six points, the strongest first. In "text" say in one to three sentences what the other side could argue and what it rests on. Give the labels it relies on, and an exact quote of 6 to 30 words copied from one of them.
In "strength" say how strong the point is: "strong", "fair" or "weak".
In "reply" give our best answer to that point, with its own labels and its own exact quote. Leave its text empty when the sources give no answer.
Never write a case name, a citation or a section number that is not in the sources. Never write labels inside the text.
If the sources give the other side nothing to argue, return an empty list.`

const counterSchema = `{"type":"object","properties":{"points":{"type":"array","maxItems":6,"items":{"type":"object","properties":{"text":{"type":"string"},"sources":{"type":"array","items":{"type":"string"}},"quote":{"type":"string"},"strength":{"type":"string","enum":["strong","fair","weak"]},` +
	`"reply":{"type":"object","properties":{"text":{"type":"string"},"sources":{"type":"array","items":{"type":"string"}},"quote":{"type":"string"}},"required":["text","sources","quote"]}},"required":["text","sources","quote","strength","reply"]}}},"required":["points"]}`

// Against writes what the other side could argue about something, and our reply to
// each point. Every point and every reply passes the checks of a paragraph on its own.
func (w Writer) Against(ctx context.Context, asked string, sides Sides, passages []Source) ([]Point, Result, error) {
	points, res, err := w.against(ctx, asked, sides, passages, "")
	if err != nil || len(points) > 0 || !res.BadReply && !badForm(res.Reasons) {
		return points, res, err
	}
	points, res, err = w.against(ctx, asked, sides, passages, whatFailed(res.Reasons))
	res.Retried = true
	return points, res, err
}

func (w Writer) against(ctx context.Context, asked string, sides Sides, passages []Source, more string) ([]Point, Result, error) {
	res := Result{Reasons: map[verifier.Reason]int{}}
	on := lay(passages)
	reply, err := Ask(ctx, w.Models, cmp.Or(w.Job, "research_answer"), counterRules, on.sources, sides.Told()+"\n\n"+w.prompt(asked)+more, counterSchema)
	if err != nil {
		return nil, res, err
	}
	var said struct {
		Points []struct {
			verifier.Paragraph
			Strength string             `json:"strength"`
			Reply    verifier.Paragraph `json:"reply"`
		} `json:"points"`
	}
	if json.Unmarshal([]byte(reply), &said) != nil {
		res.BadReply = true
		return nil, res, nil
	}
	check := func(p verifier.Paragraph, about string) (*Block, error) {
		slices.Sort(p.Sources)
		p.Sources = slices.Compact(p.Sources)
		p.Text = verifier.WithoutLabels(p.Text, on.given)
		p.Named = on.named(w.asked(asked), p.Sources...)
		why, err := verifier.Check(ctx, p, on.given, Support(w.Models, about, on.sources))
		if err != nil {
			return nil, err
		}
		if why != verifier.OK {
			res.Removed++
			res.Reasons[why]++
			return nil, nil
		}
		made := w.passed(asked, item{Paragraph: p}, on)
		return &made, nil
	}
	var out []Point
	for _, p := range said.Points[:min(len(said.Points), maxPoints)] {
		claim, err := check(p.Paragraph, "What could the other side argue about this?\n"+asked)
		if err != nil {
			return nil, res, err
		}
		if claim == nil {
			continue
		}
		made := Point{Claim: *claim, Strength: strength(p.Strength, *claim)}
		if strings.TrimSpace(p.Reply.Text) != "" {
			if made.Reply, err = check(p.Reply, "How can we answer this argument of the other side?\n"+claim.Text); err != nil {
				return nil, res, err
			}
		}
		out = append(out, made)
	}
	res.Shown = len(out)
	return out, res, nil
}

// Again looks at a point once more after the second reader changed what it claims.
func (p Point) Again() Point {
	p.Strength = strength(p.Strength, p.Claim)
	if p.Reply != nil {
		reply := *p.Reply
		reply.Warning = strings.TrimSpace(reply.Warning + " " + Reworded)
		p.Reply = &reply
	}
	return p
}

// Reworded warns that a reply was written to other words than those shown.
const Reworded = "The second reader changed the point above after this reply was written. Read both."

// strength keeps what the model thinks, except that a point is strong only when it
// quotes its source word for word and rests on more than one passage.
func strength(said string, claim Block) string {
	switch {
	case said == Weak:
		return Weak
	case said == Strong && claim.Quoted && len(claim.Sources) > 1:
		return Strong
	}
	return Fair
}
