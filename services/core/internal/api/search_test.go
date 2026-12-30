package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestSearchFindsOnlyWhatAPersonCanOpen(t *testing.T) {
	o := newOffice(t)
	o.sql("UPDATE core.matters SET name='Pump supply dispute', matter_number='AR-17' WHERE id=$1", o.matter)
	file := func(name, title, status string) uuid.UUID {
		id := uuid.New()
		o.sql("INSERT INTO core.files (id,firm_id,matter_id,name,title,bytes,status,uploaded_by) VALUES ($1,$2,$3,$4,$5,1,$6,$7)", id, o.firm, o.matter, name, title, status, o.asha)
		return id
	}
	deed := file("scan-0041.pdf", "Purchase deed", "ready")
	file("purchase-draft.pdf", "", "failed")
	find := func(who uuid.UUID, words string) (f Found) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"query": words})
		if err := json.Unmarshal([]byte(o.ok(200, who, "POST", "/search", string(body))), &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	for _, words := range []string{"PUMP", "dispute pump", "client", "ar-17", "client pump"} {
		if f := find(o.asha, words); len(f.Matters) != 1 || f.Matters[0].Id != o.matter || f.Matters[0].ClientName != "Client" {
			t.Errorf("%q found %+v", words, f)
		}
	}
	for _, words := range []string{"purchase", "0041"} {
		if f := find(o.vera, words); len(f.Files) != 1 || f.Files[0].Id != deed || f.Files[0].MatterName != "Pump supply dispute" {
			t.Errorf("%q found %+v", words, f)
		}
	}
	for _, words := range []string{"pump zebra", "100%", "p_mp"} {
		if f := find(o.asha, words); len(f.Matters)+len(f.Files) != 0 {
			t.Errorf("%q found %+v", words, f)
		}
	}
	// A colleague off the matter, an admin, and another firm find nothing.
	for name, who := range map[string]uuid.UUID{"a colleague": o.omar, "an admin": o.boss, "another firm": o.eve} {
		if f := find(who, "pump"); len(f.Matters)+len(f.Files) != 0 {
			t.Errorf("%s finds %+v", name, f)
		}
		if f := find(who, "purchase"); len(f.Files) != 0 {
			t.Errorf("%s finds a file: %+v", name, f)
		}
	}
	o.ok(400, o.asha, "POST", "/search", `{"query":" p "}`)
	o.ok(400, o.asha, "POST", "/search", `{"query":"`+strings.Repeat("x", 201)+`"}`)

	o.ok(204, o.asha, "PUT", "/matters/"+o.matter.String()+"/trash/"+deed.String(), "")
	if f := find(o.vera, "purchase"); len(f.Files) != 0 {
		t.Errorf("a file in the trash is found: %+v", f)
	}
	o.sql("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", o.firm, o.vera, o.matter, o.boss)
	if f := find(o.vera, "pump"); len(f.Matters) != 0 {
		t.Errorf("a wall does not hold: %+v", f)
	}
}

func TestSignOutEverywhereEndsOnlyMySessions(t *testing.T) {
	o := newOffice(t)
	for i, who := range []uuid.UUID{o.asha, o.asha, o.vera} {
		o.sql("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ($1,$2,$3)", []byte{byte(i)}, o.firm, who)
	}
	left := func(who uuid.UUID) (n int) {
		t.Helper()
		if err := o.admin.QueryRow(context.Background(), "SELECT count(*) FROM core.sessions WHERE person_id=$1", who).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	o.ok(204, o.asha, "DELETE", "/sessions", "")
	if left(o.asha) != 0 || left(o.vera) != 1 {
		t.Errorf("Asha has %d sessions left, Vera %d", left(o.asha), left(o.vera))
	}
	if got := o.ok(200, o.boss, "GET", "/activity", ""); !strings.Contains(got, "Signed out everywhere") {
		t.Errorf("the activity log says %s", got)
	}
}
