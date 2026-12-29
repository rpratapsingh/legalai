package api

import (
	"context"
	"crypto/ed25519"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

func TestADateSaysWhatItIsAbout(t *testing.T) {
	for sentence, want := range map[string]Topic{
		"Paid Rs. 4,86,000 on 20 January 2025.":                    Payment,
		"The matter is listed for hearing on 3 March 2027.":        Hearing,
		"A legal notice was sent on 4 May 2024.":                   Notice,
		"Forty seals were delivered on 2 September 2026.":          Delivery,
		"The supply agreement was signed on 1 April 2024.":         Agreement,
		"The mill shut on 9 June 2023.":                            Other,
		"Pay within fifteen days of the notice, or a suit follows": Payment, // the first that fits
	} {
		if got := topicOf(sentence); got != want {
			t.Errorf("%q: %s, want %s", sentence, got, want)
		}
	}
}

func TestALawyerAddsADateOfTheirOwn(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	sql := func(q string, a ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	firm, client, matter := uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	pub, key, _ := ed25519.GenerateKey(nil)
	srv := httptest.NewServer(New(Needs{DB: db, Core: core{}, Jobs: &log{}, Key: pub}))
	t.Cleanup(srv.Close)
	call := func(who uuid.UUID, want int, method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		token, _ := authz.Issue(key, firm, who, time.Now())
		r.Header.Set(authz.Header, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Errorf("%s %s answered %d, want %d: %s", method, path, res.StatusCode, want, b)
		}
		return string(b)
	}
	base, id := "/matters/"+matter.String(), uuid.NewString()
	add := `{"id":"` + id + `","day":"2027-03-03","sentence":"Hearing fixed by the court for arguments."}`
	call(viewer, 404, "POST", base+"/added-dates", add)
	call(stranger, 404, "POST", base+"/added-dates", add)
	call(owner, 400, "POST", base+"/added-dates", `{"id":"`+id+`","day":"3 March","sentence":"x"}`)
	call(owner, 400, "POST", base+"/added-dates", `{"id":"`+id+`","day":"2027-03-03","sentence":"   "}`)
	call(owner, 204, "POST", base+"/added-dates", add)
	call(owner, 204, "POST", base+"/added-dates", add) // once
	sql(`INSERT INTO agents.dates (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,day,no_year,written,sentence) VALUES ($1,$2,$3,$4,'a.pdf',$4,1,0,'2025-01-20',false,'20 January 2025','Paid Rs. 4,86,000 on 20 January 2025.')`, uuid.New(), firm, matter, uuid.New())
	got := call(owner, 200, "GET", base+"/dates", "")
	if strings.Count(got, `"Hearing fixed`) != 1 || !strings.Contains(got, `"mine":true`) || !strings.Contains(got, `"topic":"hearing"`) || !strings.Contains(got, `"topic":"payment"`) {
		t.Errorf("owner sees %s", got)
	}
	if got := call(viewer, 200, "GET", base+"/dates", ""); !strings.Contains(got, `"mine":false`) {
		t.Errorf("viewer sees %s", got)
	}
	call(stranger, 404, "GET", base+"/dates", "")
	call(viewer, 404, "DELETE", "/added-dates/"+id, "")
	call(stranger, 404, "DELETE", "/added-dates/"+id, "")
	call(owner, 204, "DELETE", "/added-dates/"+id, "")
	call(owner, 404, "DELETE", "/added-dates/"+id, "")
}
