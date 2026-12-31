package outside

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	out "legalai.local/legalai/contracts/gen/go/outboundv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
)

// Why a search was held back.
const (
	Named      = "named"       // our code still found something to take out
	Empty      = "empty"       // nothing worth searching for was left
	Points     = "points"      // the second check says it points at the matter
	Unchecked  = "unchecked"   // the second check could not be made
	NotAllowed = "not_allowed" // switched off, for the firm, the source or the matter
)

// Gate is the one way out. Nothing else calls the service that reaches the internet.
type Gate struct {
	DB       *firmdb.DB
	Files    spb.SearchServiceClient
	Outbound out.OutboundServiceClient // nil when this installation has none
}

// Settings are what the firm's admin chose.
type Settings struct {
	On      bool
	Sources []string // those the admin ticked
}

func settings(ctx context.Context, tx pgx.Tx) (s Settings, err error) {
	return s, tx.QueryRow(ctx, `SELECT outside_searches, outside_sources FROM core.firms WHERE id = core.my_firm()`).Scan(&s.On, &s.Sources)
}

// All lists what this installation is set up for, before any firm's choice.
func (g *Gate) All(ctx context.Context) ([]*out.Source, error) {
	if g.Outbound == nil {
		return nil, nil
	}
	r, err := g.Outbound.ListSources(authz.Pass(ctx, authz.From(ctx)), &out.ListSourcesRequest{})
	if err != nil {
		return nil, err
	}
	return r.Sources, nil
}

// Allowed lists the sources that may be asked now. For a matter, none when it is kept
// inside. A matter this person cannot work on is not found.
func (g *Gate) Allowed(ctx context.Context, matter *uuid.UUID) ([]*out.Source, error) {
	var chosen Settings
	var inside bool
	if err := g.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) (err error) {
		if matter != nil {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.matters_kept_inside k WHERE k.firm_id = m.firm_id AND k.matter_id = m.id) FROM core.matters m WHERE m.id = $1 AND core.can_edit(m.id)`, *matter).Scan(&inside); err != nil {
				return err
			}
		}
		chosen, err = settings(ctx, tx)
		return err
	}); err != nil {
		return nil, err
	}
	if !chosen.On || inside || len(chosen.Sources) == 0 {
		return nil, nil
	}
	all, err := g.All(ctx)
	return slices.DeleteFunc(all, func(s *out.Source) bool { return !slices.Contains(chosen.Sources, s.Id) }), err
}

// Clean takes out what could point at the matter: its names, every figure, and what
// its own files show. Without the files it cannot be done, and nothing is sent.
func (g *Gate) Clean(ctx context.Context, matter uuid.UUID, words string) (Cleaned, error) {
	var of Names
	who := authz.From(ctx)
	if err := g.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT ARRAY[c.name, m.opposing_party] || ARRAY(SELECT p.name FROM core.matter_access a JOIN core.people p ON p.firm_id = a.firm_id AND p.id = a.person_id WHERE a.firm_id = m.firm_id AND a.matter_id = m.id),
			ARRAY[m.name, m.matter_number, m.case_number]
			FROM core.matters m JOIN core.clients c ON c.firm_id = m.firm_id AND c.id = m.client_id WHERE m.id = $1 AND core.can_edit(m.id)`, matter).Scan(&of.Parties, &of.Titles)
	}); err != nil {
		return Cleaned{}, err
	}
	cleaner := New(of)
	c := cleaner.Clean(words)
	for range 4 { // fewer words can find other passages
		if !c.Enough() {
			return c, nil
		}
		r, err := g.Files.SearchMatter(authz.Pass(ctx, who), &spb.SearchMatterRequest{MatterId: matter.String(), Query: c.Words, Limit: 50})
		if err != nil {
			return Cleaned{}, err
		}
		texts := []string{}
		for _, p := range r.Passages {
			texts = append(texts, p.Text, "\n"+strings.TrimSuffix(p.FileName, ".pdf"))
		}
		next := c.Take(FromFiles, Copied(c.Words, texts)).Take(Name, NamesIn(c.Words, texts))
		again := cleaner.Clean(next.Words)
		if again.Words != next.Words {
			again.Taken = append(next.Taken, again.Taken...)
			again.Marked = next.Marked
			next = again
		}
		if next.Words == c.Words {
			return c, nil
		}
		c = next
	}
	return Cleaned{Marked: c.Marked, Taken: c.Taken}, nil // it does not settle, so nothing is left to send
}

// Search is one that a lawyer approved, word for word.
type Search struct {
	ID            uuid.UUID
	Matter        uuid.UUID
	Source, Court string // IDs
	Words         string
	Held          string // set by the caller when the second check refused it
}

// Result is what became of it.
type Result struct {
	State, Reason string
	Clean         string // when held back for a name: the words without it
	Leads         []*out.Lead
}

