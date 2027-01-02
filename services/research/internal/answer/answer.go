// Package answer turns a question into checked paragraphs: it searches, asks the
// guard, and hands what it found to the writer.
package answer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/status"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/related"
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

// Question is asked by one person about one matter, or about the law alone, with
// Matter empty. LookIn narrows it to "files" or "law"; anything else means both.
type Question struct {
	Text      string
	Confirmed bool
	LookIn    string
	Matter    string
	Name      string // the matter's name, when a second one is read
	Second    Second // another matter to read as well
	Who       authz.AccessScope
	Files     []string     // read only these files of the matter; empty for all
	Named     []Exchange   // from the threads the lawyer named
	Length    string       // short, medium or long
	Thread    string       // the thread it is asked in
	SoFar     []Exchange   // the latest turns of that thread, with the main point of each
	Skill     writer.Skill // the saved instruction it runs, if any
	Deeper    bool         // search again, also when the case facts could answer it
}

// Second is the other matter a question reads. An empty ID means there is none.
type Second struct{ ID, Name string }

// matters lists what to search, the question's own matter first. With two, each source
// says which one it comes from.
func (q Question) matters() []Second {
	if q.Second.ID == "" {
		return []Second{{ID: q.Matter}}
	}
	return []Second{{q.Matter, q.Name}, q.Second}
}

// from marks a source with its matter when two are read.
func (q Question) from(s Source, matter string) Source {
	for _, m := range q.matters() {
		if q.Second.ID != "" && m.ID == matter {
			s.Matter, s.MatterName = m.ID, m.Name
		}
	}
	return s
}

type Engine struct {
	Law    cpb.CorpusServiceClient
	Files  spb.SearchServiceClient
	Models mpb.ModelGatewayServiceClient
	// Readings is core's: which lines of the matter's scans are not settled.
	Readings corepb.ActivityServiceClient
	// Facts is agents': the case facts the lawyers saved. Preferences is core's: how
	// this person likes answers written. Either may be missing in a test.
	Facts apb.FactServiceClient
	// Relations is agents' too: which files belong together. Without it an answer is
	// written from what the search found.
	Relations   apb.RelationServiceClient
	Preferences corepb.PreferenceServiceClient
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
	Facts       []string // the case facts it took into account
	FromFacts   bool     // written from the passages behind them alone
}

// Out receives progress in order. Paragraph is called only for checked text.
type Out struct {
	Status    func(string) error
	Paragraph func(Block) error
}

