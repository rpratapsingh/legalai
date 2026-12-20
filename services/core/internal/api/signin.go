package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	return GetSignIn200JSONResponse{Keys: keys, Logins: logins}, err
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
