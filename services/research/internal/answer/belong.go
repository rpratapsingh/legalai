package answer

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"google.golang.org/grpc/status"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/related"
)

// patience is how long an answer waits to hear which files belong together.
const patience = 5 * time.Second

// relations says how the files of one matter belong together, under the person's own
// access. They only help to find more, so without them the answer goes on as it is.
func (e *Engine) relations(ctx context.Context, asked Question, matter string) (out []related.Relation) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	r, err := e.Relations.ListRelations(authz.Pass(ctx, asked.Who), &apb.ListRelationsRequest{MatterId: matter})
	if err != nil {
		slog.WarnContext(ctx, "the relations of a matter could not be read", "code", status.Code(err))
		return nil
	}
	for _, x := range r.Relations {
		out = append(out, related.Relation{From: x.FromFile, To: x.ToFile, Kind: x.Kind})
	}
	return out
}

// followed gives the relations that may lead to other files. When the lawyer chose
// files of the question's own matter, nothing else of it is read.
func (e *Engine) followed(asked Question, belong [][]related.Relation) (out []related.Relation) {
	for i, m := range asked.matters() {
		if m.ID != asked.Matter || len(asked.Files) == 0 {
			out = append(out, belong[i]...)
		}
	}
	return out
}

// beside searches inside related files with the same question, each in its own
// matter. Files clearly farther from the question than what was found are left out,
// unless they change one that was found.
func (e *Engine) beside(ctx context.Context, asked Question, belong [][]related.Relation, closeness []float64, files []string, most int, changes bool) ([]Source, error) {
	found := make([][]Source, len(belong))
	for i, m := range asked.matters() {
		only := slices.DeleteFunc(slices.Clone(files), func(f string) bool {
			return !slices.ContainsFunc(belong[i], func(r related.Relation) bool { return r.From == f || r.To == f })
		})
		if len(only) == 0 {
			continue
		}
		r, err := e.Files.SearchMatter(authz.Pass(ctx, asked.Who), &spb.SearchMatterRequest{MatterId: m.ID, Query: asked.Text, Limit: int32(most), FileIds: only})
		if err != nil {
			return nil, err
		}
		if !changes && r.Closeness > 0 && closeness[i]-r.Closeness > farther {
			continue
		}
		for _, p := range r.Passages {
			found[i] = append(found[i], asked.from(fromFile(p), m.ID))
		}
	}
	return inTurn(found), nil
}
