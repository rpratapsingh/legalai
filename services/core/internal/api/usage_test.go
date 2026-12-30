package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/usage"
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
	if len(u.Matters) != 2 || u.Matters[1].Name != "Without a matter" || u.Matters[1].Tokens != 20 {
		t.Errorf("a question of law is not a deleted matter: %+v", u.Matters)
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
			return usage.Check(context.Background(), tx)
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

// A big month: the 50 that used most come one by one, the rest added up, and
// nothing is lost. A wall through a group hides a matter as well as one on a person.
func TestUsageSendsTheTopFiftyAndAddsUpTheRest(t *testing.T) {
	o := newOffice(t)
	total := 0
	var walled uuid.UUID
	for i := 1; i <= 60; i++ {
		who, matter := uuid.New(), uuid.New()
		o.sql("INSERT INTO core.people (id,firm_id,email,name) VALUES ($1,$2,$3,$4)", who, o.firm, fmt.Sprintf("p%d@f.test", i), fmt.Sprintf("Person %02d", i))
		o.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,$4,'contract')", matter, o.firm, o.client, fmt.Sprintf("Matter %02d", i))
		o.used(o.firm, who, matter, "drafting", 100*i)
		total += 100 * i
		if i == 60 {
			walled = matter
		}
	}
	o.used(o.firm, o.asha, uuid.Nil, "embedding", 7)  // outside any matter
	o.used(o.firm, o.asha, uuid.New(), "drafting", 8) // its matter is erased
	total += 15
	second := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,'second@f.test',true)", second, o.firm)
	group := uuid.New()
	o.sql("INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'Admins two')", group, o.firm)
	o.sql("INSERT INTO core.group_members VALUES ($1,$2,$3)", o.firm, group, second)
	o.wall(204, o.boss, "groupId", group, "matterId", walled)

	at := func(who uuid.UUID, query string) (u Usage) {
		t.Helper()
		if err := json.Unmarshal([]byte(o.ok(200, who, "GET", "/usage"+query, "")), &u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	read := func(who uuid.UUID) Usage { return at(who, "") }
	sum := func(lines []UsageLine, more *UsageMore) (n int64) {
		for _, l := range lines {
			n += l.Tokens
		}
		if more != nil {
			n += more.Tokens
		}
		return n
	}
	for _, who := range []uuid.UUID{o.boss, second} {
		u := read(who)
		if u.Tokens != int64(total) || sum(u.People, u.MorePeople) != u.Tokens || sum(u.Matters, u.MoreMatters) != u.Tokens {
			t.Errorf("the lines do not add up to %d: people %d, matters %d", u.Tokens, sum(u.People, u.MorePeople), sum(u.Matters, u.MoreMatters))
		}
		if len(u.People) != 50 || u.People[0].Name != "Person 60" || u.MorePeople == nil || u.MorePeople.Count != 11 {
			t.Errorf("people: %d lines, first %q, more %+v", len(u.People), u.People[0].Name, u.MorePeople)
		}
	}
	has := func(lines []UsageLine, name string, tokens int64) bool {
		return slices.ContainsFunc(lines, func(l UsageLine) bool { return strings.HasPrefix(l.Name, name) && l.Tokens == tokens })
	}
	all := read(o.boss)
	if all.Matters[0].Name != "Matter 60" || all.MoreMatters == nil || all.MoreMatters.Count != 10 || !has(all.Matters, "Deleted matters", 8) || !has(all.Matters, "Without a matter", 7) {
		t.Errorf("the admin's matters: first %q, more %+v", all.Matters[0].Name, all.MoreMatters)
	}
	// The next page, and a search, each with what is left added up.
	next := at(o.boss, "?peoplePage=2")
	if len(next.People) != 11 || next.People[0].Name != "Person 10" || next.PeopleFound != 61 || next.MorePeople == nil || next.MorePeople.Count != 50 || sum(next.People, next.MorePeople) != next.Tokens {
		t.Errorf("page two: %d people from %q, found %d, more %+v", len(next.People), next.People[0].Name, next.PeopleFound, next.MorePeople)
	}
	found := at(o.boss, "?matters=matter%200")
	if len(found.Matters) != 9 || found.MattersFound != 9 || found.MoreMatters != nil || found.Matters[0].Name != "Matter 09" {
		t.Errorf("a search for matter 0: %d lines, found %d, more %+v", len(found.Matters), found.MattersFound, found.MoreMatters)
	}
	if odd := at(o.boss, "?matters=%25&people=_"); len(odd.Matters) != 0 || len(odd.People) != 0 {
		t.Errorf("%% and _ were taken as patterns: %d matters, %d people", len(odd.Matters), len(odd.People))
	}
	if hid := at(second, "?matters=Matter%2060"); len(hid.Matters) != 0 || hid.MattersFound != 0 {
		t.Errorf("a walled matter was found by its name: %+v", hid.Matters)
	}
	walledOff := read(second)
	if slices.ContainsFunc(walledOff.Matters, func(l UsageLine) bool { return l.Name == "Matter 60" }) ||
		!slices.ContainsFunc(walledOff.Matters, func(l UsageLine) bool { return l.Name == "Restricted matters" && l.Tokens == 6000 }) {
		t.Errorf("behind a group's wall the admin sees %+v", walledOff.Matters)
	}
}
