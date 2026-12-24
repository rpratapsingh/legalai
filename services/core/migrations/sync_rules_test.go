package migrations_test

import (
	"context"
	"crypto/sha256"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// User sync runs in Go now, as core_sync. Whatever core sends, it acts only with
// a real key of the firm, and only as user sync does.
func TestUserSyncNeedsARealKeyAndDoesOnlyWhatSyncDoes(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	f := w.boss.FirmID()
	key := sha256.Sum256([]byte("an invented key"))
	revoked := sha256.Sum256([]byte("an old key"))
	w.setupSQL("INSERT INTO core.sync_keys (id,firm_id,hash,created_by) VALUES ($1,$2,$3,$4)", uuid.New(), f, key[:], w.boss.PersonID())
	w.setupSQL("INSERT INTO core.sync_keys (id,firm_id,hash,created_by,revoked_at) VALUES ($1,$2,$3,$4,now())", uuid.New(), f, revoked[:], w.boss.PersonID())
	synced, own := uuid.New(), uuid.New()
	w.setupSQL("INSERT INTO core.groups (id,firm_id,name,synced) VALUES ($1,$2,'From the directory',true),($3,$2,'The firm''s own',false)", synced, f, own)
	reviewer := uuid.New()
	w.setupSQL("INSERT INTO core.people (id,firm_id,email,is_reviewer) VALUES ($1,$2,'reviewer@example.test',true)", reviewer, f)

	// as runs q as core_sync: with the key, through core.sync_firm, or with only
	// the settings core could make up itself.
	as := func(hash []byte, real bool, q string, a ...any) (int64, error) {
		var n int64
		err := w.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
			if real {
				if _, err := tx.Exec(ctx, "SELECT core.sync_firm($1)", hash); err != nil {
					return err
				}
			} else if _, err := tx.Exec(ctx, "SELECT set_config('app.firm_id',$1,true), set_config('app.person_id',$2,true), set_config('app.sync_key',encode($3::bytea,'hex'),true)",
				f.String(), w.boss.PersonID().String(), hash); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE core_sync"); err != nil {
				return err
			}
			done, err := tx.Exec(ctx, q, a...)
			n = done.RowsAffected()
			return err
		})
		return n, err
	}
	join := "INSERT INTO core.group_members (firm_id,group_id,person_id) VALUES ($1,$2,$3)"

	// With the real key, user sync works.
	if _, err := as(key[:], true, join, f, synced, w.asha.PersonID()); err != nil {
		t.Fatalf("user sync could not add someone to its group: %v", err)
	}
	// Without it, nothing: a made-up key, a revoked one, or none.
	made := sha256.Sum256([]byte("made up"))
	for name, hash := range map[string][]byte{"a made-up key": made[:], "a revoked key": revoked[:], "no key": nil} {
		if n, err := as(hash, false, "SELECT id FROM core.people"); err == nil && n > 0 {
			t.Errorf("with %s, core_sync read %d people", name, n)
		}
		if _, err := as(hash, false, join, f, synced, w.bilal.PersonID()); err == nil {
			t.Errorf("with %s, core_sync changed a directory group", name)
		}
	}
	if _, err := as(revoked[:], true, "SELECT 1"); err == nil {
		t.Error("core.sync_firm took a revoked key")
	}

	// Even with the key, only what user sync does.
	for name, q := range map[string]string{
		"make an admin":                  "UPDATE core.people SET is_admin = true WHERE id = '" + w.asha.PersonID().String() + "'",
		"change one of our reviewers":    "UPDATE core.people SET name = 'x' WHERE id = '" + reviewer.String() + "'",
		"put a reviewer in a group":      "INSERT INTO core.group_members (firm_id,group_id,person_id) VALUES ('" + f.String() + "','" + synced.String() + "','" + reviewer.String() + "')",
		"change the firm's own group":    "INSERT INTO core.group_members (firm_id,group_id,person_id) VALUES ('" + f.String() + "','" + own.String() + "','" + w.bilal.PersonID().String() + "')",
		"rename the firm's own group":    "UPDATE core.groups SET name = 'x' WHERE id = '" + own.String() + "'",
		"change someone of another firm": "UPDATE core.people SET name = 'x' WHERE id = '" + w.outsider.PersonID().String() + "'",
		"read a matter":                  "SELECT name FROM core.matters",
		"read the keys":                  "SELECT hash FROM core.sync_keys",
		"put up a wall":                  "INSERT INTO core.ethical_walls (firm_id,person_id,client_id,reason,created_by) VALUES ('" + f.String() + "','" + w.bilal.PersonID().String() + "','" + w.client.String() + "','x','" + w.boss.PersonID().String() + "')",
	} {
		if n, err := as(key[:], true, q); err == nil && n > 0 {
			t.Errorf("with the key, core_sync could %s", name)
		}
	}
	// And core itself, with the key's setting but not as core_sync, still may not
	// change the directory's groups.
	err := w.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT core.sync_firm($1)", key[:]); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, join, f, synced, w.bilal.PersonID())
		return err
	})
	if err == nil {
		t.Error("core changed a directory group without being user sync")
	}
}
