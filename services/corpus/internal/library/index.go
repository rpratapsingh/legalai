package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/osearch"
)

const (
	embedBatch = 32  // texts for one model call
	fillBatch  = 256 // passages written to the index together
)

// ErrRunning means another copy is filling this index. Two would do the same
// work twice.
var ErrRunning = errors.New("library: this index is already being filled")

// EnsureIndex creates the law index if it is missing.
//
// The index holds what is needed to find a passage, and Postgres holds the text.
// So neither the text nor the vector is stored in it a second time, and searches
// use vectors of one byte a number. A passage takes about 6 KB; it was 18.
//
// Two copies are easy to miss. Leaving fields out of _source makes OpenSearch keep
// the whole document for recovery instead, and a vector also gets doc values. We
// need neither: a lost index is filled again from Postgres, and nothing sorts by or
// scripts over a vector.
func (l *Library) EnsureIndex(ctx context.Context) error {
	if l.Index == "" {
		return errors.New("library: LAW_INDEX is not set")
	}
	err := l.Search.Do(ctx, http.MethodHead, "/"+l.Index, nil, nil)
	var e osearch.Error
	if err == nil || !errors.As(err, &e) || e.Status != http.StatusNotFound {
		return err
	}
	keyword, text, number := map[string]any{"type": "keyword"}, map[string]any{"type": "text", "analyzer": "english"}, map[string]any{"type": "integer"}
	return l.Search.Do(ctx, http.MethodPut, "/"+l.Index, map[string]any{
		"settings": map[string]any{"index": map[string]any{"knn": true, "number_of_shards": 1, "number_of_replicas": 0}},
		"mappings": map[string]any{"dynamic": "strict", "_source": map[string]any{"excludes": []string{"vector", "body"}, "recovery_source_enabled": false}, "properties": map[string]any{
			"judgment_id": keyword, "title": text, "citations": keyword, "cites": keyword, "sections": keyword, "body": text,
			"court": keyword, "bench_size": number, "decided": map[string]any{"type": "date"}, "paragraph": number, "page": number, "embedding_model": keyword,
			"vector": map[string]any{"type": "knn_vector", "dimension": VectorSize, "doc_values": false, "method": map[string]any{"name": "hnsw", "engine": "lucene", "space_type": "cosinesimil",
				"parameters": map[string]any{"encoder": map[string]any{"name": "sq"}}}},
		}},
	}, nil)
}

// Progress says how far a run is. Judgments counts those this run will do.
type Progress struct{ Done, Judgments, Passages int }

