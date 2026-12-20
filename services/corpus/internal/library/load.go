// Package library stores judgments and keeps the law search index in step.
package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/services/corpus/internal/judgment"
	"legalai.local/legalai/services/corpus/internal/metadata"
)

// VectorSize must match the `embedding` route in config/models.*.yaml.
const VectorSize = 1024

var namespace = uuid.MustParse("6f0d3c5e-7b1a-4f52-9d0e-2a8f4c6b1e90")

func id(parts ...any) uuid.UUID { return uuid.NewSHA1(namespace, []byte(fmt.Sprint(parts...))) }

type Library struct {
	DB     *pgxpool.Pool
	Search *osearch.Client
	Index  string
	// TextOnly keeps new judgments out of the search index. Their text is stored
	// so that the treatment check can read it.
	TextOnly bool
}

// Counts of one load. Skipped records have no usable case details.
type Counts struct{ Judgments, HeldBack, Passages, References, Skipped int }

// EnsureIndex creates the law index if it is missing.
func (l *Library) EnsureIndex(ctx context.Context) error {
	if l.Index == "" {
		return errors.New("library: LAW_INDEX is not set")
	}
	err := l.Search.Do(ctx, http.MethodHead, "/"+l.Index, nil, nil)
	var e osearch.Error
	if err == nil || !errors.As(err, &e) || e.Status != http.StatusNotFound {
		return err
	}
	keyword, text := map[string]any{"type": "keyword"}, map[string]any{"type": "text", "analyzer": "english"}
	return l.Search.Do(ctx, http.MethodPut, "/"+l.Index, map[string]any{
		"settings": map[string]any{"index": map[string]any{"knn": true, "number_of_shards": 1, "number_of_replicas": 0}},
		"mappings": map[string]any{"dynamic": "strict", "properties": map[string]any{
			"judgment_id": keyword, "title": text, "citations": keyword, "cites": keyword, "sections": keyword, "body": text,
			"court": keyword, "bench_size": map[string]any{"type": "integer"}, "decided": map[string]any{"type": "date"},
			"paragraph": map[string]any{"type": "integer"}, "page": map[string]any{"type": "integer"},
			"embedding_model": keyword,
			"vector": map[string]any{"type": "knn_vector", "dimension": VectorSize,
				"method": map[string]any{"name": "hnsw", "engine": "lucene", "space_type": "cosinesimil"}},
		}},
	}, nil)
}

type document struct {
	SHA   string `json:"source_sha256"`
	Pages []struct {
		Number int    `json:"number"`
		Text   string `json:"text"`
	} `json:"pages"`
}

