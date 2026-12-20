package library

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/citation"
)

const candidates, rankConstant = 50, 60

type hit struct {
	id, judgment string
	bench, year  int
	score        float64 // compares only with the same kind of query
}

// SearchLaw looks for the words and for the meaning at the same time, merges
// the two lists by rank, and reads the final text from Postgres.
func (l *Library) SearchLaw(ctx context.Context, models pb.ModelGatewayServiceClient, query string, limit int, method cpb.SearchLawRequest_Method) (found []*cpb.Passage, keywordOnly bool, closeness float64, err error) {
	also, err := l.otherCode(ctx, query)
	if err != nil {
		return nil, false, 0, err
	}
	var words, meaning []hit
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { words, err = l.find(gctx, keywordQuery(query, also)); return err })
	g.Go(func() error {
		c, cancel := context.WithTimeout(gctx, 8*time.Second)
		defer cancel()
		r, err := models.Embed(c, &pb.EmbedRequest{Job: "embedding", Texts: []string{query + also.meaning()}, Query: true})
		if err != nil || len(r.Vectors) != 1 {
			keywordOnly = true // say so, rather than fail the whole search
			return gctx.Err()
		}
		meaning, err = l.find(gctx, map[string]any{"knn": map[string]any{"vector": map[string]any{"vector": r.Vectors[0].Values, "k": candidates}}})
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, false, 0, err
	}
	if len(meaning) > 0 {
		closeness = meaning[0].score
	}
	switch method {
	case cpb.SearchLawRequest_METHOD_KEYWORD:
		meaning = nil
	case cpb.SearchLawRequest_METHOD_MEANING:
		words = nil
	}
	fallen, err := l.fallen(ctx, words, meaning)
	if err != nil {
		return nil, false, 0, err
	}
	ids := merge(limit, fallen, words, meaning)
	found, err = l.Passages(ctx, ids)
	return found, keywordOnly, closeness, err
}

func keywordQuery(q string, also counterparts) map[string]any {
	should := []any{
		map[string]any{"match": map[string]any{"body": map[string]any{"query": q}}},
		map[string]any{"match_phrase": map[string]any{"body": map[string]any{"query": q, "slop": 3, "boost": 2}}},
		map[string]any{"match": map[string]any{"title": map[string]any{"query": q, "operator": "and", "boost": 4}}},
	}
	// A section named with its code must not match section 103 of some other Act
	// as strongly. Most judgments still write the bare number, so that counts a little.
	s, coded := citation.Sections(q), []string{}
	for _, r := range citation.CodeSections(q) {
		s = slices.DeleteFunc(s, func(x string) bool { return x == r.Section })
		coded = append(coded, r.Section)
		should = append(should, inCode(r.Code, []string{r.Section}, namedSection))
	}
	if len(coded) > 0 {
		should = append(should, map[string]any{"constant_score": map[string]any{"filter": map[string]any{"terms": map[string]any{"sections": coded}}, "boost": 1}})
	}
	if len(s) > 0 {
		should = append(should, map[string]any{"constant_score": map[string]any{"filter": map[string]any{"terms": map[string]any{"sections": s}}, "boost": 6}})
	}
	should = append(should, also.clauses()...)
	var keys []string
	for _, c := range citation.Find(q) {
		keys = append(keys, c.Key)
	}
	if len(keys) > 0 {
		should = append(should,
			map[string]any{"constant_score": map[string]any{"filter": map[string]any{"terms": map[string]any{"citations": keys}}, "boost": 60}},
			map[string]any{"constant_score": map[string]any{"filter": map[string]any{"terms": map[string]any{"cites": keys}}, "boost": 30}})
	}
	return map[string]any{"bool": map[string]any{"should": should, "minimum_should_match": 1}}
}

func (l *Library) find(ctx context.Context, query map[string]any) ([]hit, error) {
	var r struct {
		Hits struct {
			Hits []struct {
				ID     string  `json:"_id"`
				Score  float64 `json:"_score"`
				Source struct {
					Judgment string `json:"judgment_id"`
					Bench    int    `json:"bench_size"`
					Decided  string `json:"decided"`
				} `json:"_source"`
			}
		}
	}
	if err := l.Search.Do(ctx, http.MethodPost, "/"+l.Index+"/_search", map[string]any{"size": candidates, "_source": []string{"judgment_id", "bench_size", "decided"}, "query": query}, &r); err != nil {
		return nil, err
	}
	out := make([]hit, len(r.Hits.Hits))
	for i, h := range r.Hits.Hits {
		year, _ := strconv.Atoi(h.Source.Decided[:min(len(h.Source.Decided), 4)])
		out[i] = hit{h.ID, h.Source.Judgment, h.Source.Bench, year, h.Score}
	}
	return out, nil
}