// Run answers one question. Confirmed means the person said it is for their
// matter; it settles an unclear request and never a refused one.
func (e *Engine) Run(ctx context.Context, asked Question, out Out) (Result, error) {
	typed, confirmed := asked.Text, asked.Confirmed
	question := asked.Skill.Question(typed)
	asked.Text = asked.Skill.Wants(typed)
	var decision guard.Decision
	matters := asked.matters()
	var law, again []Source
	files := make([][]Source, len(matters))
	closeness, wordsOnly := make([]float64, len(matters)), make([]bool, len(matters))
	var lawWords bool // only exact words could be searched
	unsure := make([][]writer.Unsure, len(matters))
	var known settled
	var liked string
	var lawClose float64 // how close the best passage is
	limit := int32(cmp.Or(e.Sources, defaultSources))
	if err := out.Status("searching"); err != nil {
		return Result{}, err
	}
	// Search does not wait for the guard, and nothing is shown until it passes.
	group, gctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		decision = guard.CheckWith(gctx, func(c context.Context, r, u, s string) (string, error) {
			return writer.Ask(c, e.Models, "scope_check", r, nil, u, s)
		}, typed, asked.Skill.Text)
		if decision == guard.Refused || decision == guard.Unclear && !confirmed {
			return errStopped
		}
		return gctx.Err()
	})
	if asked.LookIn != "files" {
		group.Go(func() error {
			r, err := e.Law.SearchLaw(gctx, &cpb.SearchLawRequest{Query: asked.Text, Limit: limit})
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
	for i, m := range matters {
		if asked.LookIn != "law" && e.Files != nil {
			var only []string
			if m.ID == asked.Matter {
				only = asked.Files // the lawyer chooses files of the question's own matter
			}
			group.Go(func() error {
				// A failure here stops the answer. Leaving the case files out without
				// saying so would mislead.
				r, err := e.Files.SearchMatter(authz.Pass(gctx, asked.Who), &spb.SearchMatterRequest{MatterId: m.ID, Query: asked.Text, Limit: limit, FileIds: only})
				if err != nil {
					return err
				}
				wordsOnly[i], closeness[i] = r.KeywordOnly, r.Closeness
				for _, p := range r.Passages {
					files[i] = append(files[i], asked.from(fromFile(p), m.ID))
				}
				return nil
			})
		}
		if asked.LookIn != "law" && e.Readings != nil {
			group.Go(func() error {
				// This too stops the answer: a figure in doubt must not pass for a plain one.
				r, err := e.Readings.ListUnsureReadings(authz.Pass(gctx, asked.Who), &corepb.ListUnsureReadingsRequest{MatterId: m.ID})
				if err != nil {
					return err
				}
				for _, l := range r.Lines {
					unsure[i] = append(unsure[i], writer.Unsure{FileID: l.FileId, Page: int(l.Page), ReadAs: l.ReadAs, Second: l.Second})
				}
				return nil
			})
		}
	}
	belong := make([][]related.Relation, len(matters))
	for i, m := range matters {
		if asked.LookIn != "law" && e.Files != nil && e.Relations != nil && m.ID != "" {
			group.Go(func() error {
				belong[i] = e.relations(gctx, asked, m.ID)
				return nil
			})
		}
	}
	if e.Facts != nil && asked.Matter != "" { // without a matter there are none
		group.Go(func() (err error) {
			known, err = e.facts(gctx, asked, int(limit))
			return err
		})
	}
	if e.Preferences != nil {
		group.Go(func() (err error) {
			liked, err = e.liked(gctx, asked)
			return err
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
	res := Result{Outcome: NothingFound, KeywordOnly: lawWords || slices.Contains(wordsOnly, true), Reasons: map[verifier.Reason]int{}, Facts: known.ids}
	w := writer.Writer{Models: e.Models, Unsure: slices.Concat(unsure...), Length: asked.Length, Context: strings.TrimSpace(known.told + liked + asked.Skill.Told() + before(asked.SoFar) + earlier(asked.Named))}
	compose := func(found []Source) error {
		if err := out.Status(fmt.Sprintf("reading %d passages", len(found))); err != nil {
			return err
		}
		res.Read = found
		w := w
		all := slices.Concat(belong...)
		w.Note = related.Told(all, found)
		done, err := w.Compose(ctx, question, found, func(b Block) error {
			if b.Warning == "" && related.Outdated(all, b.Text, b.Sources, found) {
				b.Warning = related.Changed
			}
			return out.Paragraph(b)
		})
		res.AskNext, res.BadReply, res.Retried = done.AskNext, done.BadReply, done.Retried
		res.Removed += done.Removed
		for why, n := range done.Reasons {
			res.Reasons[why] += n
		}
		if done.Shown > 0 {
			res.Outcome = Answered
		}
		return err
	}
	// The facts are settled, so what they cover is not looked for again. When their
	// passages do not answer the question after all, everything found is read.
	// With two matters both are always searched: the facts of one say nothing of the other.
	if known.covers && !asked.Deeper && len(asked.Named) == 0 && len(matters) == 1 {
		if err := compose(known.sources); err != nil || res.Outcome == Answered {
			res.FromFacts, res.KeywordOnly = res.Outcome == Answered, false
			return res, err
		}
	}
	for _, s := range known.sources[:min(len(known.sources), max(int(limit)/2, 1))] {
		// A quarter of the places always stays for what the search finds.
		if !slices.ContainsFunc(again, func(a Source) bool { return a.ID == s.ID }) && len(again) < 3*int(limit)/4 {
			again = append(again, s)
		}
	}
	fileClose := slices.Max(closeness)
	if len(asked.Files) > 0 {
		fileClose = 0 // the lawyer chose them, so they are not beside the point
	}
	had := func(s Source) bool { return slices.ContainsFunc(again, func(a Source) bool { return a.ID == s.ID }) }
	for i := range files {
		files[i] = slices.DeleteFunc(files[i], had)
	}
	law = slices.DeleteFunc(law, had)
	found := append(again, share(int(limit)-len(again), inTurn(files), law, fileClose, lawClose)...)
	if len(found) == 0 {
		return res, nil
	}
	found, err = related.With(e.followed(asked, belong), found, int(limit), func(files []string, most int, changes bool) ([]Source, error) {
		return e.beside(ctx, asked, belong, closeness, files, most, changes)
	})
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if err != nil { // what the search found stands
		slog.WarnContext(ctx, "the related files could not be searched", "code", status.Code(err))
	}
	return res, compose(found)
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

// inTurn takes the best of each matter in turn, so that neither crowds out the other.
func inTurn(all [][]Source) (out []Source) {
	for i := 0; ; i++ {
		before := len(out)
		for _, one := range all {
			if i < len(one) {
				out = append(out, one[i])
			}
		}
		if len(out) == before {
			return out
		}
	}
}

var errStopped = errors.New("answer: stopped by the guard")