// Load reads metadata and extracted text for every judgment. Loading the same
// files again changes nothing.
func (l *Library) Load(ctx context.Context, metaDir, textDir string) (Counts, error) {
	files, err := filepath.Glob(filepath.Join(textDir, "*.json"))
	if err != nil || len(files) == 0 {
		return Counts{}, errors.Join(err, fmt.Errorf("library: no extracted text in %s", textDir))
	}
	results := make([]Counts, len(files))
	parent := ctx
	g, ctx := errgroup.WithContext(ctx) // this one ends with Wait
	g.SetLimit(4)
	for i, f := range files {
		g.Go(func() (err error) {
			results[i], err = l.one(ctx, filepath.Join(metaDir, filepath.Base(f)), f)
			if errors.Is(err, errNoDetails) {
				results[i].Skipped = 1
				return nil
			}
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Base(f), err)
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return Counts{}, err
	}
	var total Counts
	for _, r := range results {
		total.Judgments += r.Judgments
		total.HeldBack += r.HeldBack
		total.Passages += r.Passages
		total.References += r.References
		total.Skipped += r.Skipped
	}
	if l.TextOnly {
		return total, nil
	}
	return total, l.Search.Do(parent, http.MethodPost, "/"+l.Index+"/_refresh", nil, nil)
}

var errNoDetails = errors.New("library: no usable case details")

func (l *Library) one(ctx context.Context, metaFile, textFile string) (c Counts, err error) {
	rawMeta, err := os.ReadFile(metaFile)
	if errors.Is(err, os.ErrNotExist) {
		return c, errNoDetails
	}
	if err != nil {
		return c, err
	}
	m, err := metadata.Parse(rawMeta)
	if err != nil {
		return c, errNoDetails
	}
	rawText, err := os.ReadFile(textFile)
	if err != nil {
		return c, err
	}
	var doc document
	if err := json.Unmarshal(rawText, &doc); err != nil {
		return c, err
	}
	pages := make([]judgment.Page, len(doc.Pages))
	for i, p := range doc.Pages {
		pages[i] = judgment.Page{Number: p.Number, Text: p.Text}
	}
	held := ""
	parts, err := judgment.Split(pages)
	if errors.Is(err, judgment.ErrNoStart) {
		held = "start of the judgment not found"
	} else if err != nil {
		return c, err
	}
	first := reportPage(m.SourceID)
	var bulk bytes.Buffer
	jid := id("judgment", m.SourceID)
	if l.TextOnly {
		var have bool
		if err := l.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM corpus.judgments WHERE id=$1 AND searchable)`, jid).Scan(&have); err != nil || have {
			return c, err // loaded in full already
		}
	}
	err = pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO corpus.judgments (id,source_id,source_sha256,title,court,decided,case_number,outcome,judges,author,bench_size,report_page,held_back,searchable)
			VALUES ($1,$2,$3,$4,'SC',$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT (id) DO UPDATE SET source_sha256=EXCLUDED.source_sha256, title=EXCLUDED.title, decided=EXCLUDED.decided,
			case_number=EXCLUDED.case_number, outcome=EXCLUDED.outcome, judges=EXCLUDED.judges, author=EXCLUDED.author, bench_size=EXCLUDED.bench_size, report_page=EXCLUDED.report_page, held_back=EXCLUDED.held_back, searchable=EXCLUDED.searchable`,
			jid, m.SourceID, doc.SHA, m.Title, m.Decided, m.CaseNumber, m.Outcome, append([]string{}, m.Judges...), m.Author, m.BenchSize, first, held, !l.TextOnly); err != nil {
			return err
		}
		for _, key := range m.Citations {
			if _, err := tx.Exec(ctx, `INSERT INTO corpus.judgment_citations VALUES ($1,$2) ON CONFLICT (key) DO NOTHING`, key, jid); err != nil {
				return err
			}
		}
		ids := make([]uuid.UUID, len(parts))
		writes := &pgx.Batch{} // one trip for the whole judgment
		for i, p := range parts {
			// Same text in the same place keeps its ID, so old citations still work.
			ids[i] = id("passage", m.SourceID, "|", i, "|", p.Text)
			page := first + p.PageFrom - 1
			writes.Queue(`INSERT INTO corpus.passages (id,judgment_id,ordinal,paragraph,page_from,page_to,body) VALUES ($1,$2,$3,$4,$5,$6,$7)
				ON CONFLICT (id) DO UPDATE SET current=true, paragraph=EXCLUDED.paragraph, page_from=EXCLUDED.page_from, page_to=EXCLUDED.page_to`,
				ids[i], jid, i, p.Paragraph, page, first+p.PageTo-1, p.Text)
			cites := []string{}
			seen := map[string]bool{}
			for _, x := range citation.Find(p.Text) {
				if seen[x.Key] {
					continue
				}
				seen[x.Key] = true
				cites = append(cites, x.Key)
				writes.Queue(`INSERT INTO corpus.references VALUES ($1,$2) ON CONFLICT DO NOTHING`, ids[i], x.Key)
			}
			c.References += len(cites)
			// Update rather than replace, so a stored vector survives a reload.
			op, _ := json.Marshal(map[string]any{"update": map[string]any{"_index": l.Index, "_id": ids[i]}})
			row, err := json.Marshal(map[string]any{"doc_as_upsert": true, "doc": map[string]any{
				"judgment_id": jid, "title": m.Title, "citations": m.Citations, "cites": cites, "sections": citation.Sections(p.Text), "body": p.Text,
				"court": "SC", "bench_size": m.BenchSize, "decided": m.Decided.Format("2006-01-02"), "paragraph": p.Paragraph, "page": page}})
			if err != nil {
				return err
			}
			for _, b := range [][]byte{op, row} {
				bulk.Write(b)
				bulk.WriteByte('\n')
			}
		}
		if writes.Len() > 0 {
			if err := tx.SendBatch(ctx, writes).Close(); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `UPDATE corpus.passages SET current=false WHERE judgment_id=$1 AND current AND NOT id = ANY($2) RETURNING id`, jid, ids)
		if err != nil {
			return err
		}
		old, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		for _, o := range old {
			fmt.Fprintf(&bulk, `{"delete":{"_index":%q,"_id":%q}}`+"\n", l.Index, o)
		}
		return err
	})
	if err != nil {
		return c, err
	}
	// Postgres first: if this fails, loading again repairs the index.
	if bulk.Len() > 0 && !l.TextOnly {
		if err := l.Search.Bulk(ctx, bulk.Bytes()); err != nil {
			return c, err
		}
	}
	c.Judgments, c.Passages = 1, len(parts)
	if held != "" {
		c.HeldBack = 1
	}
	return c, nil
}

var pagesInID = regexp.MustCompile(`_(\d{1,5})_\d{1,5}$`)

// reportPage is the printed page the report starts on: 125 for 1978_1_125_135.
func reportPage(source string) int {
	if m := pagesInID.FindStringSubmatch(strings.TrimSpace(source)); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			return n
		}
	}
	return 1
}