// Measured on two indexes with the 35 questions in evals/research.yaml, where
// every lift larger than these found fewer of the right cases. They separate
// close results and cannot rescue an unrelated one.
const (
	perJudgment = 2     // passages of one judgment in a result; more crowd out other cases
	benchLift   = 0.003 // for each judge above two, up to nine
	laterLift   = 0.05  // for the newest judgments, less for older ones
)

// merge adds 1/(60+rank) from each list. Larger and later benches get a small
// lift, and a judgment that has fallen gets only its share.
func merge(limit int, fallen map[string]float64, lists ...[]hit) []string {
	score, of, order := map[string]float64{}, map[string]string{}, []string{}
	for _, list := range lists {
		for rank, h := range list {
			if _, seen := score[h.id]; !seen {
				order = append(order, h.id)
				of[h.id] = h.judgment
			}
			worth := 1 + benchLift*float64(min(max(h.bench-2, 0), 7)) + laterLift*float64(min(max(h.year-1950, 0), 75))/75
			if share, ok := fallen[h.judgment]; ok {
				worth *= share
			}
			score[h.id] += worth / float64(rankConstant+rank+1)
		}
	}
	slices.SortFunc(order, func(a, b string) int { return cmp.Or(cmp.Compare(score[b], score[a]), strings.Compare(a, b)) })
	shown := map[string]int{}
	order = slices.DeleteFunc(order, func(id string) bool {
		shown[of[id]]++
		return of[id] != "" && shown[of[id]] > perJudgment
	})
	return order[:min(limit, len(order))]
}

// fallen gives the share that is left to judgments a lawyer confirmed as
// overruled or weakened. They stay in the results with their mark, because a
// lawyer may be looking for exactly that. A finding nobody reviewed moves nothing.
func (l *Library) fallen(ctx context.Context, lists ...[]hit) (map[string]float64, error) {
	var ids []string
	for _, list := range lists {
		for _, h := range list {
			if h.judgment != "" && !slices.Contains(ids, h.judgment) {
				ids = append(ids, h.judgment)
			}
		}
	}
	rows, err := l.DB.Query(ctx, `SELECT cited_id::text, min(CASE WHEN kind IN ('overruled','superseded','per_incuriam') THEN 0.8 ELSE 0.92 END)::float8
		FROM corpus.treatments WHERE cited_id = ANY($1::uuid[]) AND review='confirmed' AND kind = ANY($2) GROUP BY 1`, ids, negative)
	if err != nil {
		return nil, err
	}
	out, judgment, share := map[string]float64{}, "", 0.0
	_, err = pgx.ForEachRow(rows, []any{&judgment, &share}, func() error { out[judgment] = share; return nil })
	return out, err
}

// Passages reads passages from Postgres, the only text we ever quote. Older
// versions are included, because earlier answers may cite them.
func (l *Library) Passages(ctx context.Context, ids []string) ([]*cpb.Passage, error) {
	keys := make([]uuid.UUID, 0, len(ids))
	for _, s := range ids {
		if k, err := uuid.Parse(s); err == nil {
			keys = append(keys, k)
		}
	}
	rows, err := l.DB.Query(ctx, `SELECT p.id::text, j.id::text, j.title, ARRAY(SELECT key FROM corpus.judgment_citations c WHERE c.judgment_id=j.id ORDER BY key),
		to_char(j.decided,'YYYY-MM-DD'), j.bench_size, p.paragraph, p.page_from, p.page_to, p.body, j.source_id
		FROM unnest($1::uuid[]) WITH ORDINALITY want(id,n) JOIN corpus.passages p ON p.id=want.id JOIN corpus.judgments j ON j.id=p.judgment_id ORDER BY want.n`, keys)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*cpb.Passage, error) {
		p := &cpb.Passage{}
		err := row.Scan(&p.Id, &p.JudgmentId, &p.Title, &p.Citations, &p.Decided, &p.BenchSize, &p.Paragraph, &p.PageFrom, &p.PageTo, &p.Text, &p.SourceId)
		return p, err
	})
}

// around returns the passage and its neighbours. The passage itself is always
// the exact version that was cited, even when the text has since been improved.
func (l *Library) around(ctx context.Context, id uuid.UUID) ([]string, error) {
	rows, err := l.DB.Query(ctx, `SELECT n.id::text FROM corpus.passages p JOIN corpus.passages n ON n.judgment_id=p.judgment_id
		WHERE p.id=$1 AND (n.id=p.id OR n.current AND abs(n.ordinal-p.ordinal)=1) ORDER BY n.ordinal`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
