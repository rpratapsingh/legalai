package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/filejobs"
	"legalai.local/legalai/services/core/internal/work"
)

// briefs stands in for Temporal: which matter was nudged, with which work.
type briefs struct{ got []string }

func (b *briefs) Brief(_ context.Context, matter, work uuid.UUID) error {
	b.got = append(b.got, matter.String()+" "+work.String())
	return nil
}

func (v *vault) raw(person uuid.UUID, code int, method, path, body string) string {
	v.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	token, _ := authz.Issue(v.key, v.firm, person, time.Now())
	r.Header.Set(authz.Header, token)
	w := httptest.NewRecorder()
	v.h.ServeHTTP(w, r)
	if w.Code != code {
		v.t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body.String(), code)
	}
	return w.Body.String()
}

func TestFilesReadNudgeOneBriefUntilItBegins(t *testing.T) {
	v := newVault(t)
	nudged := &briefs{}
	jobs := &filejobs.Server{DB: v.db, Key: v.key, Briefs: nudged}
	w := &work.Server{DB: v.db, Key: v.key}
	ctx := context.Background()
	ready := func(f string) {
		t.Helper()
		if _, err := jobs.ReportProgress(ctx, &corepb.ReportProgressRequest{FileId: f, Status: "ready"}); err != nil {
			t.Fatal(err)
		}
	}
	a, b, slow := v.file(v.matter, "a.pdf", "indexing"), v.file(v.matter, "b.pdf", "indexing"), v.file(v.matter, "slow.pdf", "reading")
	ready(a)
	ready(b)
	if len(nudged.got) != 2 || nudged.got[0] != nudged.got[1] || !strings.HasPrefix(nudged.got[0], v.matter) {
		t.Fatalf("nudged %v", nudged.got)
	}
	first := strings.Fields(nudged.got[0])[1]
	if n := v.one("SELECT count(*) FROM core.work WHERE kind='brief'"); n != "1" {
		t.Errorf("%s pieces of work for one round", n)
	}
	if n := v.one("SELECT count(*) FROM core.activity WHERE action='work.started' AND detail->>'kind'='brief'"); n != "1" {
		t.Errorf("logged %s times", n)
	}
	begin := func(id string, asked bool) *corepb.BeginBriefResponse {
		t.Helper()
		out, err := w.BeginBrief(ctx, &corepb.BeginBriefRequest{WorkId: id, Asked: asked})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := begin(first, false); !got.May || got.Begun || got.Reading != 1 {
		t.Errorf("with a file still being read: %v", got)
	}
	ready(slow)
	if got := begin(first, false); !got.May || !got.Begun || got.Reading != 0 {
		t.Errorf("once all are read: %v", got)
	}
	// Once it has begun, the next file read waits for new work.
	ready(v.file(v.matter, "late.pdf", "indexing"))
	if next := strings.Fields(nudged.got[len(nudged.got)-1])[1]; next == first {
		t.Error("a file read after the round began was given to it")
	}

	// A firm that switched it off: nothing is nudged, and only a lawyer who asks may.
	v.sql("UPDATE core.firms SET auto_work=false WHERE id=$1", v.firm)
	before := len(nudged.got)
	ready(v.file(v.matter, "off.pdf", "indexing"))
	if len(nudged.got) != before {
		t.Error("nudged with the switch off")
	}
	asked := uuid.NewString()
	v.sql("INSERT INTO core.work (id,firm_id,matter_id,started_by,kind) VALUES ($1,$2,$3,$4,'brief')", asked, v.firm, v.matter, v.asha)
	if got := begin(asked, false); got.May {
		t.Error("may with the switch off")
	}
	if got := begin(asked, true); !got.May || !got.Begun {
		t.Errorf("a lawyer who asked: %v", got)
	}
	// Past the monthly limit, not even then.
	v.sql("UPDATE core.firms SET auto_work=true, monthly_tokens=10 WHERE id=$1", v.firm)
	v.sql("INSERT INTO core.usage (firm_id, day, matter_id, person_id, job, model, input_tokens, output_tokens, cached_tokens, calls) VALUES ($1, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $2, 'answer', 'm', 100, 0, 0, 1)", v.firm, v.asha, v.matter)
	again := uuid.NewString()
	v.sql("INSERT INTO core.work (id,firm_id,matter_id,started_by,kind) VALUES ($1,$2,$3,$4,'brief')", again, v.firm, v.matter, v.asha)
	if got := begin(again, true); got.May {
		t.Error("may past the limit")
	}
	v.sql("UPDATE core.work SET ended=true WHERE kind='brief'") // no work waits, so new work would be needed
	before = len(nudged.got)
	ready(v.file(v.matter, "over.pdf", "indexing"))
	if len(nudged.got) != before {
		t.Error("nudged past the limit")
	}
}

func TestMoreAboutAMatter(t *testing.T) {
	v := newVault(t)
	var client Client
	_ = json.Unmarshal([]byte(v.raw(v.asha, 201, "POST", "/v1/clients", `{"name":"Example Pumps"}`)), &client)
	var made CreatedMatter
	_ = json.Unmarshal([]byte(v.raw(v.asha, 201, "POST", "/v1/matters", `{"clientId":"`+client.Id.String()+`","name":"Seals","kind":"litigation","clientGoal":"Recover the price",
		"practiceAreas":["Recovery"," recovery ","Commercial"],"matterNumber":"EP/2025/7","description":"Forty seals","ourSide":"plaintiff"}`)), &made)
	id := made.Id.String()
	get := func() Matter {
		var m Matter
		_ = json.Unmarshal([]byte(v.ok(200, v.asha, "GET", id, "")), &m)
		return m
	}
	if m := get(); m.ClientGoal != "Recover the price" || strings.Join(m.PracticeAreas, ",") != "Recovery,Commercial" || m.MatterNumber != "EP/2025/7" || m.OurSide != "plaintiff" || m.Description != "Forty seals" {
		t.Errorf("made %+v", m)
	}
	v.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", v.firm, id, v.vera)
	v.ok(404, v.vera, "PUT", id+"/details", `{"court":"Bombay High Court"}`)
	v.ok(404, v.bilal, "PUT", id+"/details", `{"court":"Bombay High Court"}`)
	v.ok(400, v.asha, "PUT", id+"/details", `{"practiceAreas":["a","b","c","d","e","f","g","h","i","j","k"]}`)
	v.ok(204, v.asha, "PUT", id+"/details", `{"court":"Bombay High Court"}`)
	if m := get(); m.Court != "Bombay High Court" || m.ClientGoal != "Recover the price" {
		t.Errorf("a change of one field: %+v", m)
	}
	v.ok(204, v.asha, "PUT", id+"/details", `{"practiceAreas":[]}`)
	if m := get(); len(m.PracticeAreas) != 0 {
		t.Errorf("areas %v", m.PracticeAreas)
	}
	if n := v.one("SELECT count(*) FROM core.activity WHERE action='matter.edited' AND matter_id=$1", id); n != "2" {
		t.Errorf("edited %s times", n)
	}
}

func TestOnlyAnAdminSwitchesAutomaticWork(t *testing.T) {
	v := newVault(t)
	v.raw(v.asha, 404, "GET", "/v1/automatic-work", "")
	v.raw(v.asha, 404, "PUT", "/v1/automatic-work", `{"on":false}`)
	v.sql("UPDATE core.people SET is_admin=true WHERE id=$1", v.bilal)
	if got := v.raw(v.bilal, 200, "GET", "/v1/automatic-work", ""); !strings.Contains(got, `"on":true`) {
		t.Errorf("default %s", got)
	}
	v.raw(v.bilal, 204, "PUT", "/v1/automatic-work", `{"on":false}`)
	if got := v.one("SELECT auto_work::text FROM core.firms WHERE id=$1", v.firm); got != "false" {
		t.Errorf("saved %s", got)
	}
	if n := v.one("SELECT count(*) FROM core.activity WHERE action='firm.automatic_work'"); n != "1" {
		t.Errorf("logged %s", n)
	}
}
