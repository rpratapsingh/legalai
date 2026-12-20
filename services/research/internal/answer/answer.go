// Package answer turns a question into checked paragraphs. Each paragraph is
// verified while the model is still writing the next one.
package answer

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/research/internal/guard"
	"legalai.local/legalai/services/research/internal/verifier"
)

const defaultSources, maxParagraphs = 8, 12

type Kind string

const (
	Law  Kind = "law"  // a judgment, the same for everyone
	File Kind = "file" // a document in this project
)

// Source is a passage an answer may rest on.
type Source struct {
	Kind            Kind
	ID, Title, Text string
	Citations       []string
	Decided         string
	Paragraph, Page int
	SourceID        string // the judgment's name in the open dataset, for evaluations
}

// Question is asked by one person about one project. LookIn narrows it to
// "files" or "law"; anything else means both.
type Question struct {
	Text      string
	Confirmed bool
	LookIn    string
	Project   string
	Who       authz.AccessScope
}

type Engine struct {
	Law    cpb.CorpusServiceClient
	Files  spb.SearchServiceClient
	Models mpb.ModelGatewayServiceClient
	// Sources is how many passages the model reads; 0 means 8. Small models do
	// better with fewer.
	Sources int
}

type Outcome string

const (
	Answered     Outcome = "answered"
	NothingFound Outcome = "nothing_found" // no source, or no paragraph survived
	Refused      Outcome = "refused"
	NeedsConfirm Outcome = "needs_confirmation"
)

type Result struct {
	Outcome     Outcome
	Removed     int
	Reasons     map[verifier.Reason]int // why paragraphs were removed; never their text
	BadReply    bool                    // the model did not keep to the agreed shape
	KeywordOnly bool
	Retried     bool // the first reply failed its checks, so this is the second
}

// Out receives progress in order. Paragraph is called only for checked text.
type Out struct {
	Status    func(string) error
	Paragraph func(text string, sources []Source) error
}

const rules = `You help lawyers in India research the law and work on their case files.
Each source says whether it is a judgment or a document from the case. Judgments show what the law is. Case documents show only what that document says, so never present their claims as proven facts or as law.
Answer only from the sources. Each source has a label such as S1.
Write short paragraphs. For each one give the labels it relies on, and an exact quote of 6 to 30 words copied from one of them.
Never write a case name, a citation or a section number that is not in the sources. Never write labels inside the text.
If the sources do not answer the question, return an empty list.`

const schema = `{"type":"object","properties":{"paragraphs":{"type":"array","maxItems":12,"items":{"type":"object","properties":{"text":{"type":"string"},"sources":{"type":"array","items":{"type":"string"}},"quote":{"type":"string"}},"required":["text","sources","quote"]}}},"required":["paragraphs"]}`

