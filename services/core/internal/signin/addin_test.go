package signin

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/pace"
	"legalai.local/legalai/services/core/migrations"
)

func TestTheAddinsKey(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.New(t, "app_core", migrations.FS)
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
	firm, asha, rita := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email,is_reviewer) VALUES ($1,$3,'a@f.test',false),($2,$3,'r@f.test',true)", asha, rita, firm)
	session := func(who uuid.UUID) string {
		s := random()
		sql("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ($1,$2,$3)", digest(s), firm, who)
		return s
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	h := &Handler{db: db, key: key, pace: pace.New(0)}
	send := func(do http.HandlerFunc, method, path, cookie, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		do(w, r)
		return w
	}
	start := func(cookie string, want int) string {
		t.Helper()
		w := send(h.StartAddin, "POST", "/v1/auth/addin", cookie, "")
		var got struct{ Key string }
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if w.Code != want || (want == 200) != (len(got.Key) == 43) {
			t.Fatalf("a key: %d %s", w.Code, w.Body)
		}
		return got.Key
	}
	check := func(what string, want int, method, path, cookie, bearer string) {
		t.Helper()
		w := send(h.Check, method, "/internal/session"+path, cookie, bearer)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", what, w.Code, want)
		}
		if who, err := authz.Verify(pub, w.Header().Get(authz.Header)); (want == 200) != (err == nil) || err == nil && (who.PersonID() != asha || who.FirmID() != firm) {
			t.Errorf("%s: the identity is %v, %v", what, who, err)
		}
	}
	start("", 401)
	start("nonsense", 401)
	start(session(rita), 401) // our own reviewers have no matters
	mine := session(asha)
	k := start(mine, 200)
	id := uuid.NewString()
	matters := "/api/core/v1/matters"
	check("the panel's matters", 200, "GET", matters, "", k)
	check("a review", 200, "GET", "/api/agents/v1/contract-reviews/"+id+"/word", "", k)
	check("a decision", 200, "PUT", "/api/agents/v1/contract-rules/"+id+"/edit", "", k)
	for _, no := range [][2]string{{"POST", matters}, {"GET", "/api/core/v1/me"}, {"GET", "/api/core/v1/matters/" + id}, {"GET", "/api/core/v1/activity"}, {"GET", "/api/core/v1/people"}, {"GET", "/api/agents/v1/contract-reviews/" + id}, {"DELETE", "/api/agents/v1/contract-reviews/" + id + "/word"},
		{"GET", matters + "/"}, {"GET", "/x" + matters}, {"GET", matters + "/../activity"}, {"GET", "/api/research/v1/matters/" + id + "/threads"}, {"POST", "/api/core/v1/matters/" + id + "/documents"}} {
		check("beyond the panel: "+no[0]+" "+no[1], 401, no[0], no[1], "", k)
		check("a cookie does not widen it: "+no[1], 401, no[0], no[1], mine, k)
	}
	check("the session itself opens everything still", 200, "GET", "/api/core/v1/activity", mine, "")
	check("a session is no key", 401, "GET", matters, "", mine)
	check("a key is no session", 401, "GET", matters, k, "")
	check("a made-up key", 401, "GET", matters, "", random())

	other := start(mine, 200)
	if w := send(h.EndAddin, "POST", "/v1/auth/addin/end", "", other); w.Code != 204 {
		t.Errorf("ending a key: %d", w.Code)
	}
	check("a key that was ended", 401, "GET", matters, "", other)
	check("the other key stays", 200, "GET", matters, "", k)
	sql("UPDATE core.sessions SET last_seen=now()-interval '61 minutes'")
	check("after an idle hour", 401, "GET", matters, "", k)
	sql("UPDATE core.sessions SET last_seen=now()-interval '30 minutes'")
	check("in use", 200, "GET", matters, "", k)
	var fresh bool
	if err := admin.QueryRow(ctx, "SELECT last_seen > now()-interval '1 minute' FROM core.sessions WHERE token_hash=$1", digest(mine)).Scan(&fresh); err != nil || !fresh {
		t.Errorf("using the panel counts as using the session: %v %v", fresh, err)
	}
	for range 25 {
		start(mine, 200)
	}
	var n int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM core.addin_keys").Scan(&n); err != nil || n != 20 {
		t.Errorf("%d keys, %v", n, err)
	}
	k = start(mine, 200)
	sql("UPDATE core.people SET active=false WHERE id=$1", asha)
	check("after being deactivated", 401, "GET", matters, "", k)
	sql("UPDATE core.people SET active=true WHERE id=$1", asha)
	send(h.Logout, "POST", "/v1/auth/logout", mine, "")
	check("after signing out in the browser", 401, "GET", matters, "", k)
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM core.addin_keys").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d keys outlive their session, %v", n, err)
	}
}
