package signin

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cognito "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/oidcstandin"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

const ours, theirs = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"

// Every way to sign in against every kind of firm, through real redirects and
// signed tokens.
func TestWaysToSignIn(t *testing.T) {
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
	firm := func(name, address string) uuid.UUID {
		id := uuid.New()
		sql("INSERT INTO core.firms VALUES ($1,$2)", id, name)
		sql("INSERT INTO core.people (id,firm_id,email) VALUES (gen_random_uuid(),$1,$2)", id, address)
		return id
	}
	plain, coded, cloud, owned, closed := firm("P", "p@plain.test"), firm("C", "c@coded.test"), firm("M", "m@cloud.test"), firm("O", "o@owned.test"), firm("X", "x@closed.test")
	sql("UPDATE core.firms SET password_code=true WHERE id=$1", coded)
	sql("UPDATE core.firms SET password_login=false WHERE id=$1", closed)
	sql("INSERT INTO core.firm_ways VALUES ($1,'microsoft',$2),($1,'google','cloud.test'),($3,'google','gmail.com'),($4,'microsoft',$2),($4,'google','owned.test')", cloud, ours, plain, owned)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES (gen_random_uuid(),$1,'someone@gmail.com')", plain)
	sql("INSERT INTO core.firm_logins VALUES ('owned.test',$1,'theirs')", owned)

	domain := firm("D", "d@domain.test")
	sql("INSERT INTO core.people (id,firm_id,email) VALUES (gen_random_uuid(),$1,'d@other.test')", domain)
	sql("INSERT INTO core.firm_logins VALUES ('domain.test',$1,'main')", domain)
	sql("INSERT INTO core.firm_ways VALUES ($1,'google','domain.test')", domain)

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	logins := map[string]*oidcstandin.Login{}
	provider := func(name, path, issuer, idp string) Provider {
		l := &oidcstandin.Login{Title: name, URL: srv.URL + path, Issuer: srv.URL + issuer, ClientID: "x", Fields: []string{"email", "tid", "hd", "preferred_username"}}
		logins[name] = l
		mux.Handle(path+"/", http.StripPrefix(path, l.Handler()))
		return Provider{Name: name, Issuer: srv.URL + path, ClientID: "x", IDP: idp}
	}
	_, key, _ := ed25519.GenerateKey(nil)
	h, err := New(ctx, db, key, Config{Main: provider(Main, "/main", "/main", ""), RedirectURL: srv.URL + flowPath + "/callback", HomeURL: srv.URL + "/home/",
		More: []Provider{provider(Code, "/code", "/code", ""), provider(Microsoft, "/organizations/v2.0", "/{tenantid}/v2.0", ""), provider(Google, "/google", "/google", ""), provider("theirs", "/theirs", "/theirs", "TheirIDP")}})
	if err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc(flowPath+"/login", h.Login)
	mux.HandleFunc(flowPath+"/callback", h.Callback)
	mux.HandleFunc("/home/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "home") })
	logins["theirs"].Change = func(c map[string]any) { c["identities"] = []map[string]string{{"providerName": "TheirIDP"}} }

	// try signs in as a browser would and says which login was reached, and how it ended.
	try := func(form, typed url.Values) (reached string, in bool) {
		t.Helper()
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		r, err := c.PostForm(srv.URL+flowPath+"/login", form)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		for name, l := range logins {
			if strings.HasPrefix(r.Request.URL.String(), l.URL+"/authorize") {
				reached = name
			}
		}
		end, err := c.PostForm(r.Request.URL.String(), typed)
		if err != nil {
			t.Fatal(err)
		}
		end.Body.Close()
		at, _ := url.Parse(srv.URL)
		for _, k := range jar.Cookies(at) {
			in = in || k.Name == sessionCookie
		}
		if in != (end.StatusCode == 200 && end.Request.URL.RawQuery == "" && strings.HasPrefix(end.Request.URL.Path, "/home/")) {
			t.Errorf("%v ended at %s with %d, session %v", form, end.Request.URL, end.StatusCode, in)
		}
		return reached, in
	}
	at := func(address string) url.Values { return url.Values{"email": {address}} }
	way := func(name string) url.Values { return url.Values{"way": {name}} }
	is := func(address string, more ...string) url.Values {
		v := at(address)
		for i := 0; i+1 < len(more); i += 2 {
			v.Set(more[i], more[i+1])
		}
		return v
	}
	for _, c := range []struct {
		what        string
		form, typed url.Values
		reached     string
		in          bool
	}{
		{"a password", at("p@plain.test"), is("p@plain.test"), Main, true},
		{"a password with a code", at("c@coded.test"), is("c@coded.test"), Code, true},
		{"the code cannot be avoided", at("p@plain.test"), is("c@coded.test"), Main, false},
		{"a firm without passwords", at("x@closed.test"), is("x@closed.test"), Main, false},
		{"an unknown address learns nothing", at("who@nowhere.test"), is("who@nowhere.test"), Main, false},
		{"the firm's own Microsoft", way(Microsoft), is("m@cloud.test", "tid", ours), Microsoft, true},
		{"Microsoft without an email field", way(Microsoft), url.Values{"preferred_username": {"m@cloud.test"}, "tid": {ours}}, Microsoft, true},
		{"someone else's tenant claims the address", way(Microsoft), is("m@cloud.test", "tid", theirs), Microsoft, false},
		{"no tenant at all", way(Microsoft), is("m@cloud.test"), Microsoft, false},
		{"the firm's own Google", way(Google), is("m@cloud.test", "hd", "cloud.test"), Google, true},
		{"someone else's Workspace claims the address", way(Google), is("m@cloud.test", "hd", "evil.test"), Google, false},
		{"a private Google account with a firm's address", way(Google), is("m@cloud.test"), Google, false},
		{"a private account at Google, allowed", way(Google), is("someone@gmail.com"), Google, true},
		{"a way the firm does not have", way(Google), is("c@coded.test", "hd", "coded.test"), Google, false},
		{"an own login", at("o@owned.test"), is("o@owned.test"), "theirs", true},
		{"an own login comes before Microsoft", way(Microsoft), is("o@owned.test", "tid", ours), Microsoft, false},
		{"and before a password", at("p@plain.test"), is("o@owned.test"), Main, false},
		{"an own login speaks for its firm only", at("o@owned.test"), is("p@plain.test"), "theirs", false},
		{"the standard login, limited to a domain", at("d@domain.test"), is("d@domain.test"), Main, true},
		{"another domain of that firm", at("d@other.test"), is("d@other.test"), Main, false},
		{"Google beside it", way(Google), is("d@domain.test", "hd", "domain.test"), Google, true},
		{"Google for the other domain", way(Google), is("d@other.test", "hd", "domain.test"), Google, false},
		{"a way that does not exist", url.Values{"way": {"theirs"}, "email": {"p@plain.test"}}, is("o@owned.test"), Main, false},
	} {
		if reached, in := try(c.form, c.typed); reached != c.reached || in != c.in {
			t.Errorf("%s: reached %q, signed in %v", c.what, reached, in)
		}
	}

	// Tokens that are signed well and still must not be believed.
	logins[Microsoft].Change = func(c map[string]any) { c["iss"] = srv.URL + "/" + theirs + "/v2.0" }
	if _, in := try(way(Microsoft), is("m@cloud.test", "tid", ours)); in {
		t.Error("a token that names another tenant than its issuer")
	}
	logins[Google].Change = func(c map[string]any) { c["email_verified"] = false }
	if _, in := try(way(Google), is("m@cloud.test", "hd", "cloud.test")); in {
		t.Error("an address that Google did not verify")
	}
	for what, ids := range map[string]any{"another login behind the same service": []map[string]string{{"providerName": "Other"}}, "a password there": nil, "two at once": []map[string]string{{"providerName": "TheirIDP"}, {"providerName": "Other"}}} {
		logins["theirs"].Change = func(c map[string]any) { c["identities"] = ids }
		if _, in := try(at("o@owned.test"), is("o@owned.test")); in {
			t.Errorf("%s opened a session", what)
		}
	}
	w := httptest.NewRecorder()
	h.Ways(w, httptest.NewRequest("GET", "/v1/auth/ways", nil))
	if w.Body.String() != `{"google":true,"microsoft":true}`+"\n" {
		t.Errorf("the buttons: %s", w.Body)
	}
	if _, err := New(ctx, db, key, Config{Main: h.logins[Main].Provider, More: []Provider{{Name: Microsoft, Issuer: "https://login.example/" + ours + "/v2.0", ClientID: "x"}}}); err == nil {
		t.Error("a Microsoft login for one tenant only was accepted")
	}
	for _, bad := range []string{"9188040d-6c67-4c5b-b112-36a304b66dad", "contoso.example", ""} { // the first is every private account
		if _, err := admin.Exec(ctx, "INSERT INTO core.firm_ways VALUES ($1,'microsoft',$2)", plain, bad); err == nil {
			t.Errorf("%q was taken as a firm's tenant", bad)
		}
	}
}

func TestInvitations(t *testing.T) {
	var asked []string
	fail := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			UserPoolID              string `json:"UserPoolId"` // as Amazon spells it
			Username, MessageAction string
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		_, what, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
		line := strings.TrimSpace(what + " " + in.UserPoolID + " " + in.MessageAction)
		asked = append(asked, line)
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		if e := fail[line]; e != "" {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"__type":"`+e+`","message":"about a@f.test"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	i := &Invites{Password: "p", Coded: "c", API: cognito.New(cognito.Options{Region: "ap-south-1", BaseEndpoint: &srv.URL, RetryMaxAttempts: 1,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		})})}
	send := func(code, over bool, want string) error {
		t.Helper()
		asked = nil
		err := i.Invite(context.Background(), "a@f.test", code, over)
		if strings.Join(asked, ", ") != want {
			t.Errorf("asked %q, want %q", asked, want)
		}
		return err
	}
	if err := send(false, false, "AdminCreateUser p"); err != nil {
		t.Error(err)
	}
	if err := send(true, true, "AdminDeleteUser c, AdminCreateUser c"); err != nil {
		t.Error(err)
	}
	fail["AdminDeleteUser p"] = "UserNotFoundException"
	if err := send(false, true, "AdminDeleteUser p, AdminCreateUser p"); err != nil {
		t.Error(err)
	}
	fail["AdminCreateUser p"] = "UsernameExistsException"
	if err := send(false, false, "AdminCreateUser p, AdminCreateUser p RESEND"); err != nil {
		t.Error(err)
	}
	fail["AdminCreateUser p RESEND"] = "UnsupportedUserStateException"
	if err := send(false, false, "AdminCreateUser p, AdminCreateUser p RESEND"); err != ErrHasPassword {
		t.Error(err)
	}
	fail["AdminCreateUser p"] = "InternalErrorException"
	if err := send(false, false, "AdminCreateUser p"); err == nil || strings.Contains(err.Error(), "a@f.test") {
		t.Errorf("the address reached an error: %v", err)
	}
}
