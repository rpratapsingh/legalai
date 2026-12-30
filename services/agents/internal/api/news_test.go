package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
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

func TestFinishedWorkIsNews(t *testing.T) {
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
	firm, client, matter, asha, bilal := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@example.test'),($2,$3,'b@example.test')", asha, bilal, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, asha)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'editor')", firm, matter, asha, bilal)

	thread, table, review, draft := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	task := func(status, body, ago string) {
		sql(`INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,recipe,recipe_version,status,finished_at)
			VALUES (gen_random_uuid(),$1,$2,$3,$4,$5,false,'assistant',1,$6,now()-$7::interval)`, firm, matter, thread, asha, body, status, ago)
	}
	task("answered", "Is the notice valid?", "1 hour")
	task("failed", "Compare the deeds", "2 hours")
	task("stopped", "I stopped this myself", "1 hour")
	task("answered", "Long ago", "20 days")
	sql("INSERT INTO agents.tables (id,firm_id,matter_id,title,recipe_version,started_by) VALUES ($1,$2,$3,'Leases',1,$4)", table, firm, matter, asha)
	sql("INSERT INTO agents.table_fills (id,firm_id,matter_id,table_id,started_by,status,finished_at) VALUES (gen_random_uuid(),$1,$2,$3,$4,'done',now()-interval '3 hours')", firm, matter, table, asha)
	sql("INSERT INTO agents.contract_reviews (id,firm_id,matter_id,file_id,file_name,pages,item_id,version_id,playbook,recipe_version,started_by) VALUES ($1,$2,$3,$1,'supply.docx',3,$1,$1,'Supply',1,$4)", review, firm, matter, asha)
	sql("INSERT INTO agents.contract_runs (id,firm_id,matter_id,review_id,started_by,status,finished_at) VALUES (gen_random_uuid(),$1,$2,$3,$4,'done',now()-interval '4 hours')", firm, matter, review, asha)
	sql("INSERT INTO agents.drafts (id,firm_id,matter_id,title,item_id,version_id,template,recipe_version,started_by) VALUES ($1,$2,$3,'Notice',$1,$1,'Notice',1,$4)", draft, firm, matter, asha)
	sql("INSERT INTO agents.draft_runs (id,firm_id,matter_id,draft_id,started_by,status,finished_at) VALUES (gen_random_uuid(),$1,$2,$3,$4,'done',now()-interval '5 hours')", firm, matter, draft, asha)
	// One search for problems was asked for, the other belongs to the case summary.
	var asked, inside, dates = uuid.New(), uuid.New(), uuid.New()
	for id, ago := range map[uuid.UUID]string{asked: "6 hours", inside: "7 hours"} {
		sql("INSERT INTO agents.problem_runs (id,firm_id,matter_id,started_by,recipe_version,status,finished_at) VALUES ($1,$2,$3,$4,1,'done',now()-$5::interval)", id, firm, matter, asha, ago)
	}
	sql("INSERT INTO agents.chronology_runs (id,firm_id,matter_id,started_by,recipe,recipe_version,ask_first,status,finished_at) VALUES ($1,$2,$3,$4,'chronology',1,false,'finished',now()-interval '7 hours')", dates, firm, matter, asha)
	sql("INSERT INTO agents.briefs (id,firm_id,matter_id,started_by,status,chronology_run,problem_run,finished_at) VALUES (gen_random_uuid(),$1,$2,$3,'done',$4,$5,now()-interval '7 hours')", firm, matter, asha, dates, inside)

	pub, key, _ := ed25519.GenerateKey(nil)
	with := func(c briefCore) http.Handler {
		return New(Needs{DB: db, Core: c, Decisions: decisions{}, Jobs: &log{}, Key: pub})
	}
	h := with(briefCore{ready: []string{review.String()}}) // the contract's file
	call := func(who uuid.UUID, want int, method, path, body string) (out WaitingList) {
		t.Helper()
		r := httptest.NewRequest(method, "/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		token, _ := authz.Issue(key, firm, who, time.Now())
		r.Header.Set(authz.Header, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s answered %d: %s", method, path, w.Code, w.Body)
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	mine := call(asha, 200, "GET", "/waiting", "")
	var got []string
	for _, n := range mine.News {
		line := string(n.Kind) + " " + n.Title
		if n.Failed {
			line += " failed"
		}
		got = append(got, strings.TrimSpace(line))
	}
	want := "task Is the notice valid?|task Compare the deeds failed|table Leases|contract_review supply.docx|draft Notice|problems|case_summary"
	if strings.Join(got, "|") != want {
		t.Errorf("news:\n%s\nwant\n%s", strings.Join(got, "|"), want)
	}
	if mine.News[0].Id != thread || mine.News[2].Id != table || mine.News[3].Id != review || mine.News[4].Id != draft {
		t.Error("a line of news does not lead to what finished")
	}
	if n := len(call(bilal, 200, "GET", "/waiting", "").News); n != 0 {
		t.Errorf("a colleague is told of %d things that Asha started", n)
	}

	// A paper that was given long ago is new when its file is read, and first in the list.
	paper, file := uuid.New(), uuid.New()
	sql(`INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by,review,reviewed_by,reviewed_at,answered_by)
		VALUES ($1,$2,$3,'missing_paper','high','Annexure B','[]','lawyer','accepted',$4,now()-interval '9 hours',$5)`, paper, firm, matter, bilal, file)
	read := time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	h = with(briefCore{ready: []string{file.String()}, since: read})
	late := call(asha, 200, "GET", "/waiting", "").News
	if len(late) == 0 || late[0].Id != paper || !late[0].At.Equal(read) {
		t.Errorf("the paper is not new from when it was read: %+v", late)
	}
	for _, n := range late {
		if n.Kind == NewsKindContractReview {
			t.Error("the name of a file in the trash is still told")
		}
	}
	// Without core the rest still shows.
	h = with(briefCore{down: true})
	if n := len(call(asha, 200, "GET", "/waiting", "").News); n != 6 {
		t.Errorf("without core %d lines are left, want the 6 that name no file", n)
	}

	// Seen moves forward only, never past now, and for one person.
	seen := func(who uuid.UUID, at time.Time) time.Time {
		t.Helper()
		call(who, 204, "POST", "/waiting/seen", `{"until":"`+at.Format(time.RFC3339Nano)+`"}`)
		return call(who, 200, "GET", "/waiting", "").SeenUntil
	}
	now := time.Now()
	if at := seen(asha, now.Add(time.Hour)); at.After(time.Now().Add(time.Minute)) {
		t.Errorf("what is still to come counts as seen: %s", at)
	}
	if at := seen(asha, now.Add(-time.Hour)); at.Before(now.Add(-time.Minute)) {
		t.Errorf("seen moved back to %s", at)
	}
	if at := call(bilal, 200, "GET", "/waiting", "").SeenUntil; at.After(now.Add(-24 * time.Hour)) {
		t.Errorf("Bilal has seen what Asha saw: %s", at)
	}

	sql("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", firm, asha, matter, bilal)
	if n := len(call(asha, 200, "GET", "/waiting", "").News); n != 0 {
		t.Errorf("behind a wall %d lines of news are left", n)
	}
}
