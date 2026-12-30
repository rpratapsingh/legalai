// Package answer turns a question into checked paragraphs: it searches, asks the
// guard, and hands what it found to the writer.
package answer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"golang.org/x/sync/errgroup"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
)

const defaultSources = 8

// The writing and checking is shared with the agents service.
type (
	Kind   = writer.Kind
	Source = writer.Source
	Block  = writer.Block
)

const (
	Law  = writer.Law
	File = writer.File
)

// Question is asked by one person about one matter. LookIn narrows it to
// "files" or "law"; anything else means both.
type Question struct {
	Text      string
	Confirmed bool
	LookIn    string
	Matter    string
	Who       authz.AccessScope
	Files     []string   // read only these files of the matter; empty for all
	Named     []Exchange // from the threads the lawyer named
	Length    string     // short, medium or long
}

type Engine struct {
	Law    cpb.CorpusServiceClient
	Files  spb.SearchServiceClient
	Models mpb.ModelGatewayServiceClient
	// Readings is core's: which lines of the matter's scans are not settled.
	Readings corepb.ActivityServiceClient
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
	Retried     bool     // the first reply failed its checks, so this is the second
	Read        []Source // the passages the model was given
	AskNext     []string
}

// Out receives progress in order. Paragraph is called only for checked text.
type Out struct {
	Status    func(string) error
	Paragraph func(Block) error
}

// Run answers one question. Confirmed means the person said it is for their
// matter; it settles an unclear request and never a refused one.
func (e *Engine) Run(ctx context.Context, asked Question, out Out) (Result, error) {
	question, confirmed := asked.Text, asked.Confirmed
	var decision guard.Decision
	var law, files, again []Source
	var lawWords, fileWords bool // only exact words could be searched
	var unsure []writer.Unsure
	var lawClose, fileClose float64 // how close the best passage is
	limit := int32(cmp.Or(e.Sources, defaultSources))
	if err := out.Status("searching"); err != nil {
		return Result{}, err
	}
	// Search does not wait for the guard, and nothing is shown until it passes.
	group, gctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		decision = guard.Check(gctx, func(c context.Context, r, u, s string) (string, error) {
			return writer.Ask(c, e.Models, "scope_check", r, nil, u, s)
		}, question)
		if decision == guard.Refused || decision == guard.Unclear && !confirmed {
			return errStopped
		}
		return gctx.Err()
	})
	if asked.LookIn != "files" {
		group.Go(func() error {
			r, err := e.Law.SearchLaw(gctx, &cpb.SearchLawRequest{Query: question, Limit: limit})
			if err != nil {
				return err
			}
			lawWords, lawClose = r.KeywordOnly, r.Closeness
			for _, p := range r.Passages {
				law = append(law, fromLaw(p))
			}
			return nil
		})
	}
	if asked.LookIn != "law" && e.Files != nil {
		group.Go(func() error {
			// A failure here stops the answer. Leaving the case files out without
			// saying so would mislead.
			r, err := e.Files.SearchMatter(authz.Pass(gctx, asked.Who), &spb.SearchMatterRequest{MatterId: asked.Matter, Query: question, Limit: limit, FileIds: asked.Files})
			if err != nil {
				return err
			}
			fileWords, fileClose = r.KeywordOnly, r.Closeness
			for _, p := range r.Passages {
				files = append(files, fromFile(p))
			}
			return nil
		})
	}
	if asked.LookIn != "law" && e.Readings != nil {
		group.Go(func() error {
			// This too stops the answer: a figure in doubt must not pass for a plain one.
			r, err := e.Readings.ListUnsureReadings(authz.Pass(gctx, asked.Who), &corepb.ListUnsureReadingsRequest{MatterId: asked.Matter})
			if err != nil {
				return err
			}
			for _, l := range r.Lines {
				unsure = append(unsure, writer.Unsure{FileID: l.FileId, Page: int(l.Page), ReadAs: l.ReadAs, Second: l.Second})
			}
			return nil
		})
	}
	if len(asked.Named) > 0 {
		group.Go(func() (err error) {
			again, err = e.reread(gctx, asked, max(int(limit)/2, 1))
			return err
		})
	}
	err := group.Wait()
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
	if len(asked.Files) > 0 {
		fileClose = 0 // the lawyer chose them, so they are not beside the point
	}
	known := func(s Source) bool { return slices.ContainsFunc(again, func(a Source) bool { return a.ID == s.ID }) }
	files, law = slices.DeleteFunc(files, known), slices.DeleteFunc(law, known)
	found := append(again, share(int(limit)-len(again), files, law, fileClose, lawClose)...)
	if len(found) == 0 {
		return res, nil
	}
	if err := out.Status(fmt.Sprintf("reading %d passages", len(found))); err != nil {
		return res, err
	}
	res.Read = found
	w, err := writer.Writer{Models: e.Models, Unsure: unsure, Length: asked.Length, Context: earlier(asked.Named)}.Compose(ctx, question, found, out.Paragraph)
	res.AskNext = w.AskNext
	res.Removed, res.Reasons, res.BadReply, res.Retried = w.Removed, w.Reasons, w.BadReply, w.Retried
	if w.Shown > 0 {
		res.Outcome = Answered
	}
	return res, err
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
