package signin

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/pace"
	"legalai.local/legalai/services/core/migrations"
)

// A session that is not there signs the person out. A database that is not
// answering must not, or a short outage would send everyone to the sign-in page.
func TestAnOutageIsNotASignOut(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	firm, asha, session := uuid.New(), uuid.New(), random()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO core.firms VALUES ($1,'F')", []any{firm}},
		{"INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'a@f.test')", []any{asha, firm}},
		{"INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ($1,$2,$3)", []any{digest(session), firm, asha}},
	} {
		if _, err := admin.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	_, key, _ := ed25519.GenerateKey(nil)
	h := &Handler{db: db, key: key, pace: pace.New(0)}
	check := func(cookie string) int {
		r := httptest.NewRequest("GET", "/internal/session/v1/me", nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		w := httptest.NewRecorder()
		h.Check(w, r)
		return w.Code
	}
	if got := check(session); got != http.StatusOK {
		t.Fatalf("a good session: %d", got)
	}
	if got := check(random()); got != http.StatusUnauthorized {
		t.Errorf("an unknown session: %d, want 401", got)
	}
	db.Close() // the database stops answering
	if got := check(session); got != http.StatusServiceUnavailable {
		t.Errorf("during an outage: %d, want 503", got)
	}
}
