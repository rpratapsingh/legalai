// Package library stores judgments and fills the law search index.
package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
}

// Counts of one load. Skipped records have no usable case details.
type Counts struct{ Judgments, HeldBack, Passages, References, Skipped int }

type document struct {
	SHA   string `json:"source_sha256"`
	Pages []struct {
		Number int    `json:"number"`
		Text   string `json:"text"`
	} `json:"pages"`
}

// Load reads metadata and extracted text for every judgment. Loading the same
// files again changes nothing. It does not touch the search index: Fill does that.
func (l *Library) Load(ctx context.Context, metaDir, textDir string) (Counts, error) {
	files, err := filepath.Glob(filepath.Join(textDir, "*.json"))
	if err != nil || len(files) == 0 {
		return Counts{}, errors.Join(err, fmt.Errorf("library: no extracted text in %s", textDir))
	}
	results := make([]Counts, len(files))
	g, ctx := errgroup.WithContext(ctx)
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
	return total, nil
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
	meta, err := metadata.Parse(rawMeta)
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
	first := reportPage(meta.SourceID)
	jid := id("judgment", meta.SourceID)
	err = pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		var same bool
		err := tx.QueryRow(ctx, `SELECT title=$2 AND decided=$3 AND bench_size=$4 AND held_back=$5 FROM corpus.judgments WHERE id=$1`, jid, meta.Title, meta.Decided, meta.BenchSize, held).Scan(&same)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO corpus.judgments (id,source_id,source_sha256,title,court,decided,case_number,outcome,judges,author,bench_size,report_page,held_back)
			VALUES ($1,$2,$3,$4,'SC',$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (id) DO UPDATE SET source_sha256=EXCLUDED.source_sha256, title=EXCLUDED.title, decided=EXCLUDED.decided,
			case_number=EXCLUDED.case_number, outcome=EXCLUDED.outcome, judges=EXCLUDED.judges, author=EXCLUDED.author, bench_size=EXCLUDED.bench_size, report_page=EXCLUDED.report_page, held_back=EXCLUDED.held_back`,
			jid, meta.SourceID, doc.SHA, meta.Title, meta.Decided, meta.CaseNumber, meta.Outcome, append([]string{}, meta.Judges...), meta.Author, meta.BenchSize, first, held); err != nil {
			return err
		}
		for _, key := range meta.Citations {
			if _, err := tx.Exec(ctx, `INSERT INTO corpus.judgment_citations VALUES ($1,$2) ON CONFLICT (key) DO NOTHING`, key, jid); err != nil {
				return err
			}
		}
		ids := make([]uuid.UUID, len(parts))
		writes := &pgx.Batch{} // one trip for the whole judgment
		for i, p := range parts {
			// Same text in the same place keeps its ID, so old citations still work.
			ids[i] = id("passage", meta.SourceID, "|", i, "|", p.Text)
			page := first + p.PageFrom - 1
			writes.Queue(`INSERT INTO corpus.passages (id,judgment_id,ordinal,paragraph,page_from,page_to,body) VALUES ($1,$2,$3,$4,$5,$6,$7)
				ON CONFLICT (id) DO UPDATE SET current=true, paragraph=EXCLUDED.paragraph, page_from=EXCLUDED.page_from, page_to=EXCLUDED.page_to`,
				ids[i], jid, i, p.Paragraph, page, first+p.PageTo-1, p.Text)
			seen := map[string]bool{}
			for _, x := range citation.Find(p.Text) {
				if seen[x.Key] {
					continue
				}
				seen[x.Key] = true
				c.References++
				writes.Queue(`INSERT INTO corpus.references VALUES ($1,$2) ON CONFLICT DO NOTHING`, ids[i], x.Key)
			}
		}
		if writes.Len() > 0 {
			if err := tx.SendBatch(ctx, writes).Close(); err != nil {
				return err
			}
		}
		// Every passage has a new ID when its text or place changes, so a judgment
		// that keeps all of them needs no new entry in the index.
		var changed int
		if err := tx.QueryRow(ctx, `WITH old AS (UPDATE corpus.passages SET current=false WHERE judgment_id=$1 AND current AND NOT id = ANY($2) RETURNING 1) SELECT count(*) FROM old`, jid, ids).Scan(&changed); err != nil {
			return err
		}
		if same && changed == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `DELETE FROM corpus.indexed WHERE judgment_id=$1`, jid)
		return err
	})
	if err != nil {
		return c, err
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
