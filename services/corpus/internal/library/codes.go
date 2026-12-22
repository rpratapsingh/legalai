package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/services/corpus/internal/codes"
)

var (
	ErrNoCode    = errors.New("library: that code is not loaded")
	ErrNoSection = errors.New("library: no section was named")
)

type LoadedCodes struct{ Codes, Sections, Rows, Open int }

// LoadCodes stores the mapping between the old and new criminal codes. A
// lawyer's decision stays with a row for as long as the row says the same
// thing. When the row changes, it has to be reviewed again.
func (l *Library) LoadCodes(ctx context.Context, pairs []codes.Pair) (out LoadedCodes, err error) {
	err = pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('codes'))`); err != nil {
			return err
		}
		for i := range pairs {
			if err := loadPair(ctx, tx, &pairs[i], &out); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM corpus.provision_mappings WHERE review='open'`).Scan(&out.Open)
	})
	return out, err
}

func loadPair(ctx context.Context, tx pgx.Tx, pair *codes.Pair, out *LoadedCodes) error {
	batch := &pgx.Batch{}
	provisions, mappings := []uuid.UUID{}, []uuid.UUID{}
	for _, c := range []*codes.Code{&pair.Old, &pair.New} {
		out.Codes++
		batch.Queue(`INSERT INTO corpus.codes (code,title,act,source_url,source_sha256,edition) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (code) DO UPDATE SET title=EXCLUDED.title, act=EXCLUDED.act, source_url=EXCLUDED.source_url, source_sha256=EXCLUDED.source_sha256, edition=EXCLUDED.edition`,
			c.Code, c.Title, c.Act, c.URL, c.SHA256, c.Edition)
	}
	batch.Queue(`INSERT INTO corpus.code_changes AS c (id,old_code,new_code,changeover,rule,rule_source) VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (id) DO UPDATE SET changeover=EXCLUDED.changeover, rule=EXCLUDED.rule, rule_source=EXCLUDED.rule_source, review='open', reviewed_by='', reviewed_at=NULL
		WHERE (c.changeover,c.rule,c.rule_source) IS DISTINCT FROM (EXCLUDED.changeover,EXCLUDED.rule,EXCLUDED.rule_source)`,
		id("code change|", pair.Old.Code, "|", pair.New.Code), pair.Old.Code, pair.New.Code, pair.Changeover, pair.Rule, pair.RuleSource)

	pages := map[string]int{}
	added := map[uuid.UUID]bool{}
	provision := func(c *codes.Code, at codes.Place) uuid.UUID {
		k := id("provision|", c.Code, "|", at.String())
		if !added[k] {
			added[k] = true
			provisions = append(provisions, k)
			batch.Queue(`INSERT INTO corpus.provisions (id,code,number,sub,page) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO UPDATE SET page=EXCLUDED.page`,
				k, c.Code, at.Number, at.Sub, pages[c.Code+at.Number])
		}
		return k
	}
	for _, c := range []*codes.Code{&pair.Old, &pair.New} {
		for _, s := range c.Sections {
			out.Sections++
			pages[c.Code+s.Number] = s.Page
			provision(c, codes.Place{Number: s.Number})
		}
	}
	for _, r := range pair.Rows {
		out.Rows++
		var before, after *uuid.UUID
		var oldName, newName string
		if r.Old != nil {
			k := provision(&pair.Old, *r.Old)
			before, oldName = &k, r.Old.String()
		}
		if r.New != nil {
			k := provision(&pair.New, *r.New)
			after, newName = &k, r.New.String()
		}
		m := id("mapping|", pair.Old.Code, "|", oldName, "|", pair.New.Code, "|", newName)
		mappings = append(mappings, m)
		batch.Queue(`INSERT INTO corpus.provision_mappings AS m (id,old_id,new_id,kind,topic,note) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (id) DO UPDATE SET kind=EXCLUDED.kind, topic=EXCLUDED.topic, note=EXCLUDED.note, review='open', reviewed_by='', reviewed_at=NULL
			WHERE (m.kind,m.topic,m.note) IS DISTINCT FROM (EXCLUDED.kind,EXCLUDED.topic,EXCLUDED.note)`, m, before, after, string(r.Kind), r.Topic, r.Note)
	}

	// A confirmed row must not vanish because someone edited the file.
	rows, err := tx.Query(ctx, `SELECT `+sides+` FROM corpus.provision_mappings m `+joins+`
		WHERE m.review='confirmed' AND (o.code=$1 OR n.code=$2) AND m.id <> ALL($3) ORDER BY 1`, pair.Old.Code, pair.New.Code, mappings)
	if err != nil {
		return err
	}
	lost, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(lost) > 0 {
		return fmt.Errorf("library: a lawyer confirmed these rows, but the file no longer has them: %s. Reject them first", strings.Join(lost, "; "))
	}
	batch.Queue(`DELETE FROM corpus.provision_mappings m USING corpus.provisions x WHERE x.id IN (m.old_id, m.new_id) AND x.code IN ($1,$2) AND m.id <> ALL($3)`, pair.Old.Code, pair.New.Code, mappings)
	batch.Queue(`DELETE FROM corpus.provisions WHERE code IN ($1,$2) AND id <> ALL($3)`, pair.Old.Code, pair.New.Code, provisions)
	return tx.SendBatch(ctx, batch).Close()
}