// Send sends one search, or holds it back. Either way it is in the log first.
func (g *Gate) Send(ctx context.Context, s Search) (Result, error) {
	allowed, err := g.Allowed(ctx, &s.Matter)
	if err != nil {
		return Result{}, err
	}
	c, err := g.Clean(ctx, s.Matter, s.Words)
	if err != nil {
		return Result{}, err
	}
	i := slices.IndexFunc(allowed, func(x *out.Source) bool { return x.Id == s.Source && x.Kind != "court" })
	entry := row{id: s.ID, matter: &s.Matter, source: s.Source, words: c.Marked}
	switch {
	case i < 0:
		entry.reason = NotAllowed
	case !c.Enough():
		entry.reason = Empty
	case c.Words != strings.TrimSpace(s.Words):
		entry.reason = Named
	case s.Held == Points || s.Held == Unchecked:
		entry.reason = s.Held
	}
	if i >= 0 {
		entry.source = allowed[i].Name
		for _, court := range allowed[i].Courts {
			if court.Id == s.Court {
				entry.court = court.Name
			}
		}
	}
	if entry.reason != "" {
		return Result{State: "held", Reason: entry.reason, Clean: c.Words}, g.write(ctx, entry)
	}
	if err := g.write(ctx, entry); err != nil {
		return Result{}, err
	}
	r, err := g.Outbound.Search(authz.Pass(ctx, authz.From(ctx)), &out.SearchRequest{Source: s.Source, Court: s.Court, Words: c.Words})
	if err != nil {
		return Result{State: "failed"}, g.finish(ctx, s.ID, "failed", 0)
	}
	return Result{State: "sent", Leads: r.Leads}, g.finish(ctx, s.ID, "sent", len(r.Leads))
}

// FindCase looks up one case at a court. Only its type, number and year go out.
func (g *Gate) FindCase(ctx context.Context, source, kind, number string, year int) (*out.FindCaseResponse, error) {
	allowed, err := g.Allowed(ctx, nil)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(allowed, func(x *out.Source) bool {
		return x.Id == source && x.Kind == "court" && slices.ContainsFunc(x.CaseTypes, func(t *out.Choice) bool { return t.Id == kind })
	})
	n, err := strconv.Atoi(number)
	if i < 0 || err != nil || n < 1 || len(number) > 7 || year < 1900 || year > 2100 {
		return nil, rpcerr.ErrInvalid
	}
	number = strconv.Itoa(n)
	id := uuid.New()
	if err := g.write(ctx, row{id: id, source: allowed[i].Name, words: kind + " " + number + "/" + strconv.Itoa(year)}); err != nil {
		return nil, err
	}
	r, err := g.Outbound.FindCase(authz.Pass(ctx, authz.From(ctx)), &out.FindCaseRequest{Source: source, CaseType: kind, Number: number, Year: int32(year)})
	if rpcerr.Hidden(err) {
		return nil, errors.Join(g.finish(ctx, id, "sent", 0), err)
	}
	if err != nil {
		return nil, errors.Join(g.finish(ctx, id, "failed", 0), err)
	}
	return r, g.finish(ctx, id, "sent", 1)
}

type row struct {
	id                           uuid.UUID
	matter                       *uuid.UUID
	source, court, words, reason string
}

// write puts it in the log, before anything leaves. Sent again after a crash it is
// the same entry, with one more try.
func (g *Gate) write(ctx context.Context, r row) error {
	state := "sending"
	if r.reason != "" {
		state = "held"
	}
	return g.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `UPDATE core.outside_searches SET state = 'sending', tries = tries + 1 WHERE firm_id = core.my_firm() AND id = $1 AND $2 = 'sending' AND state <> 'held' AND words = $3 AND source = $4 AND court = $5 AND matter_id IS NOT DISTINCT FROM $6`,
			r.id, state, r.words, r.source, r.court, r.matter)
		if err != nil || done.RowsAffected() == 1 {
			return err
		}
		done, err = tx.Exec(ctx, `INSERT INTO core.outside_searches (id, firm_id, matter_id, person_id, source, court, words, state, reason) VALUES ($1, core.my_firm(), $2, core.me(), $3, $4, $5, $6, $7) ON CONFLICT (firm_id, id) DO NOTHING`,
			r.id, r.matter, r.source, r.court, r.words, state, r.reason)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			if state == "held" {
				return nil // held back before, or sent before it could no longer be
			}
			return rpcerr.ErrInvalid
		}
		return activity.Note(ctx, tx, r.matter, "outside.search", map[string]any{"how": activity.Word(state)})
	})
}

func (g *Gate) finish(ctx context.Context, id uuid.UUID, state string, results int) error {
	// The search has left, so its end is written also when the lawyer has gone.
	return g.DB.Write(context.WithoutCancel(ctx), authz.From(ctx), func(tx pgx.Tx) error {
		_, err := tx.Exec(context.WithoutCancel(ctx), `UPDATE core.outside_searches SET state = $2, results = $3 WHERE firm_id = core.my_firm() AND id = $1`, id, state, results)
		return err
	})
}
