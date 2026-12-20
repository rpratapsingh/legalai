package library

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/corpus/internal/acts"
)

type LoadedAct struct{ Sections, Versions, Replaced int }

// LoadAct stores an Act. Loading the same file again changes nothing. A
// corrected version gets a new ID, so an old answer still opens what it cited.
func (l *Library) LoadAct(ctx context.Context, a acts.Act) (out LoadedAct, err error) {
	if err := a.Check(); err != nil {
		return out, err
	}
	act := id("act|", a.Key)
	err = pgx.BeginFunc(ctx, l.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('acts'))`); err != nil {
			return err
		}
		var approved *time.Time
		if !a.Approval.On.IsZero() {
			approved = &a.Approval.On.Time
		}
		batch := &pgx.Batch{}
		batch.Queue(`INSERT INTO corpus.acts (id,key,title,number,invented,source,source_url,read_on,checked_until,approved_by,approved_on,approval) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			ON CONFLICT (id) DO UPDATE SET title=EXCLUDED.title, number=EXCLUDED.number, invented=EXCLUDED.invented, source=EXCLUDED.source, source_url=EXCLUDED.source_url, read_on=EXCLUDED.read_on,
			checked_until=EXCLUDED.checked_until, approved_by=EXCLUDED.approved_by, approved_on=EXCLUDED.approved_on, approval=EXCLUDED.approval, loaded_at=now()`,
			act, a.Key, a.Title, a.Number, a.Invented, a.Source.Name, a.Source.URL, a.Source.Read.Time, a.Checked.Time, a.Approval.By, approved, a.Approval.Reference)
		keep := []uuid.UUID{}
		type row struct {
			id uuid.UUID
			v  []any
		}
		var rows []row
		for i, s := range a.Sections {
			out.Sections++
			for n, v := range s.Versions {
				out.Versions++
				var ends *time.Time
				until := ""
				if n+1 < len(s.Versions) {
					ends = &s.Versions[n+1].From.Time
					until = ends.Format(time.DateOnly)
				}
				k := id("act section|", a.Key, "|", s.Number, "|", s.Heading, "|", v.From.Format(time.DateOnly), "|", until, "|", string(v.State), "|", v.Changed, "|", v.Became, "|", v.Text)
				keep = append(keep, k)
				rows = append(rows, row{k, []any{k, act, s.Number, i, s.Heading, v.From.Time, ends, string(v.State), v.Changed, v.Became, v.Text}})
			}
		}
		old, err := tx.Exec(ctx, `UPDATE corpus.act_sections SET current=false WHERE act_id=$1 AND current AND id <> ALL($2)`, act, keep)
		if err != nil {
			return err
		}
		out.Replaced = int(old.RowsAffected())
		for _, r := range rows {
			batch.Queue(`INSERT INTO corpus.act_sections (id,act_id,number,position,heading,starts,ends,state,changed_by,became,body) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
				ON CONFLICT (id) DO UPDATE SET current=true, position=EXCLUDED.position`, r.v...)
		}
		return tx.SendBatch(ctx, batch).Close()
	})
	return out, err
}

type ActInfo struct {
	ID            uuid.UUID
	Title, Number string
	Invented      bool
	Source, URL   string
	Checked       time.Time
}

// SectionVersion is a section as it stood over some days.
type SectionVersion struct {
	ID                           uuid.UUID
	Number, Heading              string
	From                         time.Time
	Until                        *time.Time // the first day it no longer applied
	State, Changed, Became, Text string
}

var (
	ErrNoAct    = errors.New("library: that Act is not in the library")
	ErrTwoActs  = errors.New("library: more than one Act fits that name")
	ErrNoNumber = errors.New("library: the Act has no such section")
)

const actColumns = `id, title, number, invented, source, source_url, checked_until`
const versionColumns = `id, number, heading, starts, ends, state, changed_by, became, body`

var plain = regexp.MustCompile(`[^a-z0-9]+`)

func actWords(name string) []string {
	var out []string
	for _, w := range strings.Fields(plain.ReplaceAllString(strings.ToLower(name), " ")) {
		if w != "the" && w != "act" && w != "of" && w != "and" {
			out = append(out, w)
		}
	}
	return out
}

// Act finds an Act by name. The year may be left out when only one fits. A name
// that fits two Acts is refused: the wrong Act is worse than none.
func (l *Library) Act(ctx context.Context, name string) (ActInfo, error) {
	all, err := l.Acts(ctx)
	if err != nil {
		return ActInfo{}, err
	}
	asked := actWords(name)
	if len(asked) == 0 {
		return ActInfo{}, ErrNoAct
	}
	var found, exact []ActInfo
	for _, a := range all {
		have := actWords(a.Title)
		fits := true
		for _, w := range asked {
			fits = fits && contains(have, w)
		}
		if !fits {
			continue
		}
		found = append(found, a)
		// Every word but the year was given.
		if rest := len(have) - len(asked); rest == 0 || rest == 1 && regexp.MustCompile(`^\d{4}$`).MatchString(have[len(have)-1]) && !contains(asked, have[len(have)-1]) {
			exact = append(exact, a)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(found) == 1 && len(exact) == 0 && len(asked) >= 2:
		return found[0], nil
	case len(found) == 0:
		return ActInfo{}, ErrNoAct
	}
	return ActInfo{}, ErrTwoActs
}

func contains(all []string, w string) bool {
	for _, x := range all {
		if x == w {
			return true
		}
	}
	return false
}

// Acts lists what the library holds.
func (l *Library) Acts(ctx context.Context) ([]ActInfo, error) {
	rows, err := l.DB.Query(ctx, `SELECT `+actColumns+` FROM corpus.acts ORDER BY title`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ActInfo])
}

// SectionOn gives a section as it stood on a day, or an empty version when the
// day lies before the first one we hold.
func (l *Library) SectionOn(ctx context.Context, act uuid.UUID, number string, on time.Time) (SectionVersion, error) {
	all, err := l.versions(ctx, `act_id=$1 AND number=$2 AND current`, act, strings.ToUpper(strings.TrimSpace(number)))
	if err != nil {
		return SectionVersion{}, err
	}
	if len(all) == 0 {
		return SectionVersion{}, ErrNoNumber
	}
	for i := len(all) - 1; i >= 0; i-- {
		if !all[i].From.After(on) {
			return all[i], nil
		}
	}
	return SectionVersion{Number: all[0].Number, Heading: all[0].Heading, State: "before"}, nil
}

func (l *Library) versions(ctx context.Context, where string, args ...any) ([]SectionVersion, error) {
	rows, err := l.DB.Query(ctx, `SELECT `+versionColumns+` FROM corpus.act_sections WHERE `+where+` ORDER BY starts`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SectionVersion])
}

// SectionHistory gives a cited version, its Act and every version of that
// section. A version that was corrected since still opens as it was cited.
func (l *Library) SectionHistory(ctx context.Context, version uuid.UUID) (a ActInfo, cited SectionVersion, all []SectionVersion, corrected bool, err error) {
	err = l.DB.QueryRow(ctx, `SELECT a.id, a.title, a.number, a.invented, a.source, a.source_url, a.checked_until, NOT s.current FROM corpus.act_sections s JOIN corpus.acts a ON a.id=s.act_id WHERE s.id=$1`, version).
		Scan(&a.ID, &a.Title, &a.Number, &a.Invented, &a.Source, &a.URL, &a.Checked, &corrected)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, cited, nil, false, ErrNoNumber
	}
	if err != nil {
		return a, cited, nil, false, err
	}
	one, err := l.versions(ctx, `id=$1`, version)
	if err != nil || len(one) != 1 {
		return a, cited, nil, false, errors.Join(err, errors.New("library: the cited version could not be read"))
	}
	all, err = l.versions(ctx, `act_id=$1 AND number=$2 AND current`, a.ID, one[0].Number)
	return a, one[0], all, corrected, err
}
