package api

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/microsoft"
	"legalai.local/legalai/services/core/internal/outside"
	"legalai.local/legalai/services/core/migrations"
)

// testFirm is a firm with one matter. Asha owns it, Vera only reads it, Omar is
// outside it, and Boss is the admin. Eve is the admin of another firm.
type testFirm struct {
	gate                                     *outside.Gate
	ms                                       *microsoft.Service
	store                                    *fakes
	t                                        *testing.T
	admin                                    *pgx.Conn
	db                                       *firmdb.DB
	firm, other, asha, vera, omar, boss, eve uuid.UUID
	matter, client                           uuid.UUID
	call                                     func(person uuid.UUID, method, path, body string) (int, string)
}

func newOffice(t *testing.T) *testFirm {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, appURL, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	o := &testFirm{t: t, admin: conn, db: db, firm: uuid.New(), other: uuid.New(), asha: uuid.New(), vera: uuid.New(), omar: uuid.New(), boss: uuid.New(), eve: uuid.New(), matter: uuid.New(), client: uuid.New()}
	o.sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", o.firm, o.other)
	o.sql(`INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$6,'asha@f.test','Asha',false),($2,$6,'vera@f.test','Vera',false),($3,$6,'omar@f.test','Omar',false),($4,$6,'boss@f.test','Boss',true),($5,$7,'eve@g.test','Eve',true)`,
		o.asha, o.vera, o.omar, o.boss, o.eve, o.firm, o.other)
	o.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'Client',$3)", o.client, o.firm, o.asha)
	o.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Matter','litigation')", o.matter, o.firm, o.client)
	o.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", o.firm, o.matter, o.asha, o.vera)
	pub, key, _ := ed25519.GenerateKey(nil)
	store := &fakes{}
	o.gate = &outside.Gate{DB: db}
	o.ms, o.store = &microsoft.Service{DB: db, Files: store}, store
	h := New(db, store, store, nil, nil, nil, nil, o.gate, o.ms, pub)
	o.call = func(person uuid.UUID, method, path, body string) (int, string) {
		r := httptest.NewRequest(method, "/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		firm := o.firm
		if person == o.eve {
			firm = o.other
		}
		token, _ := authz.Issue(key, firm, person, time.Now())
		r.Header.Set(authz.Header, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	return o
}

func (o *testFirm) sql(q string, a ...any) {
	o.t.Helper()
	if _, err := o.admin.Exec(context.Background(), q, a...); err != nil {
		o.t.Fatal(err)
	}
}

func (o *testFirm) ok(want int, person uuid.UUID, method, path, body string) string {
	o.t.Helper()
	got, text := o.call(person, method, path, body)
	if got != want {
		o.t.Errorf("%s %s answered %d, want %d: %s", method, path, got, want, text)
	}
	return text
}

func (o *testFirm) role(person uuid.UUID) (role string) {
	o.t.Helper()
	if err := o.admin.QueryRow(context.Background(), "SELECT coalesce((SELECT role FROM core.matter_access WHERE person_id=$1 AND matter_id=$2),'none')", person, o.matter).Scan(&role); err != nil {
		o.t.Fatal(err)
	}
	return role
}

// Every role against every new route. Nobody is ever told "forbidden".
func TestWhoMayManagePeople(t *testing.T) {
	o := newOffice(t)
	group := uuid.New()
	o.sql("INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'Tax')", group, o.firm)
	matter := "/matters/" + o.matter.String()
	person := `{"name":"Omar","isAdmin":false,"active":true}`
	for _, c := range []struct {
		method, path, body             string
		owner, viewer, out, admin, eve int
	}{
		{"GET", "/people", "", 200, 200, 200, 200, 200},
		{"POST", "/people", `{"id":"%s","email":"new%d@f.test","name":"New","isAdmin":false}`, 404, 404, 404, 204, 204},
		{"POST", "/people", `{"id":"%s","email":"not an address %d","name":"New","isAdmin":false}`, 404, 404, 404, 400, 400},
		{"PUT", "/people/" + o.omar.String(), person, 404, 404, 404, 204, 404},
		{"GET", "/groups", "", 200, 200, 200, 200, 200},
		{"PUT", "/groups/" + group.String(), `{"name":"Tax team"}`, 404, 404, 404, 204, 204}, // in the other firm this makes a group of its own
		{"PUT", "/groups/" + group.String() + "/members/" + o.omar.String(), "", 404, 404, 404, 204, 404},
		{"DELETE", "/groups/" + group.String() + "/members/" + o.omar.String(), "", 404, 404, 404, 204, 404},
		{"GET", matter + "/access", "", 200, 200, 404, 404, 404},
		{"PUT", matter + "/members/" + o.vera.String(), `{"role":"viewer"}`, 204, 404, 404, 404, 404},
		{"PUT", matter + "/groups/" + group.String(), `{"role":"viewer"}`, 204, 404, 404, 404, 404},
		{"DELETE", matter + "/groups/" + group.String(), "", 204, 404, 404, 404, 404},
		{"PUT", "/sign-in/code", `{"on":true}`, 404, 404, 404, 204, 204},
		{"POST", "/people/" + o.omar.String() + "/invitation", `{"startOver":false}`, 404, 404, 404, 400, 404}, // no service for it here
		{"GET", "/matters-without-owner", "", 404, 404, 404, 200, 200},
		{"POST", "/matters-without-owner/" + o.matter.String(), `{"personId":"` + o.omar.String() + `"}`, 404, 404, 404, 404, 404}, // it has an owner
		{"GET", matter, "", 200, 200, 404, 404, 404},
	} {
		for i, who := range []struct {
			name string
			id   uuid.UUID
			want int
		}{{"viewer", o.vera, c.viewer}, {"outsider", o.omar, c.out}, {"admin", o.boss, c.admin}, {"another firm", o.eve, c.eve}, {"owner", o.asha, c.owner}} {
			body := c.body
			if strings.Contains(body, "%s") {
				body = fmt.Sprintf(body, uuid.New(), int(time.Now().UnixNano()%1e9)+i)
			}
			if got, text := o.call(who.id, c.method, c.path, body); got != who.want {
				t.Errorf("%s: %s %s answered %d, want %d: %s", who.name, c.method, c.path, got, who.want, text)
			}
		}
	}
	var name string
	if err := o.admin.QueryRow(context.Background(), "SELECT name FROM core.groups WHERE id=$1 AND firm_id=$2", group, o.firm).Scan(&name); err != nil || name != "Tax team" {
		t.Errorf("the group of this firm is called %q, %v", name, err)
	}
	if got := o.ok(200, o.eve, "GET", "/people", ""); strings.Contains(got, "f.test\"") && strings.Contains(got, "asha") {
		t.Errorf("another firm sees these people: %s", got)
	}
}

func TestGroupsOpenMatters(t *testing.T) {
	o := newOffice(t)
	group, matter := uuid.NewString(), "/matters/"+o.matter.String()
	o.ok(204, o.boss, "PUT", "/groups/"+group, `{"name":"Tax"}`)
	o.ok(409, o.boss, "PUT", "/groups/"+uuid.NewString(), `{"name":" TAX "}`)
	in := "/groups/" + group + "/members/"
	o.ok(204, o.boss, "PUT", in+o.omar.String(), "")
	o.ok(204, o.boss, "PUT", in+o.vera.String(), "")
	o.ok(404, o.boss, "PUT", in+o.eve.String(), "") // a person of another firm
	o.ok(204, o.asha, "PUT", matter+"/groups/"+group, `{"role":"editor"}`)
	if o.role(o.omar) != "editor" || o.role(o.vera) != "editor" {
		t.Errorf("the group gives %s, and the stronger of two roles is %s", o.role(o.omar), o.role(o.vera))
	}
	o.ok(200, o.omar, "GET", matter, "")
	if got := o.ok(200, o.omar, "GET", matter+"/access", ""); !strings.Contains(got, `"name":"Tax"`) || !strings.Contains(got, `"members":2`) || strings.Count(got, `"email"`) != 2 {
		t.Errorf("who is on the matter: %s", got)
	}
	// Someone who joins the group later gets in, and a wall beats the group.
	late := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'late@f.test')", late, o.firm)
	o.ok(204, o.boss, "PUT", in+late.String(), "")
	if o.role(late) != "editor" {
		t.Error("a new member of the group was left out")
	}
	o.ok(400, o.boss, "PUT", in+o.boss.String(), "") // another admin changes an admin's own groups
	o.sql("INSERT INTO core.ethical_walls (firm_id,person_id,client_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", o.firm, o.omar, o.client, o.boss)
	o.ok(404, o.omar, "GET", matter, "")
	o.ok(204, o.boss, "DELETE", in+late.String(), "")
	if o.role(late) != "none" {
		t.Error("leaving the group left the access")
	}
	o.ok(204, o.asha, "DELETE", matter+"/groups/"+group, "")
	if o.role(o.vera) != "viewer" {
		t.Errorf("without the group Vera keeps her own role, got %s", o.role(o.vera))
	}
	o.ok(204, o.asha, "PUT", matter+"/groups/"+group, `{"role":"owner"}`)
	o.ok(204, o.boss, "DELETE", "/groups/"+group, "")
	if o.role(o.vera) != "viewer" {
		t.Errorf("after the group was deleted Vera is %s", o.role(o.vera))
	}
	o.ok(404, o.boss, "DELETE", "/groups/"+group, "")
}

func TestLeavingTheFirm(t *testing.T) {
	o := newOffice(t)
	set := func(want int, by, who uuid.UUID, admin, active bool) {
		t.Helper()
		o.ok(want, by, "PUT", "/people/"+who.String(), fmt.Sprintf(`{"name":"X","isAdmin":%v,"active":%v}`, admin, active))
	}
	set(400, o.boss, o.boss, false, true) // the last admin
	set(400, o.boss, o.boss, true, false)
	set(204, o.boss, o.omar, true, true)
	set(204, o.omar, o.boss, false, true)
	set(404, o.boss, o.omar, false, true) // no longer an admin
	set(204, o.omar, o.boss, true, true)

	o.sql("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ('\\x01',$1,$2)", o.firm, o.asha)
	set(204, o.boss, o.asha, false, false)
	var sessions int
	if err := o.admin.QueryRow(context.Background(), "SELECT count(*) FROM core.sessions WHERE person_id=$1", o.asha).Scan(&sessions); err != nil || sessions != 0 || o.role(o.asha) != "none" {
		t.Errorf("%d sessions are left and the role is %s, %v", sessions, o.role(o.asha), err)
	}
	if got := o.ok(200, o.vera, "GET", "/people", ""); strings.Contains(got, "asha") {
		t.Errorf("a colleague still sees someone who left: %s", got)
	}
	if got := o.ok(200, o.boss, "GET", "/people", ""); !strings.Contains(got, `"active":false`) {
		t.Errorf("the admin must still see them: %s", got)
	}

	// Their matter has no owner now. An admin names one, and it cannot be the admin.
	give := func(want int, by, to uuid.UUID) {
		t.Helper()
		o.ok(want, by, "POST", "/matters-without-owner/"+o.matter.String(), `{"personId":"`+to.String()+`"}`)
	}
	if got := o.ok(200, o.boss, "GET", "/matters-without-owner", ""); !strings.Contains(got, `"name":"Matter"`) {
		t.Errorf("the matter is not listed: %s", got)
	}
	o.ok(404, o.boss, "GET", "/matters/"+o.matter.String(), "")
	give(400, o.boss, o.boss)
	give(400, o.boss, o.asha) // inactive
	give(400, o.boss, o.eve)  // another firm
	give(404, o.eve, o.eve)
	give(404, o.vera, o.vera)
	o.sql("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", o.firm, o.vera, o.matter, o.boss)
	give(400, o.boss, o.vera) // behind a wall, so they could not open it
	o.sql("DELETE FROM core.ethical_walls")
	give(204, o.boss, o.vera)
	if o.role(o.vera) != "owner" || o.role(o.boss) != "none" {
		t.Errorf("Vera is %s and the admin is %s", o.role(o.vera), o.role(o.boss))
	}
	give(404, o.boss, o.omar) // it has an owner again

	// A wall against the admin hides the matter here too.
	set(204, o.boss, o.vera, false, false)
	o.sql("INSERT INTO core.ethical_walls (firm_id,person_id,client_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", o.firm, o.boss, o.client, o.omar)
	if got := o.ok(200, o.boss, "GET", "/matters-without-owner", ""); strings.Contains(got, "Matter") {
		t.Errorf("a wall did not hide the matter: %s", got)
	}
	give(404, o.boss, o.omar)
}

func TestAnAddressBelongsToOnePerson(t *testing.T) {
	o := newOffice(t)
	add := func(want int, email string) {
		t.Helper()
		o.ok(want, o.boss, "POST", "/people", fmt.Sprintf(`{"id":%q,"email":%q,"name":"","isAdmin":false}`, uuid.New(), email))
	}
	add(204, " New.Person@F.test ")
	add(409, "new.person@f.test")
	add(409, "eve@g.test") // in another firm; the answer does not say where
	add(400, "Name <x@f.test>")
	add(400, "")
	matter := "/matters/" + o.matter.String()
	o.ok(400, o.asha, "PUT", matter+"/members/"+o.eve.String(), `{"role":"viewer"}`)
	o.ok(400, o.asha, "DELETE", matter+"/members/"+o.asha.String(), "") // the only owner
	var lines int
	if err := o.admin.QueryRow(context.Background(), "SELECT count(*) FROM core.activity WHERE action='person.added' AND person_id=$1", o.boss).Scan(&lines); err != nil || lines != 1 {
		t.Errorf("the log has %d lines, %v", lines, err)
	}
}

func TestAnAdminSeesTheWaysToSignIn(t *testing.T) {
	o := newOffice(t)
	o.sql("INSERT INTO core.firm_ways VALUES ($1,'google','f.test')", o.firm)
	if got := o.ok(200, o.boss, "GET", "/sign-in", ""); !strings.Contains(got, `{"proof":"f.test","way":"google"}`) || !strings.Contains(got, `"password":true`) {
		t.Errorf("the ways: %s", got)
	}
	o.ok(404, o.asha, "GET", "/sign-in", "")
	o.sql("INSERT INTO core.firm_logins VALUES ('f.test',$1,'own')", o.firm)
	if got := o.ok(200, o.boss, "GET", "/sign-in", ""); !strings.Contains(got, `"ways":[]`) || !strings.Contains(got, `"password":false`) {
		t.Errorf("with a login of its own: %s", got)
	}
	o.ok(400, o.boss, "PUT", "/sign-in/code", `{"on":true}`)
}