// Run answers one question. Confirmed means the person said it is for their
// matter; it settles an unclear request and never a refused one.
func (e *Engine) Run(ctx context.Context, q Question, out Out) (Result, error) {
	question, confirmed := q.Text, q.Confirmed
	var decision guard.Decision
	var law, files []Source
	var lawWords, fileWords bool    // only exact words could be searched
	var lawClose, fileClose float64 // how close the best passage is
	limit := int32(cmp.Or(e.Sources, defaultSources))
	if err := out.Status("searching"); err != nil {
		return Result{}, err
	}
	// Search does not wait for the guard, and nothing is shown until it passes.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		decision = guard.Check(gctx, func(c context.Context, r, u, s string) (string, error) { return e.ask(c, "scope_check", r, nil, u, s) }, question)
		if decision == guard.Refused || decision == guard.Unclear && !confirmed {
			return errStopped
		}
		return gctx.Err()
	})
	if q.LookIn != "files" {
		g.Go(func() error {
			r, err := e.Law.SearchLaw(gctx, &cpb.SearchLawRequest{Query: question, Limit: limit})
			if err != nil {
				return err
			}
			lawWords, lawClose = r.KeywordOnly, r.Closeness
			for _, p := range r.Passages {
				law = append(law, Source{Kind: Law, ID: p.Id, Title: p.Title, Text: p.Text, Citations: p.Citations, Decided: p.Decided, Paragraph: int(p.Paragraph), Page: int(p.PageFrom), SourceID: p.SourceId})
			}
			return nil
		})
	}
	if q.LookIn != "law" && e.Files != nil {
		g.Go(func() error {
			// A failure here stops the answer. Leaving the case files out without
			// saying so would mislead.
			r, err := e.Files.SearchProject(authz.Pass(gctx, q.Who), &spb.SearchProjectRequest{ProjectId: q.Project, Query: question, Limit: limit})
			if err != nil {
				return err
			}
			fileWords, fileClose = r.KeywordOnly, r.Closeness
			for _, p := range r.Passages {
				files = append(files, Source{Kind: File, ID: p.Id, Title: p.DocumentName, Text: p.Text, Page: int(p.Page)})
			}
			return nil
		})
	}
	err := g.Wait()
	switch {
	case ctx.Err() != nil:
		return Result{}, ctx.Err()
	case decision == guard.Refused:
		return Result{Outcome: Refused}, nil
	// A search that fails also stops the guard, which then answers "unclear".
	// That is a failure, not a reason to question the person.
	case err != nil && !errors.Is(err, errStopped):
		return Result{}, err
	case decision == guard.Unclear && !confirmed:
		return Result{Outcome: NeedsConfirm}, nil
	case err != nil:
		return Result{}, err
	}
	res := Result{Outcome: NothingFound, KeywordOnly: lawWords || fileWords, Reasons: map[verifier.Reason]int{}}
	found := share(int(limit), files, law, fileClose, lawClose)
	if len(found) == 0 {
		return res, nil
	}
	if err := out.Status(fmt.Sprintf("reading %d passages", len(found))); err != nil {
		return res, err
	}
	first, err := e.write(ctx, question, found, res, out, "")
	// One more try, only when nothing was shown and the fault was in the form.
	// Asking again after "not supported" would push the model to insist.
	if err != nil || first.Outcome == Answered || !badForm(first.Reasons) {
		return first, err
	}
	res.Retried, res.Reasons = true, map[verifier.Reason]int{}
	return e.write(ctx, question, found, res, out, again)
}

const again = "\n\nAn earlier reply could not be used, because its quote was not copied exactly or its labels were wrong. Copy a shorter quote, word for word and without leaving anything out, from the source you rely on."

func badForm(why map[verifier.Reason]int) bool {
	return why[verifier.QuoteMissing]+why[verifier.UnknownSource]+why[verifier.NoSource]+why[verifier.WroteCitation] > 0
}

// farther is how much less close one side must be before it counts as beside
// the point. Measured with the local embedding model: files unrelated to a legal
// question were 0.05 to 0.26 behind, files that held the answer at most 0.10.
// Measure it again when the embedding model changes.
const farther = 0.11

// share gives case files and law about half the places each. A side that is
// clearly beside the point gets a quarter and comes last, but is never left out,
// because closeness is only a hint. Places one side does not need go to the other.
func share(limit int, files, law []Source, fileClose, lawClose float64) []Source {
	half, quarter := (limit+1)/2, max(limit/4, 1)
	measured := fileClose > 0 && lawClose > 0
	want := half
	lawFirst := measured && lawClose-fileClose > farther
	if lawFirst {
		want = quarter
	} else if measured && fileClose-lawClose > farther {
		want = limit - quarter
	}
	f := min(len(files), max(want, limit-len(law)))
	l := min(len(law), limit-f)
	if lawFirst {
		return append(slices.Clone(law[:l]), files[:f]...)
	}
	return append(slices.Clone(files[:f]), law[:l]...)
}

var errStopped = errors.New("answer: stopped by the guard")

