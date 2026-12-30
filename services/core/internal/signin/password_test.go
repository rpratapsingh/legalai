package signin

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/oidcstandin"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

func TestOnlyAPasswordCanBeChanged(t *testing.T) {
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
	firm := func(name string) uuid.UUID { // its person's session is the firm's name
		id, person := uuid.New(), uuid.New()
		sql("INSERT INTO core.firms VALUES ($1,$2)", id, name)
		sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,$3)", person, id, "a@"+name+".test")
		sql("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ($1,$2,$3)", digest(name), id, person)
		return id
	}
	firm("plain")
	coded, owned, closed := firm("coded"), firm("owned"), firm("closed")
	sql("UPDATE core.firms SET password_code=true WHERE id=$1", coded)
	sql("UPDATE core.firms SET password_login=false WHERE id=$1", closed)
	sql("INSERT INTO core.firm_logins VALUES ('owned.test',$1,'theirs')", owned)

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	provider := func(name, page string) Provider {
		l := &oidcstandin.Login{Title: name, URL: srv.URL + "/" + name, Issuer: srv.URL + "/" + name, ClientID: "x", Fields: []string{"email"}}
		mux.Handle("/"+name+"/", http.StripPrefix("/"+name, l.Handler()))
		return Provider{Name: name, Issuer: srv.URL + "/" + name, ClientID: "x", PasswordPath: page}
	}
	_, key, _ := ed25519.GenerateKey(nil)
	h, err := New(ctx, db, key, Config{Main: provider(Main, "/forgotPassword"), RedirectURL: srv.URL + flowPath + "/callback", HomeURL: srv.URL + "/home/",
		More: []Provider{provider(Code, "/forgotPassword"), provider("theirs", "/forgotPassword")}})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(method, session string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/v1/auth/password", nil)
		if session != "" {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
		}
		w := httptest.NewRecorder()
		h.Password(w, r)
		return w
	}
	for session, login := range map[string]string{"plain": Main, "coded": Code, "owned": "", "closed": ""} {
		if got := ask("GET", session).Body.String(); strings.Contains(got, "true") != (login != "") {
			t.Errorf("%s: %s", session, got)
		}
		w := ask("POST", session)
		if login == "" {
			if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
				t.Errorf("%s was sent to %q with %d", session, w.Header().Get("Location"), w.Code)
			}
			continue
		}
		to, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusSeeOther || to.Path != "/forgotPassword" || to.Query().Get("state") == "" || to.Query().Get("redirect_uri") == "" {
			t.Errorf("%s was sent to %s with %d", session, to, w.Code)
		}
		if flow := w.Header().Get("Set-Cookie"); !strings.Contains(flow, "Max-Age=1800") || !strings.Contains(flow, "HttpOnly") {
			t.Errorf("%s: the way back is kept as %s", session, flow)
		}
	}
	for _, session := range []string{"", "nobody"} {
		for _, method := range []string{"GET", "POST"} {
			if w := ask(method, session); w.Code != http.StatusUnauthorized {
				t.Errorf("%s with session %q answered %d", method, session, w.Code)
			}
		}
	}
}
