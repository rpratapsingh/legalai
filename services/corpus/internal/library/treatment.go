package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"legalai.local/legalai/services/corpus/internal/citator"
)

// rulesVersion changes when the rules change, so a result can be traced to them.
const rulesVersion = 1

type Checked struct{ Judgments, Aliases, Treatments, Negative int }

var ErrNotFound = errors.New("library: no such treatment")

func (l *Library) cases(ctx context.Context) ([]citator.Case, error) {
	rows, err := l.DB.Query(ctx, `SELECT j.id, j.title, j.decided, j.bench_size, ARRAY(SELECT key FROM corpus.judgment_citations c WHERE c.judgment_id=j.id ORDER BY key)
		FROM corpus.judgments j ORDER BY j.decided, j.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[citator.Case])
}

type passage struct {
	ID   uuid.UUID
	Body string
}

// each reads every judgment's current text, a few at a time.
func (l *Library) each(ctx context.Context, cases []citator.Case, do func(c *citator.Case, ps []passage)) error {
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(6)
	for i := range cases {
		g.Go(func() error {
			rows, err := l.DB.Query(ctx, `SELECT id, body FROM corpus.passages WHERE judgment_id=$1 AND current ORDER BY ordinal`, cases[i].ID)
			if err != nil {
				return err
			}
			ps, err := pgx.CollectRows(rows, pgx.RowToStructByPos[passage])
			if err == nil && len(ps) > 0 {
				do(&cases[i], ps)
			}
			return err
		})
	}
	return g.Wait()
}

// CheckTreatment reads the whole library twice. The first time it learns which
// SCC or AIR number belongs to which judgment, from the names written beside
// them. The second time it records what later judgments say about earlier ones.
// A lawyer's review is kept when it runs again.
func (l *Library) CheckTreatment(ctx context.Context) (Checked, error) {
	lock, err := l.DB.Acquire(ctx)
	if err != nil {
		return Checked{}, err
	}
	defer lock.Release()
	var mine bool
	if err := lock.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('citator'))`).Scan(&mine); err != nil {
		return Checked{}, err
	}
	if !mine {
		return Checked{}, errors.New("library: the treatment check is already running")
	}
	defer func() {
		_, _ = lock.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('citator'))`)
	}()

	cases, err := l.cases(ctx)
	if err != nil || len(cases) == 0 {
		return Checked{}, errors.Join(err, errEmpty(len(cases)))
	}
	reg := citator.NewRegister(cases)
	var mu sync.Mutex
	votes := citator.Votes{}
	if err := l.each(ctx, cases, func(c *citator.Case, ps []passage) {
		mine := citator.Votes{}
		for _, p := range ps {
			mine.Add(reg.Find(citator.Clean(p.Body), c.Decided))
		}
		mu.Lock()
		defer mu.Unlock()
		votes.Merge(mine)
	}); err != nil {
		return Checked{}, err
	}
	aliases := reg.Learn(votes)

	type row struct {
		id, cited, in uuid.UUID
		by            *uuid.UUID
		kind          string
		sentence      string
		smaller       bool
	}
	var found []row
	read := 0
	if err := l.each(ctx, cases, func(c *citator.Case, ps []passage) {
		texts := make([]string, len(ps))
		for i, p := range ps {
			texts[i] = p.Body
		}
		got := reg.Read(c, texts)
		mu.Lock()
		defer mu.Unlock()
		read++
		for _, f := range got {
			in := ps[f.Passage].ID
			r := row{cited: f.Cited.ID, in: in, kind: string(f.Kind), sentence: f.Sentence, smaller: f.SmallerBench}
			by := ""
			if f.By != nil {
				r.by, by = &f.By.ID, f.By.ID.String()
			}
			r.id = id("treatment", f.Cited.ID, "|", in, "|", by, "|", f.Kind)
			found = append(found, r)
		}
	}); err != nil {
		return Checked{}, err
	}

	out := Checked{Judgments: read, Aliases: len(aliases), Treatments: len(found)}
	latest := cases[len(cases)-1].Decided
	err = pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM corpus.citation_aliases`); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"corpus", "citation_aliases"}, []string{"key", "judgment_id", "votes", "against"},
			pgx.CopyFromSlice(len(aliases), func(i int) ([]any, error) {
				a := aliases[i]
				return []any{a.Key, a.Case.ID, a.Votes, a.Against}, nil
			})); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE found (id uuid, cited_id uuid, found_in uuid, by_id uuid, kind text, sentence text, smaller_bench boolean) ON COMMIT DROP`); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"found"}, []string{"id", "cited_id", "found_in", "by_id", "kind", "sentence", "smaller_bench"},
			pgx.CopyFromSlice(len(found), func(i int) ([]any, error) {
				f := found[i]
				return []any{f.id, f.cited, f.in, f.by, f.kind, f.sentence, f.smaller}, nil
			})); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM corpus.treatments t WHERE review='open' AND NOT EXISTS (SELECT 1 FROM found f WHERE f.id=t.id)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO corpus.treatments (id,cited_id,found_in,by_id,kind,sentence,smaller_bench) SELECT DISTINCT ON (id) * FROM found
			ON CONFLICT (id) DO UPDATE SET sentence=EXCLUDED.sentence, smaller_bench=EXCLUDED.smaller_bench`); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT cited_id) FROM corpus.treatments WHERE kind = ANY($1) AND review<>'rejected'`, negative).Scan(&out.Negative); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO corpus.citator_runs (judgments, latest, rules) VALUES ($1,$2,$3)`, read, latest, rulesVersion)
		return err
	})
	return out, err
}