const (
	sides = `coalesce(o.code||' '||o.number||o.sub,'nothing')||' to '||coalesce(n.code||' '||n.number||n.sub,'nothing')`
	joins = `LEFT JOIN corpus.provisions o ON o.id=m.old_id LEFT JOIN corpus.provisions n ON n.id=m.new_id`
)

// CodeChange is an old code, the new one that replaced it, and the rule on
// which cases stay under the old one.
type CodeChange struct {
	Old, New         CodeInfo
	Changeover       time.Time
	Rule, RuleSource string // empty when a lawyer rejected the rule
	RuleConfirmed    bool
}

type CodeInfo struct{ Code, Title, Act, Source, Edition string }

type Counterpart struct {
	ID               uuid.UUID
	Kind             string
	Confirmed        bool
	Old, New         string // as 376 or 137(1)(b); empty when there is no such side
	Topic, Note      string
	OldPage, NewPage int
}

// SectionCounterparts is what is known about one section that was asked for.
type SectionCounterparts struct {
	Section    string
	Known      bool // the code has this section
	Found      []Counterpart
	Incomplete bool // a lawyer rejected a row, so Found may not be everything
}

var (
	hyphened = regexp.MustCompile(`(?i)\b(\d{1,3})-([a-z]{1,2})\b`)            // 171-I is one section
	slashed  = regexp.MustCompile(`(?i)(\d[a-z]{0,2}(?:\([0-9a-z]+\))*)/(\d)`) // 302/34 is two
	bare     = regexp.MustCompile(`^\s*\d`)
)

