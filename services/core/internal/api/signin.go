package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/signin"
)

func (s *server) GetSignIn(ctx context.Context, _ GetSignInRequestObject) (GetSignInResponseObject, error) {
	keys, err := list(ctx, s, func(row pgx.CollectableRow, k *SyncKey) error {
		return row.Scan(&k.Id, &k.CreatedBy, &k.CreatedAt, &k.LastUsed)
	},
		`SELECT id, created_by, created_at, last_used FROM core.list_sync_keys()`) // refuses everyone but admins
	if err != nil {
		return nil, err
	}
	logins, err := list(ctx, s, func(row pgx.CollectableRow, l *FirmLogin) error { return row.Scan(&l.Domain, &l.Provider) }, `SELECT domain, provider FROM core.firm_logins ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	out := GetSignIn200JSONResponse{Keys: keys, Logins: logins, Ways: []FirmWay{}, Invitations: s.invite != nil}
	return out, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT password, code FROM core.password_rules()`).Scan(&out.Password, &out.PasswordCode); err != nil {
			return err
		}
		if slices.ContainsFunc(logins, func(l FirmLogin) bool { return l.Provider != signin.Main }) {
			return nil // a firm's own login comes before all others
		}
		rows, err := tx.Query(ctx, `SELECT way, proof FROM core.firm_ways ORDER BY way, proof`)
		if err != nil {
			return err
		}
		out.Ways, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (w FirmWay, err error) { return w, row.Scan(&w.Way, &w.Proof) })
		return err
	})
}

func (s *server) SetPasswordCode(ctx context.Context, r SetPasswordCodeRequestObject) (SetPasswordCodeResponseObject, error) {
	return SetPasswordCode204Response{}, s.change(ctx, `SELECT core.set_password_code($1)`, r.Body.On)
}

// InvitePerson is logged before it is sent.
func (s *server) InvitePerson(ctx context.Context, r InvitePersonRequestObject) (InvitePersonResponseObject, error) {
	var email string
	var code bool
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT address, code FROM core.invite($1)`, r.PersonId).Scan(&email, &code)
	}); err != nil {
		return nil, err
	}
	if s.invite == nil {
		return nil, errInvalid
	}
	err := s.invite.Invite(ctx, email, code, r.Body.StartOver)
	if errors.Is(err, signin.ErrHasPassword) {
		return InvitePerson409Response{}, nil
	}
	return InvitePerson204Response{}, err
}

// AddSyncKey is the only moment the key exists outside the firm's directory.
func (s *server) AddSyncKey(ctx context.Context, _ AddSyncKeyRequestObject) (AddSyncKeyResponseObject, error) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails; the runtime stops the program instead
	out := NewSyncKey{Id: uuid.Must(uuid.NewV7()), Key: "legalai_sync_" + base64.RawURLEncoding.EncodeToString(raw)}
	hash := sha256.Sum256([]byte(out.Key))
	return AddSyncKey201JSONResponse(out), s.change(ctx, `SELECT core.add_sync_key($1,$2)`, out.Id, hash[:])
}

func (s *server) RevokeSyncKey(ctx context.Context, r RevokeSyncKeyRequestObject) (RevokeSyncKeyResponseObject, error) {
	return RevokeSyncKey204Response{}, s.change(ctx, `SELECT core.revoke_sync_key($1)`, r.KeyId)
}
