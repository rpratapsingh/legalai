package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/preferences"
)

func (s *server) ListPreferences(ctx context.Context, _ ListPreferencesRequestObject) (ListPreferencesResponseObject, error) {
	out := PreferenceList{Preferences: []Preference{}, Most: preferences.Most}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		all, err := preferences.List(ctx, tx)
		for _, p := range all {
			out.Preferences = append(out.Preferences, Preference{Id: p.ID, Text: p.Text})
		}
		return err
	})
	return ListPreferences200JSONResponse(out), err
}

func (s *server) AddPreference(ctx context.Context, r AddPreferenceRequestObject) (AddPreferenceResponseObject, error) {
	text, err := clean(&r.Body.Text, 200, true)
	if err != nil || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	me := who(ctx)
	return AddPreference204Response{}, s.db.Write(ctx, me, func(tx pgx.Tx) error {
		// One at a time for each person, so two cannot both take the last place.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('preferences'||$1::text, 0))`, me.PersonID()); err != nil {
			return err
		}
		all, err := preferences.List(ctx, tx)
		if err != nil {
			return err
		}
		for _, p := range all {
			if p.ID == r.Body.Id {
				return nil // the same request again
			}
		}
		if len(all) >= preferences.Most {
			return errInvalid
		}
		_, err = tx.Exec(ctx, `INSERT INTO core.preferences (id,firm_id,person_id,text) VALUES ($1,$2,$3,$4)`, r.Body.Id, me.FirmID(), me.PersonID(), text)
		return err
	})
}

func (s *server) DeletePreference(ctx context.Context, r DeletePreferenceRequestObject) (DeletePreferenceResponseObject, error) {
	return DeletePreference204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `DELETE FROM core.preferences WHERE id=$1`, r.PreferenceId)
		if err == nil && done.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return err
	})
}
