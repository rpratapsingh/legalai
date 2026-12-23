package migrations_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// The clients rule is one set-based condition, for speed. It must show each
// person exactly the clients core.can_see_client allows, in every case below.
func TestTheClientsRuleAgreesWithTheFullCheck(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	firm := w.asha.FirmID()
	person := func(name string) authz.AccessScope {
		s := scope(t, firm, uuid.New())
		w.setupSQL("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,$3)", s.PersonID(), firm, name+"@example.test")
		return s
	}
	carol, dev, fran, gina, hari := person("carol"), person("dev"), person("fran"), person("gina"), person("hari")
	client := func(by authz.AccessScope, name string) uuid.UUID {
		id := uuid.New()
		w.must(w.exec(by, "INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,$3,$4)", id, firm, name, by.PersonID()))
		return id
	}
	matter := func(by authz.AccessScope, of uuid.UUID) uuid.UUID {
		id := uuid.New()
		w.must(w.exec(by, "SELECT core.create_matter($1,$2,'A matter','contract','','','')", id, of))
		return id
	}
	add := func(m uuid.UUID, who authz.AccessScope) {
		w.must(w.exec(w.asha, "SELECT core.set_member($1,$2,'editor')", m, who.PersonID()))
	}
	wall := func(who *authz.AccessScope, group *uuid.UUID, client, matter *uuid.UUID) {
		var p *uuid.UUID
		if who != nil {
			id := who.PersonID()
			p = &id
		}
		w.must(w.exec(w.boss, "SELECT core.add_wall(gen_random_uuid(),$1,$2,$3,$4,'an invented conflict')", p, group, client, matter))
	}

	empty := client(w.bilal, "Empty, made by Bilal")     // seen by its maker through the rare branch
	walledEmpty := client(carol, "Empty, made by Carol") // its maker is walled from it
	wall(&carol, nil, &walledEmpty, nil)
	d := client(w.asha, "Client D")
	m2 := matter(w.asha, d)
	add(m2, dev)
	group := uuid.New() // Fran sees D only through a group, which is then walled from D
	w.setupSQL("INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'Team')", group, firm)
	w.setupSQL("INSERT INTO core.group_members VALUES ($1,$2,$3)", firm, group, fran.PersonID())
	w.setupSQL("INSERT INTO core.matter_groups VALUES ($1,$2,$3,'viewer')", firm, m2, group)
	wall(nil, &group, &d, nil)
	m3 := matter(w.asha, w.client) // Hari is walled from one matter of the client and on another
	add(w.matter, hari)
	add(m3, hari)
	wall(&hari, nil, nil, &w.matter)
	add(w.matter, gina) // Gina leaves the firm
	w.setupSQL("UPDATE core.people SET active=false WHERE id=$1", gina.PersonID())

	var all []uuid.UUID
	w.must(w.admin.QueryRow(ctx, "SELECT array_agg(id) FROM core.clients").Scan(&all))
	seen := func(s authz.AccessScope) (rule, full []uuid.UUID) {
		w.must(w.db.Read(ctx, s, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, "SELECT coalesce(array_agg(id ORDER BY id), '{}') FROM core.clients").Scan(&rule); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT coalesce(array_agg(id ORDER BY id), '{}') FROM unnest($1::uuid[]) id WHERE core.can_see_client(id)", all).Scan(&full)
		}))
		return rule, full
	}
	want := map[string]struct {
		s    authz.AccessScope
		sees []uuid.UUID
	}{
		"asha, who made three":                {w.asha, []uuid.UUID{w.client, d}},
		"bilal, maker of an empty client":     {w.bilal, []uuid.UUID{empty}},
		"carol, walled from her own":          {carol, nil},
		"dev, on one matter of D":             {dev, []uuid.UUID{d}},
		"fran, whose group is walled from D":  {fran, nil},
		"gina, who left":                      {gina, nil},
		"hari, walled from one matter of two": {hari, []uuid.UUID{w.client}},
		"the admin":                           {w.boss, nil},
		"someone of another firm":             {w.outsider, nil},
	}
	for who, c := range want {
		rule, full := seen(c.s)
		if !slices.Equal(rule, full) {
			t.Errorf("%s: the rule shows %v, the full check %v", who, rule, full)
		}
		expect := slices.Clone(c.sees)
		slices.SortFunc(expect, func(a, b uuid.UUID) int { return compare(a, b) })
		if !slices.Equal(rule, expect) && !(len(rule) == 0 && len(expect) == 0) {
			t.Errorf("%s: sees %v, want %v", who, rule, expect)
		}
	}
}

func compare(a, b uuid.UUID) int {
	for i := range a {
		if a[i] != b[i] {
			return int(a[i]) - int(b[i])
		}
	}
	return 0
}
