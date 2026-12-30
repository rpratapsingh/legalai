package api

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"legalai.local/legalai/services/core/internal/library"
)

// libraryBody is what one version holds. Its kind says which part is used.
type libraryBody struct {
	Sections []LibrarySection `json:"sections,omitempty"`
	Text     string           `json:"text,omitempty"`
	Format   string           `json:"format,omitempty"` // of a skill
	Rules    []LibraryRule    `json:"rules,omitempty"`
}

const (
	mostSections = 60
	mostRules    = 60
	mostText     = 200000 // letters in one item
)

// words tidies a text that may hold line breaks.
func words(s *string, most int, required bool) error {
	*s = strings.TrimSpace(strings.ReplaceAll(*s, "\r\n", "\n"))
	if utf8.RuneCountInString(*s) > most || required && *s == "" || !utf8.ValidString(*s) {
		return errInvalid
	}
	for _, r := range *s {
		if r < ' ' && r != '\n' && r != '\t' {
			return errInvalid // a Word file cannot hold it, and nobody typed it
		}
	}
	return nil
}

// gaps checks that each [[gap]] is closed and says what belongs there.
func gaps(s string) error {
	for {
		open, close := strings.Index(s, "[["), strings.Index(s, "]]")
		if open < 0 && close < 0 {
			return nil
		}
		if open < 0 || close < open+2 || strings.TrimSpace(s[open+2:close]) == "" || close-open > 400 || strings.ContainsAny(s[open+2:close], "[]\n") {
			return errInvalid
		}
		s = s[close+2:]
	}
}

func checkLibrary(b *NewLibraryItem) (raw []byte, err error) {
	if err := words(&b.Title, 200, true); err != nil || strings.Contains(b.Title, "\n") {
		return nil, errInvalid
	}
	if err := words(&b.About, 1000, false); err != nil {
		return nil, err
	}
	var out libraryBody
	if b.Sections != nil {
		out.Sections = *b.Sections
	}
	if b.Rules != nil {
		out.Rules = *b.Rules
	}
	if b.Text != nil {
		out.Text = *b.Text
	}
	if b.Format != nil {
		out.Format = *b.Format
	}
	only := map[LibraryKind]bool{
		LibrarySkill:    len(out.Sections) == 0 && len(out.Rules) == 0,
		LibraryTemplate: len(out.Sections) > 0 && len(out.Sections) <= mostSections && out.Text == "" && len(out.Rules) == 0,
		LibraryClause:   out.Text != "" && len(out.Sections) == 0 && len(out.Rules) == 0,
		LibraryPlaybook: len(out.Rules) > 0 && len(out.Rules) <= mostRules && out.Text == "" && len(out.Sections) == 0,
	}
	if !only[b.Kind] || out.Format != "" && b.Kind != LibrarySkill {
		return nil, errInvalid
	}
	if b.Kind == LibrarySkill {
		if err := skillWords(&b.Title, &out.Text, &out.Format); err != nil {
			return nil, err
		}
	}
	if b.Kind == LibraryClause {
		if err := words(&out.Text, 20000, true); err != nil || gaps(out.Text) != nil {
			return nil, errInvalid
		}
	}
	for i := range out.Sections {
		s := &out.Sections[i]
		if words(&s.Heading, 200, true) != nil || strings.Contains(s.Heading, "\n") || words(&s.Text, 20000, true) != nil || gaps(s.Text) != nil || gaps(s.Heading) != nil {
			return nil, errInvalid
		}
	}
	for i := range out.Rules {
		r := &out.Rules[i]
		if words(&r.Topic, 120, true) != nil || strings.Contains(r.Topic, "\n") || words(&r.Position, 2000, true) != nil || words(&r.Fallback, 2000, false) != nil || words(&r.Never, 2000, false) != nil || words(&r.Clause, 5000, false) != nil {
			return nil, errInvalid
		}
		if r.Required && r.Clause == "" {
			return nil, errInvalid // without wording there is nothing to add when it is missing
		}
	}
	if raw, err = json.Marshal(out); err != nil || len(raw) > 4*mostText {
		return nil, errInvalid
	}
	return raw, nil
}

func (s *server) suggest(ctx context.Context, b *NewLibraryItem, isNew bool) error {
	if b.Id == uuid.Nil || b.VersionId == uuid.Nil {
		return errInvalid
	}
	raw, err := checkLibrary(b)
	if err != nil {
		return err
	}
	v := library.Version{Item: b.Id, ID: b.VersionId, Kind: string(b.Kind), Title: b.Title, About: b.About, Body: raw, FromMatter: b.FromMatter, New: isNew}
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return library.Suggest(ctx, tx, v) })
}

func (s *server) AddLibraryItem(ctx context.Context, r AddLibraryItemRequestObject) (AddLibraryItemResponseObject, error) {
	return AddLibraryItem204Response{}, s.suggest(ctx, r.Body, true)
}

func (s *server) AddLibraryVersion(ctx context.Context, r AddLibraryVersionRequestObject) (AddLibraryVersionResponseObject, error) {
	if r.Body.Id != r.ItemId {
		return nil, errInvalid
	}
	return AddLibraryVersion204Response{}, s.suggest(ctx, r.Body, false)
}