// namedSections reads the sections a person asked for. citation.Sections needs
// the word "section", which is left out when the code is already chosen.
func namedSections(text string) []string {
	text = slashed.ReplaceAllString(hyphened.ReplaceAllString(text, "$1$2"), "$1, $2")
	if bare.MatchString(text) {
		text = "section " + strings.TrimSpace(text)
	}
	found := citation.Sections(text)
	number := func(s string) int {
		n, _ := strconv.Atoi(strings.TrimRight(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"))
		return n
	}
	slices.SortFunc(found, func(a, b string) int {
		return cmp.Or(cmp.Compare(number(a), number(b)), cmp.Compare(a, b))
	})
	return found
}

// Counterparts finds what the sections named in text became, or what they
// replaced. Rejected rows are left out.
func (l *Library) Counterparts(ctx context.Context, code, text string) (CodeChange, []SectionCounterparts, error) {
	var change CodeChange
	var review string
	code = strings.ToUpper(strings.TrimSpace(code))
	err := l.DB.QueryRow(ctx, `SELECT o.code,o.title,o.act,o.source_url,o.edition, n.code,n.title,n.act,n.source_url,n.edition, c.changeover,c.rule,c.rule_source,c.review
		FROM corpus.code_changes c JOIN corpus.codes o ON o.code=c.old_code JOIN corpus.codes n ON n.code=c.new_code WHERE $1 IN (c.old_code,c.new_code)`, code).
		Scan(&change.Old.Code, &change.Old.Title, &change.Old.Act, &change.Old.Source, &change.Old.Edition, &change.New.Code, &change.New.Title, &change.New.Act, &change.New.Source, &change.New.Edition, &change.Changeover, &change.Rule, &change.RuleSource, &review)
	if errors.Is(err, pgx.ErrNoRows) {
		return change, nil, ErrNoCode
	}
	if err != nil {
		return change, nil, err
	}
	change.RuleConfirmed = review == "confirmed"
	if review == "rejected" {
		change.Rule, change.RuleSource = "", ""
	}
	asked := namedSections(text)
	if len(asked) == 0 {
		return change, nil, ErrNoSection
	}
	out := make([]SectionCounterparts, len(asked))
	for i, s := range asked {
		out[i].Section = s
	}
	rows, err := l.DB.Query(ctx, `SELECT DISTINCT number FROM corpus.provisions WHERE code=$1 AND number = ANY($2)`, code, asked)
	if err != nil {
		return change, nil, err
	}
	var number string
	if _, err := pgx.ForEachRow(rows, []any{&number}, func() error { out[slices.Index(asked, number)].Known = true; return nil }); err != nil {
		return change, nil, err
	}
	rows, err = l.DB.Query(ctx, `SELECT x.number, m.review, m.id, m.kind, coalesce(o.number||o.sub,''), coalesce(n.number||n.sub,''), m.topic, m.note, coalesce(o.page,0), coalesce(n.page,0)
		FROM corpus.provisions x JOIN corpus.provision_mappings m ON x.id IN (m.old_id, m.new_id) `+joins+`
		WHERE x.code=$1 AND x.number = ANY($2)
		ORDER BY (substring(o.number FROM '^[0-9]+'))::int NULLS LAST, o.number, o.sub, (substring(n.number FROM '^[0-9]+'))::int, n.number, n.sub`, code, asked)
	if err != nil {
		return change, nil, err
	}
	var f Counterpart
	_, err = pgx.ForEachRow(rows, []any{&number, &review, &f.ID, &f.Kind, &f.Old, &f.New, &f.Topic, &f.Note, &f.OldPage, &f.NewPage}, func() error {
		s := &out[slices.Index(asked, number)]
		if review == "rejected" {
			s.Incomplete = true
			return nil
		}
		f.Confirmed = review == "confirmed"
		s.Found = append(s.Found, f)
		return nil
	})
	return change, out, err
}

// CodeReview is one line of the review queue: a row, or a rule on older cases,
// which has no sections.
type CodeReview struct {
	ID                   uuid.UUID
	State, Kind          string
	OldCode, OldSection  string
	NewCode, NewSection  string
	Topic, Note          string
	OldSource, NewSource string // where the text was read; for a rule, NewSource is the section it rests on
	OldPage, NewPage     int
	OldEdition           string
}

// QueueCodes lists rows in one state and counts every state. The rules come
// first, then the rows that say something changed, since a mistake there does the
// most harm.
func (l *Library) QueueCodes(ctx context.Context, state string, limit int) ([]CodeReview, map[string]int, error) {
	rows, err := l.DB.Query(ctx, `SELECT id, review, kind, old_code, old_section, new_code, new_section, topic, note, old_source, new_source, old_page, new_page, edition FROM (
		SELECT 0 AS turn, 0 AS at, c.id, c.review, 'rule' AS kind, c.old_code, '' AS old_section, c.new_code, '' AS new_section, 'Which cases stay under the old code' AS topic, c.rule AS note,
			'' AS old_source, c.rule_source AS new_source, 0 AS old_page, 0 AS new_page, '' AS edition FROM corpus.code_changes c WHERE c.review=$1
		UNION ALL
		SELECT CASE WHEN m.kind IN ('same','merged') AND m.note='' THEN 2 ELSE 1 END, (substring(coalesce(o.number,n.number) FROM '^[0-9]+'))::int, m.id, m.review, m.kind,
			ch.old_code, coalesce(o.number||o.sub,''), ch.new_code, coalesce(n.number||n.sub,''), m.topic, m.note, oc.source_url, nc.source_url, coalesce(o.page,0), coalesce(n.page,0), oc.edition
			FROM corpus.provision_mappings m `+joins+` JOIN corpus.code_changes ch ON o.code=ch.old_code OR n.code=ch.new_code
			JOIN corpus.codes oc ON oc.code=ch.old_code JOIN corpus.codes nc ON nc.code=ch.new_code WHERE m.review=$1) q
		ORDER BY turn, old_code DESC, at, old_section, new_section LIMIT $2`, state, limit)
	if err != nil {
		return nil, nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CodeReview])
	if err != nil {
		return nil, nil, err
	}
	rows, err = l.DB.Query(ctx, `SELECT review, count(*) FROM (SELECT review FROM corpus.provision_mappings UNION ALL SELECT review FROM corpus.code_changes) q GROUP BY 1`)
	if err != nil {
		return nil, nil, err
	}
	counts, name, n := map[string]int{}, "", 0
	_, err = pgx.ForEachRow(rows, []any{&name, &n}, func() error { counts[name] = n; return nil })
	return out, counts, err
}

// DecideCode records a reviewer's decision on a row or a rule. "open" takes it
// back. All of them are kept.
func (l *Library) DecideCode(ctx context.Context, which uuid.UUID, decision, note, who string) error {
	if err := sound(decision, who); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		for _, table := range []string{"provision_mappings", "code_changes"} {
			done, err := tx.Exec(ctx, `UPDATE corpus.`+table+` SET review=$2, reviewed_by=CASE WHEN $2='open' THEN '' ELSE $3 END, reviewed_at=CASE WHEN $2='open' THEN NULL ELSE now() END WHERE id=$1`, which, decision, who)
			if err != nil {
				return err
			}
			if done.RowsAffected() > 0 {
				_, err = tx.Exec(ctx, `INSERT INTO corpus.code_decisions (item_id,decision,note,reviewer) VALUES ($1,$2,$3,$4)`, which, decision, note, who)
				return err
			}
		}
		return ErrNotFound
	})
}