func errEmpty(n int) error {
	if n == 0 {
		return errors.New("library: no judgments are loaded")
	}
	return nil
}

// negative lists the kinds a lawyer must be warned about, worst first.
var negative = []string{"overruled", "superseded", "partly_overruled", "per_incuriam", "disapproved", "referred", "doubted"}

// Brief names a judgment without its text.
type Brief struct {
	ID        uuid.UUID
	Title     string
	Citations []string
	Decided   time.Time
	Bench     int
}

// Later is one later event in the life of a judgment.
type Later struct {
	ID, Cited       uuid.UUID
	Kind, Sentence  string
	Confirmed       bool
	SmallerBench    bool
	By              *Brief // the judgment that did it, when known
	In              Brief  // the judgment whose words these are
	Passage         uuid.UUID
	Paragraph, Page int
}

type Treatment struct {
	Later                   []Later // negative ones only, worst first
	Followed, Distinguished int     // how many later judgments
}

type Coverage struct {
	Judgments int
	Latest    time.Time
}

const brief = `jsonb_build_object('ID',%[1]s.id,'Title',%[1]s.title,'Citations',ARRAY(SELECT key FROM corpus.judgment_citations c WHERE c.judgment_id=%[1]s.id ORDER BY key),'Decided',%[1]s.decided::timestamptz,'Bench',%[1]s.bench_size)`

// Treatment says what happened later to the judgments these passages belong to.
// Coverage is empty when the check has never run; nothing may then be claimed.
func (l *Library) Treatment(ctx context.Context, passages []uuid.UUID) (map[uuid.UUID]*Treatment, Coverage, error) {
	var cover Coverage
	err := l.DB.QueryRow(ctx, `SELECT judgments, latest FROM corpus.citator_runs ORDER BY id DESC LIMIT 1`).Scan(&cover.Judgments, &cover.Latest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, cover, nil
	}
	if err != nil {
		return nil, cover, err
	}
	rows, err := l.DB.Query(ctx, `SELECT id, judgment_id FROM corpus.passages WHERE id = ANY($1)`, passages)
	if err != nil {
		return nil, cover, err
	}
	out, byCase := map[uuid.UUID]*Treatment{}, map[uuid.UUID]*Treatment{}
	var p, j uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&p, &j}, func() error {
		if byCase[j] == nil {
			byCase[j] = &Treatment{}
		}
		out[p] = byCase[j]
		return nil
	}); err != nil {
		return nil, cover, err
	}
	ids := make([]uuid.UUID, 0, len(byCase))
	for j := range byCase {
		ids = append(ids, j)
	}
	found, err := l.later(ctx, `t.cited_id = ANY($1) AND t.kind = ANY($2) AND t.review <> 'rejected'`, 2000, ids, negative)
	if err != nil {
		return nil, cover, err
	}
	for _, x := range oneOfEach(found) {
		byCase[x.Cited].Later = append(byCase[x.Cited].Later, x)
	}
	rows, err = l.DB.Query(ctx, `SELECT t.cited_id, count(DISTINCT p.judgment_id) FILTER (WHERE t.kind='followed'), count(DISTINCT p.judgment_id) FILTER (WHERE t.kind='distinguished')
		FROM corpus.treatments t JOIN corpus.passages p ON p.id=t.found_in WHERE t.cited_id = ANY($1) AND t.review<>'rejected' GROUP BY 1`, ids)
	if err != nil {
		return nil, cover, err
	}
	var f, d int
	_, err = pgx.ForEachRow(rows, []any{&j, &f, &d}, func() error { byCase[j].Followed, byCase[j].Distinguished = f, d; return nil })
	return out, cover, err
}