// ListLibrary shows each item as its approved version describes it, or as the
// newest suggestion this person may see. The row rules decide which those are.
func (s *server) ListLibrary(ctx context.Context, _ ListLibraryRequestObject) (ListLibraryResponseObject, error) {
	out, err := list(ctx, s, func(row pgx.CollectableRow, l *LibraryLine) error {
		var day *time.Time
		if err := row.Scan(&l.Id, &l.Kind, &l.Title, &l.About, &l.Live, &l.Number, &l.Retired, &day, &l.Owner, &l.Waiting, &l.Mine); err != nil {
			return err
		}
		l.ReviewBy = dayOf(day)
		return nil
	}, `SELECT i.id, i.kind, v.title, v.about, i.live_version IS NOT NULL, CASE WHEN i.live_version IS NOT NULL THEN v.number END, i.retired_at IS NOT NULL, v.review_by, coalesce(nullif(u.name,''), u.email),
			w.n, w.n > 0 AND w.mine
		FROM core.library_items i JOIN core.people u ON u.firm_id=i.firm_id AND u.id=i.owner_id
		JOIN LATERAL (SELECT * FROM core.library_versions x WHERE x.item_id=i.id ORDER BY x.id=i.live_version DESC NULLS LAST, x.number DESC LIMIT 1) v ON true
		CROSS JOIN LATERAL (SELECT count(*) AS n, coalesce(bool_and(x.made_by=core.me()), false) AS mine FROM core.library_versions x WHERE x.item_id=i.id AND x.state='suggested') w
		WHERE i.live_version IS NOT NULL OR w.n > 0 OR v.made_by=core.me() ORDER BY i.retired_at IS NOT NULL, lower(v.title), i.id LIMIT 1000`)
	return ListLibrary200JSONResponse{Items: out}, err
}

func dayOf(t *time.Time) *openapi_types.Date {
	if t == nil {
		return nil
	}
	return &openapi_types.Date{Time: *t}
}

func (s *server) GetLibraryItem(ctx context.Context, r GetLibraryItemRequestObject) (GetLibraryItemResponseObject, error) {
	out := LibraryItem{Id: r.ItemId}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT i.kind, i.owner_id, coalesce(nullif(u.name,''), u.email), i.live_version, i.retired_at IS NOT NULL FROM core.library_items i JOIN core.people u ON u.firm_id=i.firm_id AND u.id=i.owner_id WHERE i.id=$1`, r.ItemId).
			Scan(&out.Kind, &out.OwnerId, &out.Owner, &out.LiveVersion, &out.Retired); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT v.id, v.number, v.title, v.about, v.state, v.from_matter, coalesce(nullif(m.name,''), m.email), v.made_at, v.made_by=core.me(), coalesce(nullif(d.name,''), d.email), v.decided_at, v.note, v.review_by, v.body
			FROM core.library_versions v JOIN core.people m ON m.firm_id=v.firm_id AND m.id=v.made_by LEFT JOIN core.people d ON d.firm_id=v.firm_id AND d.id=v.decided_by WHERE v.item_id=$1 ORDER BY v.number DESC LIMIT 200`, r.ItemId)
		if err != nil {
			return err
		}
		out.Versions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (v LibraryVersion, err error) {
			var day *time.Time
			var b libraryBody
			if err := row.Scan(&v.Id, &v.Number, &v.Title, &v.About, &v.State, &v.FromMatter, &v.MadeBy, &v.MadeAt, &v.Mine, &v.DecidedBy, &v.DecidedAt, &v.Note, &day, &b); err != nil {
				return v, err
			}
			v.ReviewBy, v.Text, v.Sections, v.Rules = dayOf(day), b.Text, append([]LibrarySection{}, b.Sections...), append([]LibraryRule{}, b.Rules...)
			if b.Format != "" {
				v.Format = &b.Format
			}
			return v, nil
		})
		return err
	})
	return GetLibraryItem200JSONResponse(out), err
}

func (s *server) WithdrawLibraryVersion(ctx context.Context, r WithdrawLibraryVersionRequestObject) (WithdrawLibraryVersionResponseObject, error) {
	return WithdrawLibraryVersion204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return library.Withdraw(ctx, tx, r.VersionId) })
}

func (s *server) DecideLibraryVersion(ctx context.Context, r DecideLibraryVersionRequestObject) (DecideLibraryVersionResponseObject, error) {
	b := r.Body
	if words(&b.Note, 1000, false) != nil || b.Approve && b.ReviewBy == nil {
		return nil, errInvalid
	}
	var day *time.Time
	if b.ReviewBy != nil {
		day = &b.ReviewBy.Time
	}
	today := time.Now().In(india)
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	return DecideLibraryVersion204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return library.Decide(ctx, tx, r.VersionId, b.Approve, b.Note, day, today)
	})
}

func (s *server) RetireLibraryItem(ctx context.Context, r RetireLibraryItemRequestObject) (RetireLibraryItemResponseObject, error) {
	return RetireLibraryItem204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return library.Retire(ctx, tx, r.ItemId, r.Body.Retired) })
}

func (s *server) SetLibraryOwner(ctx context.Context, r SetLibraryOwnerRequestObject) (SetLibraryOwnerResponseObject, error) {
	return SetLibraryOwner204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return library.SetOwner(ctx, tx, r.ItemId, r.Body.PersonId) })
}

func (s *server) SetLibraryApprover(ctx context.Context, r SetLibraryApproverRequestObject) (SetLibraryApproverResponseObject, error) {
	return SetLibraryApprover204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return library.SetApprover(ctx, tx, r.PersonId, r.Body.Approver) })
}