// Fill puts judgments into the index, the ones other judgments cite most first.
// Most limits it to that many from the top; 0 means all. Those already there are
// left out, so a run can stop at any moment and go on later.
func (l *Library) Fill(ctx context.Context, models pb.ModelGatewayServiceClient, most int, progress func(Progress)) error {
	// The lock belongs to this connection, so it is freed even if the job is killed.
	c, err := l.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer c.Release()
	var mine bool
	if err := c.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, "fill "+l.Index).Scan(&mine); err != nil {
		return err
	}
	if !mine {
		return ErrRunning
	}
	defer func() {
		_, _ = c.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext($1))`, "fill "+l.Index)
	}()
	if err := l.EnsureIndex(ctx); err != nil {
		return err
	}
	todo, err := l.wanted(ctx, most)
	if err != nil {
		return err
	}
	p := Progress{Judgments: len(todo)}
	for len(todo) > 0 {
		n, size := 0, 0
		for n < len(todo) && (n == 0 || size+todo[n].passages <= fillBatch) {
			size += todo[n].passages
			n++
		}
		written, err := l.put(ctx, models, todo[:n])
		if err != nil {
			return err
		}
		todo = todo[n:]
		p.Done, p.Passages = p.Done+n, p.Passages+written
		progress(p)
	}
	return l.Search.Do(ctx, http.MethodPost, "/"+l.Index+"/_refresh", nil, nil)
}

type wanted struct {
	id       uuid.UUID
	passages int
}

// wanted lists the judgments to add, in order. A judgment counts once for each
// other judgment that cites it, by any of the numbers we know it under.
func (l *Library) wanted(ctx context.Context, most int) ([]wanted, error) {
	rows, err := l.DB.Query(ctx, `WITH names AS (SELECT key, judgment_id FROM corpus.judgment_citations UNION SELECT key, judgment_id FROM corpus.citation_aliases),
		cited AS (SELECT n.judgment_id, count(DISTINCT p.judgment_id) AS times FROM corpus.references r JOIN names n ON n.key=r.cited_key JOIN corpus.passages p ON p.id=r.passage_id AND p.current
			WHERE p.judgment_id<>n.judgment_id GROUP BY 1),
		sized AS (SELECT judgment_id, count(*) AS passages FROM corpus.passages WHERE current GROUP BY 1),
		top AS (SELECT j.id, s.passages, row_number() OVER (ORDER BY coalesce(c.times,0) DESC, j.decided DESC, j.id) AS place
			FROM corpus.judgments j JOIN sized s ON s.judgment_id=j.id LEFT JOIN cited c ON c.judgment_id=j.id WHERE j.held_back='')
		SELECT t.id, t.passages FROM top t WHERE ($2=0 OR t.place<=$2) AND NOT EXISTS (SELECT 1 FROM corpus.indexed i WHERE i.index_name=$1 AND i.judgment_id=t.id) ORDER BY t.place`, l.Index, most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (w wanted, err error) { return w, row.Scan(&w.id, &w.passages) })
}

type entry struct {
	judgment uuid.UUID
	doc      map[string]any
	id       uuid.UUID
	body     string
}

// put writes whole judgments and then notes them as done. If it stops between
// the two, writing them again changes nothing.
func (l *Library) put(ctx context.Context, models pb.ModelGatewayServiceClient, group []wanted) (int, error) {
	ids := make([]uuid.UUID, len(group))
	for i, w := range group {
		ids[i] = w.id
	}
	rows, err := l.DB.Query(ctx, `SELECT p.id, p.judgment_id, p.body, p.paragraph, p.page_from, j.title, j.court, j.bench_size, to_char(j.decided,'YYYY-MM-DD'),
		ARRAY(SELECT key FROM corpus.judgment_citations c WHERE c.judgment_id=j.id ORDER BY key), ARRAY(SELECT cited_key FROM corpus.references r WHERE r.passage_id=p.id ORDER BY cited_key)
		FROM corpus.passages p JOIN corpus.judgments j ON j.id=p.judgment_id WHERE p.judgment_id=ANY($1) AND p.current ORDER BY p.judgment_id, p.ordinal`, ids)
	if err != nil {
		return 0, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e entry, err error) {
		var title, court, decided string
		var paragraph, page, bench int
		var names, cites []string
		err = row.Scan(&e.id, &e.judgment, &e.body, &paragraph, &page, &title, &court, &bench, &decided, &names, &cites)
		e.doc = map[string]any{"judgment_id": e.judgment, "title": title, "citations": names, "cites": cites, "sections": citation.Sections(e.body), "body": e.body,
			"court": court, "bench_size": bench, "decided": decided, "paragraph": paragraph, "page": page}
		return e, err
	})
	if err != nil {
		return 0, err
	}
	model := ""
	for from := 0; from < len(all); from += embedBatch {
		part := all[from:min(from+embedBatch, len(all))]
		texts := make([]string, len(part))
		for i, e := range part {
			if texts[i] = e.body; e.body == "" {
				return 0, fmt.Errorf("library: passage %s has no text to embed", e.id)
			}
		}
		r, err := models.Embed(ctx, &pb.EmbedRequest{Job: "embedding", Texts: texts, Bulk: true})
		if err != nil {
			return 0, err
		}
		if len(r.Vectors) != len(part) {
			return 0, fmt.Errorf("library: %d vectors for %d passages", len(r.Vectors), len(part))
		}
		// Vectors of two models cannot be compared, so one index holds one model.
		if model == "" {
			model = r.Model
		}
		if model != r.Model {
			return 0, errors.New("library: the embedding model changed during the run")
		}
		for i := range part {
			part[i].doc["vector"], part[i].doc["embedding_model"] = r.Vectors[i].Values, r.Model
		}
	}
	var other bool
	if err := l.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM corpus.indexed WHERE index_name=$1 AND embedding_model<>$2)`, l.Index, model).Scan(&other); err != nil {
		return 0, err
	}
	if other && model != "" {
		return 0, errors.New("library: this index was filled with another embedding model; use a new LAW_INDEX")
	}
	var b bytes.Buffer
	lines := json.NewEncoder(&b)
	for _, e := range all {
		_ = lines.Encode(map[string]any{"index": map[string]any{"_index": l.Index, "_id": e.id}})
		if err := lines.Encode(e.doc); err != nil {
			return 0, err
		}
	}
	// Text that was improved since must not be found in its old form.
	old, err := l.DB.Query(ctx, `SELECT id FROM corpus.passages WHERE judgment_id=ANY($1) AND NOT current`, ids)
	if err != nil {
		return 0, err
	}
	stale, err := pgx.CollectRows(old, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	for _, s := range stale {
		_ = lines.Encode(map[string]any{"delete": map[string]any{"_index": l.Index, "_id": s}})
	}
	if err := l.Search.Bulk(ctx, b.Bytes()); err != nil {
		return 0, err
	}
	note := &pgx.Batch{}
	for _, w := range group {
		note.Queue(`INSERT INTO corpus.indexed (index_name,judgment_id,passages,embedding_model) VALUES ($1,$2,$3,$4) ON CONFLICT (index_name,judgment_id) DO UPDATE SET passages=EXCLUDED.passages, embedding_model=EXCLUDED.embedding_model, done_at=now()`, l.Index, w.id, w.passages, model)
	}
	return len(all), l.DB.SendBatch(ctx, note).Close()
}