func (l *Library) later(ctx context.Context, where string, limit int, args ...any) ([]Later, error) {
	rows, err := l.DB.Query(ctx, `SELECT t.id, t.cited_id, t.kind, t.sentence, t.review='confirmed', t.smaller_bench,
		CASE WHEN b.id IS NULL THEN NULL ELSE `+fmt.Sprintf(brief, "b")+` END, `+fmt.Sprintf(brief, "s")+`, p.id, p.paragraph, p.page_from
		FROM corpus.treatments t JOIN corpus.passages p ON p.id=t.found_in JOIN corpus.judgments s ON s.id=p.judgment_id LEFT JOIN corpus.judgments b ON b.id=t.by_id
		WHERE `+where+fmt.Sprintf(` ORDER BY s.decided, t.id LIMIT %d`, limit), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Later])
}

// oneOfEach keeps one entry for each event. Many judgments may repeat that A
// overruled B, and A's own words are the best evidence of it.
func oneOfEach(all []Later) (out []Later) {
	at := map[string]int{}
	worth := func(x Later) int {
		n := 0
		if x.Confirmed {
			n += 2
		}
		if x.By != nil && x.By.ID == x.In.ID {
			n++
		}
		return n
	}
	known := map[string]bool{} // events whose author is known
	for _, x := range all {
		if x.By != nil {
			known[x.Cited.String()+x.Kind] = true
		}
	}
	for _, x := range all {
		key := x.Cited.String() + x.Kind
		if x.By != nil {
			key += x.By.ID.String()
		} else if known[key] && !x.Confirmed && x.Kind != "doubted" && x.Kind != "referred" {
			continue // "was later overruled", when we already know by whom
		}
		i, seen := at[key]
		if !seen {
			at[key] = len(out)
			out = append(out, x)
		} else if worth(x) > worth(out[i]) {
			out[i] = x
		}
	}
	slices.SortStableFunc(out, func(a, b Later) int {
		return cmp.Or(cmp.Compare(slices.Index(negative, a.Kind), slices.Index(negative, b.Kind)), a.In.Decided.Compare(b.In.Decided))
	})
	return out
}

// Waiting is the review queue: the most cited judgments first.
func (l *Library) Waiting(ctx context.Context, limit int) ([]Later, error) {
	rows, err := l.DB.Query(ctx, `SELECT t.id FROM corpus.treatments t WHERE t.review='open' AND t.kind = ANY($1)
		ORDER BY (SELECT count(*) FROM corpus.treatments c WHERE c.cited_id=t.cited_id) DESC, t.cited_id, t.id LIMIT $2`, negative, limit)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	found, err := l.later(ctx, `t.id = ANY($1)`, limit, ids)
	slices.SortFunc(found, func(a, b Later) int { return cmp.Compare(slices.Index(ids, a.ID), slices.Index(ids, b.ID)) })
	return found, err
}

// Review records a lawyer's decision. It can be changed later.
func (l *Library) Review(ctx context.Context, treatment uuid.UUID, confirm bool, who string) error {
	if who == "" {
		return errors.New("library: say who reviewed it")
	}
	state := "rejected"
	if confirm {
		state = "confirmed"
	}
	done, err := l.DB.Exec(ctx, `UPDATE corpus.treatments SET review=$2, reviewed_by=$3, reviewed_at=now() WHERE id=$1`, treatment, state, who)
	if err == nil && done.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
