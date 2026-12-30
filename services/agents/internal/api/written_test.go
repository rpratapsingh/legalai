package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/docx"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/internal/written"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

func TestAWrittenDocumentIsItsAuthorsUntilAdded(t *testing.T) {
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
	firm, client, matter, task, document := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, author, viewer, stranger, boss := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	for name, p := range map[string]uuid.UUID{"o": owner, "a": author, "v": viewer, "s": stranger, "b": boss} {
		sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,$3,$4)", p, firm, name+"@example.test", p == boss)
	}
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'editor'),($1,$2,$5,'viewer')", firm, matter, owner, author, viewer)
	sql("INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,recipe,recipe_version,status) VALUES ($1,$2,$3,$1,$4,'Write a letter',false,'written_document',1,'answered')", task, firm, matter, author)
	first := []written.Block{
		written.New("The loom came on 3 May 2024.", "", []written.Source{{Kind: "file", PassageID: uuid.NewString(), Title: "contract.pdf", Citations: []string{}, Page: 2}}),
		written.New("We ask you to repair it at once.", "", nil),
	}
	raw, _ := json.Marshal(first)
	sql("INSERT INTO agents.written_documents (id,firm_id,matter_id,thread_id,task_id,title,made_by,open) VALUES ($1,$2,$3,$4,$4,'Letter',$5,1)", document, firm, matter, task, author)
	sql("INSERT INTO agents.written_versions (id,firm_id,matter_id,document_id,number,blocks,made_by) VALUES ($1,$2,$3,$4,1,$5,$6)", uuid.New(), firm, matter, document, raw, author)
	if _, err := admin.Exec(ctx, "INSERT INTO agents.written_versions (id,firm_id,matter_id,document_id,number,blocks,made_by) VALUES ($1,$2,$3,$4,9,'[{\"state\":\"sourced\",\"sources\":[]}]',$5)", uuid.New(), firm, matter, document, author); err == nil {
		t.Error("a block was stored as sourced without a source")
	}

	pub, key, _ := ed25519.GenerateKey(nil)
	log := &exports{}
	srv := httptest.NewServer(New(Needs{DB: db, Decisions: decisions{}, Core: shelf{log: log}, Threads: threads{}, Law: law{}, Key: pub}))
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
	list, one := "/matters/"+matter.String()+"/written-documents", "/written-documents/"+document.String()
	look := func(who uuid.UUID, query string) (d WrittenDocument) {
		t.Helper()
		if err := json.Unmarshal([]byte(call(who, 200, "GET", one+query, "")), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	save := func(id uuid.UUID, on int, title string, texts ...string) string {
		var blocks []string
		for i, text := range texts {
			blocks = append(blocks, fmt.Sprintf(`{"id":%q,"kind":"paragraph","runs":[{"text":%q}],"confirmed":true}`, first[i].ID, text))
		}
		return fmt.Sprintf(`{"id":%q,"basedOn":%d,"title":%q,"blocks":[%s]}`, id, on, title, strings.Join(blocks, ","))
	}
	ready := func(yes bool, version int) string { return fmt.Sprintf(`{"ready":%v,"version":%d}`, yes, version) }

	// Before it is added, to everyone else it does not exist: the matter's owner included.
	for _, who := range []uuid.UUID{owner, viewer, stranger, boss} {
		for _, path := range []string{one, one + "/versions", one + "/export", one + "/export?sources=true"} {
			call(who, 404, "GET", path, "")
		}
		call(who, 404, "POST", one+"/versions", save(uuid.New(), 1, "Mine", "x"))
		call(who, 404, "PUT", one+"/ready", ready(true, 1))
		call(who, 404, "POST", one+"/add", "")
	}
	for who, status := range map[uuid.UUID]int{owner: 200, viewer: 200, stranger: 404, boss: 404} {
		if got := call(who, status, "GET", list, ""); strings.Contains(got, "Letter") {
			t.Errorf("the list names it: %s", got)
		}
	}
	if len(log.lines) != 0 {
		t.Errorf("exports: %v", log.lines)
	}
	if d := look(author, ""); !d.Summary.Mine || d.Summary.Added || d.Summary.Open != 1 || d.Version != 1 || len(d.Blocks) != 2 || d.Blocks[0].State != "sourced" {
		t.Errorf("%+v", d)
	}

	// Saving, twice with one ID, and after somebody else.
	call(author, 400, "PUT", one+"/ready", ready(true, 1))
	second := uuid.New()
	for range 2 {
		call(author, 204, "POST", one+"/versions", save(second, 1, " Letter to\nDev ", "The loom came on 4 May 2024.", "We ask you to repair it at once."))
	}
	call(author, 409, "POST", one+"/versions", save(uuid.New(), 1, "Letter", "x"))
	call(author, 400, "POST", one+"/versions", save(uuid.New(), 2, " ", "x"))
	call(author, 400, "POST", one+"/versions", fmt.Sprintf(`{"id":%q,"basedOn":2}`, uuid.New()))
	call(author, 400, "POST", one+"/versions", fmt.Sprintf(`{"id":%q,"basedOn":2,"title":"x","blocks":[],"bringBack":1}`, uuid.New()))
	if d := look(author, ""); d.Version != 2 || d.Summary.Title != "Letter to Dev" || d.Summary.Open != 0 || d.Blocks[0].State != "lawyer" || len(d.Blocks[0].Sources) != 0 || !d.Blocks[1].Confirmed {
		t.Errorf("%+v", d)
	}
	if d := look(author, "?version=1"); d.Version != 1 || d.Latest != 2 || d.Blocks[0].State != "sourced" {
		t.Errorf("%+v", d)
	}
	call(author, 409, "PUT", one+"/ready", ready(true, 1))
	call(author, 204, "PUT", one+"/ready", ready(true, 2))
	if d := look(author, ""); !d.Summary.Ready {
		t.Error("it is not ready")
	}
	// An earlier version comes back as a new one, and nothing is ready any more.
	call(author, 404, "POST", one+"/versions", fmt.Sprintf(`{"id":%q,"basedOn":2,"bringBack":7}`, uuid.New()))
	call(author, 204, "POST", one+"/versions", fmt.Sprintf(`{"id":%q,"basedOn":2,"bringBack":1}`, uuid.New()))
	if d := look(author, ""); d.Version != 3 || d.Summary.Ready || d.Summary.Open != 1 || d.Blocks[0].State != "sourced" {
		t.Errorf("%+v", d)
	}
	if got := call(author, 200, "GET", one+"/versions", ""); !strings.Contains(got, `"copyOf":1`) || strings.Count(got, `"version":`) != 3 {
		t.Error(got)
	}

	// Two files: a clean one and a working copy.
	words := func(query string) string {
		all, err := docx.Read([]byte(call(author, 200, "GET", one+"/export"+query, "")))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range all {
			out = append(out, p.Text)
		}
		return strings.Join(out, "|")
	}
	if got := words(""); strings.Contains(got, "[") || !strings.Contains(got, "not ready") {
		t.Errorf("the file: %s", got)
	}
	if got := words("?sources=true"); !strings.Contains(got, "2024. [1]|[Check this] We ask") || !strings.Contains(got, "contract.pdf, page 2") {
		t.Errorf("the working copy: %s", got)
	}

	// Once added, the matter has it. A viewer still changes nothing.
	for range 2 {
		call(author, 204, "POST", one+"/add", "")
	}
	for _, who := range []uuid.UUID{owner, viewer} {
		if d := look(who, ""); d.Summary.Mine || !d.Summary.Added {
			t.Errorf("%+v", d.Summary)
		}
		call(who, 200, "GET", one+"/export", "")
	}
	call(viewer, 404, "POST", one+"/versions", save(uuid.New(), 3, "x", "x"))
	call(viewer, 404, "PUT", one+"/ready", ready(false, 3))
	for _, who := range []uuid.UUID{stranger, boss} {
		call(who, 404, "GET", one, "")
	}
	call(owner, 204, "POST", one+"/versions", save(uuid.New(), 3, "Letter", "Ours."))
	sql("DELETE FROM core.matter_members WHERE person_id=$1", author)
	call(author, 404, "GET", one, "") // off the matter, off its documents
}
