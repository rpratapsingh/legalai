package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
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
	"legalai.local/legalai/services/core/internal/outside"
	"legalai.local/legalai/services/core/migrations"
)

type fakes struct {
	started  []uuid.UUID
	noCopies bool // ReadCopy fails, as when the queue is down
}

func (f *fakes) UploadURL(_ context.Context, key string, size int64) (string, error) {
	return fmt.Sprintf("put %d %s", size, key), nil
}
func (f *fakes) DropURL(_ context.Context, key string) (string, error) { return "drop " + key, nil }
func (f *fakes) OpenURL(_ context.Context, key string) (string, error) { return "get " + key, nil }
func (f *fakes) ReadUnlocked(ctx context.Context, id uuid.UUID) error  { return f.ReadFile(ctx, id) }
func (f *fakes) ReadCopy(ctx context.Context, id uuid.UUID) error {
	if f.noCopies {
		return errors.New("the queue is down")
	}
	return f.ReadFile(ctx, id)
}
func (f *fakes) ReadFile(_ context.Context, id uuid.UUID) error {
	f.started = append(f.started, id)
	return nil
}

func TestMattersOverHTTP(t *testing.T) {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, appURL, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	firm, asha, bilal := uuid.New(), uuid.New(), uuid.New()
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "INSERT INTO core.firms VALUES ($1,'F')", firm); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@example.test'),($2,$3,'b@example.test')", asha, bilal, firm); err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	store := &fakes{}
	h := New(db, store, store, nil, nil, nil, nil, &outside.Gate{DB: db}, nil, pub)
	call := func(person uuid.UUID, method, path, body string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if person != uuid.Nil {
			token, _ := authz.Issue(key, firm, person, time.Now())
			r.Header.Set(authz.Header, token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	want := func(code int, gotCode int, body string) string {
		t.Helper()
		if gotCode != code {
			t.Fatalf("got %d %s, want %d", gotCode, body, code)
		}
		return body
	}
	ok := func(code int, person uuid.UUID, method, path, body string) string {
		t.Helper()
		c, b := call(person, method, path, body)
		return want(code, c, b)
	}
	client := func(person uuid.UUID, name string) string {
		var c Client
		_ = json.Unmarshal([]byte(ok(201, person, "POST", "/v1/clients", `{"name":"`+name+`"}`)), &c)
		return c.Id.String()
	}
	matter := func(person uuid.UUID, clientID, opposing string) (p CreatedMatter) {
		_ = json.Unmarshal([]byte(ok(201, person, "POST", "/v1/matters", `{"clientId":"`+clientID+`","name":"Dispute","kind":"litigation","opposingParty":"`+opposing+`"}`)), &p)
		return p
	}
	ok(401, uuid.Nil, "GET", "/v1/matters", "")
	c1 := client(asha, "Sample Client Ltd")
	client(bilal, "Example Traders Pvt. Ltd.")
	p := matter(asha, c1, "EXAMPLE TRADERS")
	if !p.PossibleConflict {
		t.Error("an opposing party who is a client was not flagged")
	}
	if matter(asha, c1, "Someone Else").PossibleConflict || matter(asha, c1, "").PossibleConflict {
		t.Error("conflict flagged without a reason")
	}
	path := "/v1/matters/" + p.Id.String()
	if b := ok(200, asha, "GET", path, ""); !strings.Contains(b, "Sample Client Ltd") || !strings.Contains(b, `"role":"owner"`) {
		t.Errorf("matter is missing its client or role: %s", b)
	}
	hidden, missing := ok(404, bilal, "GET", path, ""), ok(404, bilal, "GET", "/v1/matters/"+uuid.NewString(), "")
	if hidden != missing {
		t.Error("a hidden matter can be told apart from one that does not exist")
	}
	ok(404, bilal, "POST", "/v1/matters", `{"clientId":"`+c1+`","name":"x","kind":"litigation"}`)
	ok(404, bilal, "PUT", path+"/members/"+bilal.String(), `{"role":"owner"}`)
	if b := ok(200, bilal, "GET", "/v1/clients", ""); strings.Contains(b, "Sample Client") {
		t.Errorf("another team's client is listed: %s", b)
	}
	ok(204, asha, "PUT", path+"/members/"+bilal.String(), `{"role":"viewer"}`)
	if b := ok(200, bilal, "GET", "/v1/clients", ""); !strings.Contains(b, `"matterCount":1,"name":"Sample Client Ltd"}`) {
		t.Errorf("matter count must include only what this person can open: %s", b)
	}
	ok(204, asha, "DELETE", path+"/members/"+bilal.String(), "")
	ok(404, bilal, "GET", path, "")
	docs := path + "/files"
	var up Upload
	_ = json.Unmarshal([]byte(ok(201, asha, "POST", docs, `{"name":"Claim petition.PDF","bytes":1200}`)), &up)
	if !strings.HasPrefix(up.UploadUrl, "put 1200 "+firm.String()+"/"+p.Id.String()+"/"+up.Id.String()+"/") {
		t.Errorf("the link is not limited to this file's place and size: %s", up.UploadUrl)
	}
	uploaded := docs + "/" + up.Id.String() + "/uploaded"
	ok(404, bilal, "GET", docs, "")
	ok(404, bilal, "POST", docs, `{"name":"x.pdf","bytes":1}`)
	ok(404, bilal, "POST", uploaded, "")
	if len(store.started) != 0 {
		t.Error("a stranger started a job")
	}
	ok(202, asha, "POST", uploaded, "")
	if len(store.started) != 1 || store.started[0] != up.Id {
		t.Errorf("jobs started: %v", store.started)
	}
	if b := ok(200, asha, "GET", docs, ""); !strings.Contains(b, `"status":"uploading"`) || !strings.Contains(b, `"warnings":[]`) {
		t.Errorf("document list: %s", b)
	}
	ok(204, asha, "PUT", path+"/members/"+bilal.String(), `{"role":"viewer"}`)
	ok(200, bilal, "GET", docs, "")
	ok(404, bilal, "POST", docs, `{"name":"x.pdf","bytes":1}`) // viewers read, they do not add
	ok(404, bilal, "POST", uploaded, "")
	for _, body := range []string{`{"name":"run.exe","bytes":1}`, `{"name":"x.pdf","bytes":0}`, `{"name":"x.pdf","bytes":209715201}`, `{"name":"","bytes":1}`} {
		ok(400, asha, "POST", docs, body)
	}
	for _, body := range []string{`{"name":""}`, `{"name":"   "}`, `{`, `{"name":"` + strings.Repeat("x", 201) + `"}`} {
		ok(400, asha, "POST", "/v1/clients", body)
	}
	ok(400, asha, "POST", "/v1/matters", `{"clientId":"`+c1+`","name":"x","kind":"nonsense"}`)
	ok(400, asha, "DELETE", path+"/members/"+asha.String(), "")
}
