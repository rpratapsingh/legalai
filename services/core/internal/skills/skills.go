// Package skills keeps the instructions a person saves under a name, and hands one to the
// services that write answers when that person runs it. A skill shared with the firm is a
// copy in the firm library, under the same ID, and counts once a library approver said yes.
package skills

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/library"
)

const (
	Most       = 50 // that a person may keep
	MostName   = 80 // letters, as the table allows
	MostText   = 2000
	MostFormat = 12000
)

// Kind is what the firm library calls one.
const Kind = "skill"

type Skill struct {
	ID         uuid.UUID
	Name       string
	Text       string // what to do
	Format     string // a layout to follow, or empty
	FromMatter bool   // the format came from a file of a matter
	State      string // of the newest copy shared with the firm; empty when there is none
	Changed    bool   // since that copy was made
	Live       bool   // the firm can run an approved copy, this one or an earlier one
}

type body struct {
	Text   string `json:"text"`
	Format string `json:"format,omitempty"`
}

// List gives this person's own, by name. The row rules hide everybody else's.
func List(ctx context.Context, tx pgx.Tx) ([]Skill, error) {
	rows, err := tx.Query(ctx, `SELECT s.id, s.name, s.text, s.format, s.from_matter, coalesce(v.state, ''),
			coalesce((v.title, v.body->>'text', coalesce(v.body->>'format', '')) IS DISTINCT FROM (s.name, s.text, s.format), false) AND v.state IS NOT NULL,
			EXISTS (SELECT 1 FROM core.library_items i WHERE i.id = s.id AND i.live_version IS NOT NULL AND i.retired_at IS NULL)
		FROM core.skills s LEFT JOIN LATERAL (SELECT state, title, body FROM core.library_versions WHERE item_id = s.id AND made_by = s.person_id ORDER BY number DESC LIMIT 1) v ON true
		ORDER BY lower(s.name), s.id LIMIT $1`, Most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Skill])
}

// Shared is a skill the firm approved.
type Shared struct {
	ID          uuid.UUID
	Name, About string
	HasFormat   bool
}

const approved = ` FROM core.library_items i JOIN core.library_versions v ON v.item_id = i.id AND v.id = i.live_version
	WHERE i.kind = '` + Kind + `' AND i.retired_at IS NULL AND v.state = 'approved' `

// Approved gives what the firm approved, without what this person keeps a copy of.
func Approved(ctx context.Context, tx pgx.Tx) ([]Shared, error) {
	rows, err := tx.Query(ctx, `SELECT i.id, v.title, v.about, coalesce(v.body->>'format', '') <> ''`+approved+
		`AND NOT EXISTS (SELECT 1 FROM core.skills s WHERE s.id = i.id) ORDER BY lower(v.title), i.id LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Shared])
}

// Read gives one to run: the person's own first, or else the firm's.
func Read(ctx context.Context, tx pgx.Tx, id uuid.UUID) (s Skill, err error) {
	err = tx.QueryRow(ctx, `SELECT name, text, format FROM (
			SELECT name, text, format, 1 AS place FROM core.skills WHERE id = $1
			UNION ALL SELECT v.title, v.body->>'text', coalesce(v.body->>'format', ''), 2`+approved+`AND i.id = $1) x ORDER BY place LIMIT 1`, id).
		Scan(&s.Name, &s.Text, &s.Format)
	s.ID = id
	return s, err
}

// Save adds a skill or changes it. person is the one signed in.
func Save(ctx context.Context, tx pgx.Tx, person uuid.UUID, s Skill) error {
	// One at a time for each person, so two cannot both take the last place.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('skills' || $1::text, 0))`, person); err != nil {
		return err
	}
	done, err := tx.Exec(ctx, `UPDATE core.skills SET name = $2, text = $3, format = $4, from_matter = from_matter OR $5 WHERE id = $1`, s.ID, s.Name, s.Text, s.Format, s.FromMatter)
	if err != nil || done.RowsAffected() == 1 {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.skills`).Scan(&n); err != nil {
		return err
	}
	if n >= Most {
		return rpcerr.ErrInvalid
	}
	_, err = tx.Exec(ctx, `INSERT INTO core.skills (id, firm_id, person_id, name, text, format, from_matter) VALUES ($1, core.my_firm(), core.me(), $2, $3, $4, $5)`, s.ID, s.Name, s.Text, s.Format, s.FromMatter)
	return err
}

func Delete(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	done, err := tx.Exec(ctx, `DELETE FROM core.skills WHERE id = $1`, id)
	if err == nil && done.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

// Share suggests the skill as it is now for the firm library. What happens then is the
// library's business.
func Share(ctx context.Context, tx pgx.Tx, id, version uuid.UUID) error {
	v := library.Version{Item: id, ID: version, Kind: Kind}
	var b body
	if err := tx.QueryRow(ctx, `SELECT name, text, format, from_matter, NOT EXISTS (SELECT 1 FROM core.library_items WHERE id = $1) FROM core.skills WHERE id = $1`, id).
		Scan(&v.Title, &b.Text, &b.Format, &v.FromMatter, &v.New); err != nil {
		return err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	v.Body = raw
	return library.Suggest(ctx, tx, v)
}