// CodeHistory is what was decided about a row or a rule, the newest first.
func (l *Library) CodeHistory(ctx context.Context, which uuid.UUID) ([]Decision, error) {
	rows, err := l.DB.Query(ctx, `SELECT decision, note, reviewer, at FROM corpus.code_decisions WHERE item_id=$1 ORDER BY id DESC LIMIT 50`, which)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Decision])
}

// KnownCodes is the test set in evals/codes.yaml. Sections are written "IPC 302".
type KnownCodes struct {
	Reviewed bool `yaml:"reviewed"`
	Pairs    []struct {
		Old  string   `yaml:"old"`
		New  []string `yaml:"new"`
		Kind string   `yaml:"kind"`
	} `yaml:"pairs"`
	New []string `yaml:"new_sections"`
}

type CodeScore struct{ Known, Right int }

// ScoreCodes compares the mapping with well-known pairs. A pair is right when
// every place and the kind agree.
func (l *Library) ScoreCodes(ctx context.Context, known KnownCodes, w io.Writer) (s CodeScore, err error) {
	look := func(ref string, want []string, kind string) error {
		code, section, _ := strings.Cut(ref, " ")
		at, err := codes.ParsePlace(section)
		if err != nil {
			return err
		}
		s.Known++
		_, found, err := l.Counterparts(ctx, code, at.Number)
		if err != nil {
			return fmt.Errorf("%s: %w", ref, err)
		}
		var got []string
		kinds := map[string]bool{}
		for _, f := range found[0].Found {
			mine, other := f.Old, f.New
			if kind == "new" {
				mine, other = f.New, f.Old
			}
			if mine != section {
				continue
			}
			kinds[f.Kind] = true
			if other != "" {
				got = append(got, other)
			}
		}
		want, got = slices.Sorted(slices.Values(want)), slices.Sorted(slices.Values(got))
		if len(kinds) == 1 && kinds[kind] && slices.Equal(got, want) {
			s.Right++
		} else {
			fmt.Fprintf(w, "WRONG  %s: want %s %v, got %v %v\n", ref, kind, want, kinds, got)
		}
		return nil
	}
	for _, p := range known.Pairs {
		want := make([]string, len(p.New))
		for i, n := range p.New {
			_, want[i], _ = strings.Cut(n, " ")
		}
		if err := look(p.Old, want, p.Kind); err != nil {
			return s, err
		}
	}
	for _, n := range known.New {
		if err := look(n, nil, "new"); err != nil {
			return s, err
		}
	}
	return s, nil
}
