package scim

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

type directory struct {
	t                              *testing.T
	admin                          *pgx.Conn
	h                              http.Handler
	firm, other, boss, eve, matter uuid.UUID
}

func setup(t *testing.T) *directory {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, appURL, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	d := &directory{t, admin, New(db, 0), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	client := uuid.New()
	d.sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", d.firm, d.other)
	d.sql("INSERT INTO core.firm_logins VALUES ('f.test',$1,'main'),('g.test',$2,'north')", d.firm, d.other)
	d.sql("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$3,'boss@f.test','Boss',true),($2,$4,'eve@g.test','Eve',true)", d.boss, d.eve, d.firm, d.other)
	d.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, d.firm, d.boss)
	d.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", d.matter, d.firm, client)
	for key, who := range map[string][2]uuid.UUID{"ours": {d.firm, d.boss}, "theirs": {d.other, d.eve}} {
		hash := sha256.Sum256([]byte(key))
		d.sql("INSERT INTO core.sync_keys (id,firm_id,hash,created_by) VALUES ($1,$2,$3,$4)", uuid.New(), who[0], hash[:], who[1])
	}
	return d
}

func (d *directory) sql(q string, a ...any) {
	d.t.Helper()
	if _, err := d.admin.Exec(context.Background(), q, a...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *directory) number(q string, a ...any) (n int) {
	d.t.Helper()
	if err := d.admin.QueryRow(context.Background(), q, a...).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

func (d *directory) call(want int, key, method, path, body string) map[string]any {
	d.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	d.h.ServeHTTP(w, r)
	if w.Code != want {
		d.t.Fatalf("%s %s answered %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	out := map[string]any{}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			d.t.Fatalf("%s: %v", w.Body, err)
		}
	}
	return out
}

func find(path, filter string) string { return path + "?filter=" + url.QueryEscape(filter) }

const omar = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":"x-1","userName":"Omar@F.test","name":{"givenName":"Omar","familyName":"Khan"},"emails":[{"primary":true,"value":"omar@f.test","type":"work"}],"active":true}`

func TestPeopleComeAndGoWithTheDirectory(t *testing.T) {
	d := setup(t)
	if got := d.call(200, "ours", "GET", find("/Users", `userName eq "omar@f.test"`), ""); got["totalResults"] != 0.0 {
		t.Errorf("found %v", got)
	}
	made := d.call(201, "ours", "POST", "/Users", omar)
	at := "/Users/" + made["id"].(string)
	if made["userName"] != "omar@f.test" || made["displayName"] != "Omar Khan" || made["active"] != true {
		t.Errorf("made %v", made)
	}
	d.call(409, "ours", "POST", "/Users", omar)
	if got := d.call(200, "ours", "GET", find("/Users", `externalId eq "x-1"`), ""); got["totalResults"] != 1.0 {
		t.Errorf("by external ID: %v", got)
	}
	d.sql("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ('\\x01',$1,$2)", d.firm, made["id"])
	// Their Microsoft keys go when their address changes, and when they leave.
	d.sql("INSERT INTO core.microsoft_firms (firm_id,tenant,connected_by) VALUES ($1,'aaaaaaaa-0000-4000-8000-000000000001',$2)", d.firm, made["id"])
	connected := func() {
		d.sql("INSERT INTO core.microsoft_accounts (firm_id,person_id,address,sealed) VALUES ($1,$2,'omar@f.test','\\x01')", d.firm, made["id"])
	}
	connected()
	d.call(200, "ours", "PATCH", at, `{"Operations":[{"op":"replace","value":{"userName":"omar.khan@f.test"}}]}`)
	if d.number("SELECT count(*) FROM core.microsoft_accounts") != 0 {
		t.Error("the keys outlived the address they were given for")
	}
	d.call(200, "ours", "PATCH", at, `{"Operations":[{"op":"replace","value":{"userName":"omar@f.test"}}]}`)
	connected()
	d.sql("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ('\\x02',$1,$2)", d.firm, made["id"])
	// As Entra ID sends it, with a text for false.
	if got := d.call(200, "ours", "PATCH", at, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"},{"op":"Add","path":"title","value":"Partner"}]}`); got["active"] != false || got["displayName"] != "Omar Khan" {
		t.Errorf("after leaving: %v", got)
	}
	if d.number("SELECT (SELECT count(*) FROM core.sessions) + (SELECT count(*) FROM core.microsoft_accounts)") != 0 {
		t.Error("someone who left is still signed in")
	}
	// As Okta sends it, without a path.
	if got := d.call(200, "ours", "PATCH", at, `{"Operations":[{"op":"replace","value":{"active":true,"displayName":"Omar K."}}]}`); got["active"] != true || got["displayName"] != "Omar K." {
		t.Errorf("after coming back: %v", got)
	}
	d.call(204, "ours", "DELETE", at, "")
	if d.number("SELECT count(*) FROM core.people WHERE id=$1 AND NOT active", made["id"]) != 1 {
		t.Error("a deleted person should stay, deactivated, because their work names them")
	}
	for body, why := range map[string]string{
		`{"userName":"nobody"}`:           "not an address",
		`{"userName":"x@elsewhere.test"}`: "another domain",
		`{"userName":"mallory@g.test"}`:   "the other firm's domain",
		`{`:                               "not JSON",
	} {
		if got := d.call(400, "ours", "POST", "/Users", body); got["status"] != "400" {
			t.Errorf("%s: %v", why, got)
		}
	}
	d.call(400, "ours", "GET", find("/Users", `userName sw "o"`), "")
	d.call(400, "ours", "GET", find("/Users", `password eq "o"`), "")
	if d.number("SELECT count(*) FROM core.people WHERE is_admin AND synced") != 0 {
		t.Error("a directory made an admin")
	}
}

func TestAKeyReachesOneFirmOnly(t *testing.T) {
	d := setup(t)
	made := d.call(201, "ours", "POST", "/Users", omar)
	at := "/Users/" + made["id"].(string)
	group := d.call(201, "ours", "POST", "/Groups", `{"displayName":"Tax","members":[{"value":"`+made["id"].(string)+`"}]}`)
	for _, c := range [][3]string{{"GET", at, ""}, {"PUT", at, `{"userName":"omar@g.test"}`}, {"PATCH", at, `{"Operations":[{"op":"replace","path":"active","value":false}]}`}, {"DELETE", at, ""},
		{"GET", "/Groups/" + group["id"].(string), ""}, {"DELETE", "/Groups/" + group["id"].(string), ""}} {
		d.call(404, "theirs", c[0], c[1], c[2])
	}
	if got := d.call(200, "theirs", "GET", "/Users", ""); got["totalResults"] != 1.0 {
		t.Errorf("the other firm sees %v", got)
	}
	// Nor can a stranger from outside be put into their group, or ours into theirs.
	theirs := d.call(201, "theirs", "POST", "/Groups", `{"displayName":"Tax"}`)
	d.call(400, "theirs", "PATCH", "/Groups/"+theirs["id"].(string), `{"Operations":[{"op":"add","path":"members","value":[{"value":"`+made["id"].(string)+`"}]}]}`)
	for _, key := range []string{"", "wrong", "ours "} {
		if key == "ours " {
			continue
		}
		d.call(401, key, "GET", "/Users", "")
		d.call(401, key, "GET", "/ServiceProviderConfig", "")
	}
	d.sql("UPDATE core.sync_keys SET revoked_at=now() WHERE firm_id=$1", d.firm)
	d.call(401, "ours", "GET", "/Users", "")
	if d.number("SELECT count(*) FROM core.people WHERE id=$1 AND active AND email='omar@f.test'", made["id"]) != 1 {
		t.Error("another firm's key changed him")
	}
}

func TestGroupsFollowTheDirectory(t *testing.T) {
	d := setup(t)
	a := d.call(201, "ours", "POST", "/Users", `{"userName":"a@f.test"}`)["id"].(string)
	b := d.call(201, "ours", "POST", "/Users", `{"userName":"b@f.test"}`)["id"].(string)
	manual := uuid.New()
	d.sql("INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'By hand')", manual, d.firm)
	d.call(409, "ours", "POST", "/Groups", `{"displayName":"by hand"}`)
	d.call(404, "ours", "DELETE", "/Groups/"+manual.String(), "") // made in the app, so not the directory's
	g := d.call(201, "ours", "POST", "/Groups", `{"displayName":"Tax","externalId":"g-1","members":[{"value":"`+a+`"}]}`)["id"].(string)
	at := "/Groups/" + g
	d.sql("INSERT INTO core.matter_groups VALUES ($1,$2,$3,'editor')", d.firm, d.matter, g)
	inside := func(want ...string) {
		t.Helper()
		if n := d.number("SELECT count(*) FROM core.matter_access WHERE matter_id=$1 AND person_id = ANY($2)", d.matter, want); n != len(want) || d.number("SELECT count(*) FROM core.matter_access WHERE matter_id=$1", d.matter) != len(want) {
			t.Errorf("%d of %v can open the matter", n, want)
		}
	}
	inside(a)
	d.call(204, "ours", "PATCH", at, `{"Operations":[{"op":"Add","path":"members","value":[{"value":"`+b+`"}]}]}`)
	inside(a, b)
	d.call(204, "ours", "PATCH", at, `{"Operations":[{"op":"Remove","path":"members[value eq \"`+a+`\"]"}]}`)
	inside(b)
	d.call(204, "ours", "PATCH", at, `{"Operations":[{"op":"replace","value":{"displayName":"Tax team","members":[{"value":"`+a+`"}]}}]}`)
	inside(a)
	if got := d.call(200, "ours", "GET", find("/Groups", `displayName eq "tax team"`), ""); got["totalResults"] != 1.0 {
		t.Errorf("the new name: %v", got)
	}
	d.call(200, "ours", "PUT", at, `{"displayName":"Tax team","members":[]}`)
	inside()

	// An admin cannot change it by hand, and a wall keeps it from being deleted.
	for _, q := range []string{"DELETE FROM core.groups WHERE id=$1", "UPDATE core.groups SET name='x' WHERE id=$1"} {
		if _, err := d.admin.Exec(context.Background(), q, g); err == nil {
			t.Errorf("allowed by hand: %s", q)
		}
	}
	d.sql("INSERT INTO core.ethical_walls (firm_id,group_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", d.firm, g, d.matter, d.boss)
	d.call(409, "ours", "DELETE", at, "")
	d.sql("UPDATE core.ethical_walls SET lifted_at=now()")
	d.call(204, "ours", "DELETE", at, "")
	d.call(404, "ours", "GET", at, "")
}

func TestPagesOfPeople(t *testing.T) {
	d := setup(t)
	d.sql("INSERT INTO core.people (id,firm_id,email) SELECT gen_random_uuid(),$1,'p'||n||'@f.test' FROM generate_series(1,24) n", d.firm)
	seen := map[string]bool{}
	for from := 1; from <= 25; from += 10 {
		got := d.call(200, "ours", "GET", fmt.Sprintf("/Users?startIndex=%d&count=10", from), "")
		if got["totalResults"] != 25.0 || got["startIndex"] != float64(from) {
			t.Errorf("page at %d: %v of %v", from, got["startIndex"], got["totalResults"])
		}
		for _, u := range got["Resources"].([]any) {
			seen[u.(map[string]any)["id"].(string)] = true
		}
	}
	if len(seen) != 25 {
		t.Errorf("saw %d people", len(seen))
	}
}

// Whoever runs one firm's login must not be able to open another firm's accounts.
func TestALoginSpeaksForItsOwnFirmOnly(t *testing.T) {
	d := setup(t)
	old := uuid.New()
	d.sql("INSERT INTO core.firms VALUES ($1,'Old')", old)
	d.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'olga@old.test'),($3,$4,'guest@elsewhere.test')", uuid.New(), old, uuid.New(), d.firm)
	for i, c := range []struct {
		email, provider string
		want            bool
	}{{"boss@f.test", "main", true}, {"BOSS@F.TEST", "main", true}, {"boss@f.test", "north", false}, {"eve@g.test", "north", true}, {"eve@g.test", "main", false},
		{"guest@elsewhere.test", "main", false}, {"olga@old.test", "main", true}, {"olga@old.test", "north", false}, {"nobody@f.test", "main", false}} {
		var in bool
		if err := d.admin.QueryRow(context.Background(), "SELECT core.start_session($1,$2,$3)", c.email, []byte{byte(i)}, c.provider).Scan(&in); err != nil || in != c.want {
			t.Errorf("%s through %s: %v, want %v, %v", c.email, c.provider, in, c.want, err)
		}
	}
	if n := d.number("SELECT count(*) FROM core.activity WHERE action='session.wrong_login'"); n != 4 {
		t.Errorf("%d refusals are in the log", n)
	}
	for address, want := range map[string]string{"x@g.test": "north", "X@G.TEST": "north", "nobody@f.test": "main", "x@unknown.test": "main", "": "main"} {
		var got string
		if err := d.admin.QueryRow(context.Background(), "SELECT core.login_for_address($1)", address).Scan(&got); err != nil || got != want {
			t.Errorf("%q goes to %q, %v", address, got, err)
		}
	}
}
