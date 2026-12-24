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

	"legalai.local/legalai/services/core/internal/people"
	"legalai.local/legalai/services/core/internal/signin"
)

func (s *server) GetSignIn(ctx context.Context, _ GetSignInRequestObject) (GetSignInResponseObject, error) {
	keys := []SyncKey{}
	if err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		found, err := people.Keys(ctx, tx) // refuses everyone but admins
		for _, k := range found {
			keys = append(keys, SyncKey{Id: k.ID, CreatedBy: k.CreatedBy, CreatedAt: k.CreatedAt, LastUsed: k.LastUsed})
		}
		return err
	}); err != nil {
		return nil, err
	}
	logins, err := list(ctx, s, func(row pgx.CollectableRow, l *FirmLogin) error { return row.Scan(&l.Domain, &l.Provider) }, `SELECT domain, provider FROM core.firm_logins ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	out := GetSignIn200JSONResponse{Keys: keys, Logins: logins, Ways: []FirmWay{}, Invitations: s.invite != nil}
	return out, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var err error
		if out.Password, out.PasswordCode, err = people.Rules(ctx, tx); err != nil {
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
	return SetPasswordCode204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return people.SetCode(ctx, tx, r.Body.On) })
}

// InvitePerson is logged before it is sent.
func (s *server) InvitePerson(ctx context.Context, r InvitePersonRequestObject) (InvitePersonResponseObject, error) {
	var email string
	var code bool
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var err error
		email, code, err = people.Invite(ctx, tx, r.PersonId)
		return err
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
	return AddSyncKey201JSONResponse(out), s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return people.AddKey(ctx, tx, out.Id, hash[:]) })
}

func (s *server) RevokeSyncKey(ctx context.Context, r RevokeSyncKeyRequestObject) (RevokeSyncKeyResponseObject, error) {
	return RevokeSyncKey204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return people.RevokeKey(ctx, tx, r.KeyId) })
}
