package outside

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"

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
		if c.Words == "" { // one word can still be a name, and the log must not hold it
			return c, nil
		}
		r, err := g.Files.SearchMatter(authz.Pass(ctx, who), &spb.SearchMatterRequest{MatterId: matter.String(), Query: c.Words, Limit: 50})
		if err != nil {
			return Cleaned{}, err
		}
		texts, fileNames := []string{}, []string{}
		for _, p := range r.Passages {
			texts = append(texts, p.Text)
			fileNames = append(fileNames, p.FileName) // written small, also when it holds a name
		}
		next := c.Take(FromFiles, Copied(c.Words, append(fileNames, texts...))).Take(Name, NamesIn(c.Words, texts))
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

// Send sends one search, or holds it back. Either way it is in the log first. The same
// ID is never sent twice: after a crash it is not known whether the words had left.
func (g *Gate) Send(ctx context.Context, search Search) (Result, error) {
	if before, err := g.earlier(ctx, search); before != nil || err != nil {
		return deref(before), err
	}
	allowed, err := g.Allowed(ctx, &search.Matter)
	if err != nil {
		return Result{}, err
	}
	c, err := g.Clean(ctx, search.Matter, search.Words)
	if err != nil {
		return Result{}, err
	}
	i := slices.IndexFunc(allowed, func(x *out.Source) bool { return x.Id == search.Source && x.Kind != "court" })
	entry := row{id: search.ID, matter: &search.Matter, source: search.Source, words: c.Marked}
	switch {
	case i < 0:
		entry.reason = NotAllowed
	case !c.Enough():
		entry.reason = Empty
	case len(c.Taken) > 0: // only a full stop or a sign that a search engine reads as a command may differ
		entry.reason = Named
	case search.Held == Points || search.Held == Unchecked:
		entry.reason = search.Held
	}
	if i >= 0 {
		entry.source = allowed[i].Name
		for _, court := range allowed[i].Courts {
			if court.Id == search.Court {
				entry.court = court.Name
			}
		}
	}
	fresh, err := g.write(ctx, entry)
	if err != nil {
		return Result{}, err
	}
	if !fresh { // the same step runs twice at once
		before, err := g.earlier(ctx, search)
		if before == nil && err == nil { // the ID belongs to another search
			err = rpcerr.ErrInvalid
		}
		return deref(before), err
	}
	if entry.reason != "" {
		return Result{State: "held", Reason: entry.reason, Clean: c.Words}, nil
	}
	r, err := g.Outbound.Search(authz.Pass(ctx, authz.From(ctx)), &out.SearchRequest{Source: search.Source, Court: search.Court, Words: c.Words})
	if err != nil {
		g.end(ctx, search.ID, "failed", 0)
		return Result{State: "failed"}, nil
	}
	g.end(ctx, search.ID, "sent", len(r.Leads))
	return Result{State: "sent", Leads: r.Leads}, nil
}

func deref(r *Result) Result {
	if r == nil {
		return Result{}
	}
	return *r
}

// earlier tells what became of a search that is in the log already. One that was let
// through and whose answer did not arrive counts as failed: its words may have left.
func (g *Gate) earlier(ctx context.Context, s Search) (*Result, error) {
	var state, reason string
	err := g.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT state, reason FROM core.outside_searches WHERE firm_id = core.my_firm() AND person_id = core.me() AND id = $1 AND matter_id = $2`, s.ID, s.Matter).Scan(&state, &reason)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if state == "held" {
		return &Result{State: state, Reason: reason}, nil
	}
	return &Result{State: "failed"}, nil
}

// end writes how a search ended. It has left by then, so what came back is shown also
// when this fails; the log then keeps saying "being sent".
func (g *Gate) end(ctx context.Context, id uuid.UUID, state string, results int) {
	if err := g.finish(ctx, id, state, results); err != nil {
		slog.ErrorContext(ctx, "the end of an outside search is not in the log", "id", id)
	}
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
	if _, err := g.write(ctx, row{id: id, source: allowed[i].Name, words: kind + " " + number + "/" + strconv.Itoa(year)}); err != nil {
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

// write puts it in the log, before anything leaves. It says whether the entry is new.
func (g *Gate) write(ctx context.Context, r row) (fresh bool, err error) {
	state := "sending"
	if r.reason != "" {
		state = "held"
	}
	err = g.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `INSERT INTO core.outside_searches (id, firm_id, matter_id, person_id, source, court, words, state, reason) VALUES ($1, core.my_firm(), $2, core.me(), $3, $4, $5, $6, $7) ON CONFLICT (firm_id, id) DO NOTHING`,
			r.id, r.matter, r.source, r.court, r.words, state, r.reason)
		if err != nil || done.RowsAffected() == 0 {
			return err
		}
		fresh = true
		return activity.Note(ctx, tx, r.matter, "outside.search", map[string]any{"how": activity.Word(state)})
	})
	return fresh, err
}

func (g *Gate) finish(ctx context.Context, id uuid.UUID, state string, results int) error {
	// The search has left, so its end is written also when the lawyer has gone.
	return g.DB.Write(context.WithoutCancel(ctx), authz.From(ctx), func(tx pgx.Tx) error {
		_, err := tx.Exec(context.WithoutCancel(ctx), `UPDATE core.outside_searches SET state = $2, results = $3 WHERE firm_id = core.my_firm() AND id = $1`, id, state, results)
		return err
	})
}
