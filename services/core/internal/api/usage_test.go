package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (o *testFirm) used(firm, person, matter uuid.UUID, job string, tokens int) {
	o.t.Helper()
	o.sql(`INSERT INTO core.usage (day,firm_id,matter_id,person_id,job,model,calls,input_tokens,output_tokens,cached_tokens) VALUES ((now() AT TIME ZONE 'Asia/Kolkata')::date,$1,$2,$3,$4,'m',1,$5,0,0)
		ON CONFLICT (firm_id,day,matter_id,person_id,job,model) DO UPDATE SET input_tokens=usage.input_tokens+EXCLUDED.input_tokens`, firm, matter, person, job, tokens)
}

func TestUsageAndItsLimit(t *testing.T) {
	o := newOffice(t)
	for _, who := range []uuid.UUID{o.asha, o.vera, o.omar} {
		o.ok(404, who, "GET", "/usage", "")
		o.ok(404, who, "PUT", "/usage-limit", `{"tokens":5}`)
	}
	o.ok(400, o.boss, "PUT", "/usage-limit", `{"tokens":0}`)
	o.ok(400, o.boss, "GET", "/usage?month=2026-13", "")
	o.used(o.firm, o.asha, o.matter, "drafting", 70)
	o.used(o.firm, o.vera, uuid.Nil, "embedding", 20)
	o.used(o.other, o.eve, uuid.New(), "drafting", 5000)
	read := func(who uuid.UUID, path string) (u Usage) {
		t.Helper()
		if err := json.Unmarshal([]byte(o.ok(200, who, "GET", path, "")), &u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	u := read(o.boss, "/usage")
	if u.Tokens != 90 || u.ThisMonth != 90 || u.Limit != nil || len(u.Jobs) != 2 || u.Jobs[0].Name != "drafting" || u.People[0].Name != "Asha" || u.Matters[0].Name != "Matter" || u.Matters[0].Client != "Client" {
		t.Errorf("the admin sees %+v", u)
	}
	if old := read(o.boss, "/usage?month=2020-01"); old.Tokens != 0 || old.ThisMonth != 90 {
		t.Errorf("an old month: %+v", old)
	}

	// One firm's limit does not touch the other's.
	allowed := func(firm uuid.UUID) bool {
		t.Helper()
		err := pgx.BeginFunc(context.Background(), o.admin, func(tx pgx.Tx) error {
			if _, err := tx.Exec(context.Background(), "SELECT set_config('app.firm_id',$1,true)", firm.String()); err != nil {
				return err
			}
			_, err := tx.Exec(context.Background(), "SELECT core.check_usage()")
			return err
		})
		return err == nil
	}
	o.ok(204, o.boss, "PUT", "/usage-limit", `{"tokens":91}`)
	if !allowed(o.firm) {
		t.Error("refused below the limit")
	}
	o.used(o.firm, o.asha, o.matter, "drafting", 1)
	if allowed(o.firm) || !allowed(o.other) {
		t.Errorf("at the limit this firm may go on: %v, the other: %v", allowed(o.firm), allowed(o.other))
	}
	o.ok(204, o.boss, "PUT", "/usage-limit", `{}`)
	if !allowed(o.firm) || read(o.boss, "/usage").Limit != nil {
		t.Error("removing the limit did not help")
	}
	if l := o.log(o.boss, "/activity?kind=access"); len(find(l, "Set the monthly limit to 91 tokens")) != 1 || len(find(l, "Removed the monthly limit")) != 1 {
		t.Errorf("the log says %+v", l.Entries)
	}

	// A matter behind a wall against the admin is counted, not named.
	second := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,'second@f.test',true)", second, o.firm)
	o.wall(204, o.boss, "personId", second, "clientId", o.client)
	if got := o.ok(200, second, "GET", "/usage", ""); strings.Contains(got, `"Matter"`) || strings.Contains(got, `"Client"`) || !strings.Contains(got, "Restricted matters") {
		t.Errorf("the admin behind a wall sees %s", got)
	}
}