func (e *Engine) write(ctx context.Context, question string, passages []Source, res Result, out Out, more string) (Result, error) {
	given, byLabel := map[string]string{}, map[string]Source{}
	var sources []*mpb.Source
	for i, p := range passages {
		label := fmt.Sprintf("S%d", i+1)
		given[label], byLabel[label] = p.Text, p
		what := map[Kind]string{Law: "Judgment of the Supreme Court", File: "Document from the case"}[p.Kind]
		sources = append(sources, &mpb.Source{Id: label, Text: "(" + what + ")\n" + p.Text})
	}
	support := func(c context.Context, claim string, used map[string]string) (verifier.Verdict, error) {
		var s []*mpb.Source
		for _, src := range sources {
			if _, ok := used[src.Id]; ok {
				s = append(s, src)
			}
		}
		reply, err := e.ask(c, "claim_support", verifier.SupportRules, s, "Question:\n"+question+"\n\nClaim:\n"+claim, verifier.SupportSchema)
		if err != nil {
			return verifier.Verdict{}, err
		}
		return verifier.ParseVerdict(reply)
	}

	g, gctx := errgroup.WithContext(ctx)
	pr, pw := io.Pipe()
	written := make(chan verifier.Paragraph, maxParagraphs)
	badReply := false   // written by step 2, read after every step has ended
	g.Go(func() error { // 1. the model writes
		err := e.stream(gctx, &mpb.GenerateRequest{Job: "research_answer", Rules: rules, Sources: sources, JsonSchema: schema,
			Turns: []*mpb.Turn{{Role: mpb.Turn_ROLE_USER, Text: "Question:\n" + question + more}}}, pw)
		pw.CloseWithError(err)
		return err
	})
	g.Go(func() error { // 2. paragraphs are picked up as soon as each is complete
		defer close(written)
		err := paragraphs(pr, func(p verifier.Paragraph) error {
			select {
			case written <- p:
				return nil
			case <-gctx.Done():
				return gctx.Err()
			}
		})
		// A reply cut short still gave complete paragraphs. Keep those.
		_, _ = io.Copy(io.Discard, pr)
		if gctx.Err() != nil {
			return gctx.Err()
		}
		if errors.Is(err, errUnreadable) {
			badReply = true
			return nil
		}
		return err
	})
	g.Go(func() error { // 3. each is checked, then shown
		for p := range written {
			slices.Sort(p.Sources)
			p.Sources = slices.Compact(p.Sources)
			p.Text = withoutLabels(p.Text, given) // before the check, so what is checked is what is shown
			why, err := verifier.Check(gctx, p, given, support)
			if err != nil {
				return err
			}
			if why != verifier.OK {
				res.Removed++
				res.Reasons[why]++
				continue
			}
			var used []Source
			for _, s := range p.Sources {
				used = append(used, byLabel[s])
			}
			if err := out.Paragraph(strings.TrimSpace(p.Text), used); err != nil {
				return err
			}
			res.Outcome = Answered
		}
		return nil
	})
	err := g.Wait()
	pr.Close()
	res.BadReply = badReply
	return res, err
}

var errUnreadable = errors.New("answer: the model's reply was not in the agreed shape")

// paragraphs reads {"paragraphs":[...]} and hands over each item when it ends.
func paragraphs(r io.Reader, each func(verifier.Paragraph) error) error {
	d := json.NewDecoder(r)
	for _, want := range []json.Token{json.Delim('{'), "paragraphs", json.Delim('[')} {
		if tok, err := d.Token(); err != nil || tok != want {
			return errUnreadable
		}
	}
	for n := 0; d.More(); n++ {
		var p verifier.Paragraph
		if n >= maxParagraphs || d.Decode(&p) != nil {
			return errUnreadable
		}
		if err := each(p); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) stream(ctx context.Context, in *mpb.GenerateRequest, w io.Writer) error {
	s, err := e.Models.Generate(ctx, in)
	if err != nil {
		return err
	}
	for {
		m, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, m.GetDelta()); err != nil {
			return err
		}
	}
}

func (e *Engine) ask(ctx context.Context, job, rules string, sources []*mpb.Source, user, schema string) (string, error) {
	var b strings.Builder
	err := e.stream(ctx, &mpb.GenerateRequest{Job: job, Rules: rules, Sources: sources, JsonSchema: schema, Turns: []*mpb.Turn{{Role: mpb.Turn_ROLE_USER, Text: user}}}, &b)
	return b.String(), err
}
