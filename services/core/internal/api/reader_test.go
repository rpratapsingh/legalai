package api

import (
	"context"
	"crypto/ed25519"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/outside"
	"legalai.local/legalai/services/core/migrations"
)

// A reader that lags: lists may come from it, so a person just walled off may
// still see a matter's name in a list. Opening the matter, its files or anything
// else in it asks the main database, so they never get in.
func TestALaggingReaderNeverOpensAWalledMatter(t *testing.T) {
	ctx := context.Background()
	writerAdmin, writer := testdb.New(t, "app_core", migrations.FS)
	readerAdmin, reader := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, writer, reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	firm, asha, vera, boss, client, matter, file := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	var conns []*pgx.Conn
	for _, at := range []string{writerAdmin, readerAdmin} {
		c, err := pgx.Connect(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close(ctx) })
		conns = append(conns, c)
	}
	both := func(q string, a ...any) {
		t.Helper()
		for _, c := range conns {
			if _, err := c.Exec(ctx, q, a...); err != nil {
				t.Fatal(err)
			}
		}
	}
	both("INSERT INTO core.firms VALUES ($1,'F')", firm)
	both("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$4,'asha@f.test','Asha',false),($2,$4,'vera@f.test','Vera',false),($3,$4,'boss@f.test','Boss',true)", asha, vera, boss, firm)
	both("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'Client',$3)", client, firm, asha)
	both("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Walled matter','litigation')", matter, firm, client)
	both("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, asha, vera)
	both("INSERT INTO core.files (id,firm_id,matter_id,name,bytes,status,uploaded_by) VALUES ($1,$2,$3,'secret.pdf',10,'ready',$4)", file, firm, matter, asha)
	// The wall reaches the main database; the reader has not caught up.
	if _, err := conns[0].Exec(ctx, "INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'a conflict',$4)", firm, vera, matter, boss); err != nil {
		t.Fatal(err)
	}

	pub, key, _ := ed25519.GenerateKey(nil)
	store := &fakes{}
	h := New(db, store, store, nil, nil, nil, nil, &outside.Gate{DB: db}, nil, pub)
	call := func(method, path string) (int, string) {
		r := httptest.NewRequest(method, "/v1"+path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		token, _ := authz.Issue(key, firm, vera, time.Now())
		r.Header.Set(authz.Header, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := call("GET", "/matters"); code != 200 || !strings.Contains(body, "Walled matter") {
		t.Errorf("the list did not come from the lagging reader: %d %s", code, body)
	}
	m := "/matters/" + matter.String()
	for _, c := range []struct{ method, path string }{
		{"GET", m}, {"GET", m + "/files"}, {"GET", m + "/folders"}, {"GET", m + "/trash"}, {"GET", m + "/access"},
		{"POST", m + "/files/" + file.String() + "/link"},
	} {
		if code, body := call(c.method, c.path); code != 404 || strings.Contains(body, "secret.pdf") || strings.Contains(body, "Asha") {
			t.Errorf("%s %s answered %d %s, want not found", c.method, c.path, code, body)
		}
	}
}
