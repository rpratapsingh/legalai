package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// plain is the access everyone should have, counted without core.refresh_access:
// members and groups, less walls on a person or their group, matters in the trash
// and people who have left.
const plain = `
	WITH given AS (
	  SELECT firm_id, matter_id, person_id, role FROM core.matter_members
	  UNION ALL SELECT mg.firm_id, mg.matter_id, gm.person_id, mg.role FROM core.matter_groups mg JOIN core.group_members gm USING (firm_id, group_id))
	SELECT coalesce(string_agg(person_id || ' ' || matter_id || ' ' || role, ',' ORDER BY person_id, matter_id), '') FROM (
	  SELECT g.person_id, g.matter_id, (ARRAY['owner','editor','viewer'])[min(array_position(ARRAY['owner','editor','viewer'], g.role))] AS role
	  FROM given g JOIN core.matters m ON m.firm_id = g.firm_id AND m.id = g.matter_id JOIN core.people u ON u.firm_id = g.firm_id AND u.id = g.person_id AND u.active
	  WHERE NOT EXISTS (SELECT 1 FROM core.ethical_walls w WHERE w.firm_id = g.firm_id AND w.lifted_at IS NULL AND (w.matter_id = m.id OR w.client_id = m.client_id)
	      AND (w.person_id = g.person_id OR w.group_id IN (SELECT x.group_id FROM core.group_members x WHERE x.firm_id = g.firm_id AND x.person_id = g.person_id)))
	    AND NOT EXISTS (SELECT 1 FROM core.deletions d WHERE d.firm_id = g.firm_id AND d.matter_id = m.id AND d.file_id IS NULL AND d.state IN ('trash','erasing'))
	  GROUP BY g.person_id, g.matter_id) x`

const stored = `SELECT coalesce(string_agg(person_id || ' ' || matter_id || ' ' || role, ',' ORDER BY person_id, matter_id), '') FROM core.matter_access`

func TestAccessIsRebuiltToTheSameAnswer(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	firm := w.asha.FirmID()
	agree := func(why string) {
		t.Helper()
		var want, got string
		w.must(w.admin.QueryRow(ctx, plain).Scan(&want))
		w.must(w.admin.QueryRow(ctx, stored).Scan(&got))
		if want != got {
			t.Errorf("%s: access is\n%s\nwant\n%s", why, got, want)
		}
	}
	person := func(name string) authz.AccessScope {
		s := scope(t, firm, uuid.New())
		w.setupSQL("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,$3)", s.PersonID(), firm, name+"@example.test")
		return s
	}
	carol, dev := person("carol"), person("dev")
	second := uuid.New()
	w.must(w.create(w.asha, second))
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.must(w.exec(w.asha, "SELECT core.set_member($1,$2,'viewer')", second, w.bilal.PersonID()))
	agree("members")
	group := uuid.New()
	w.setupSQL("INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'Team')", group, firm)
	w.setupSQL("INSERT INTO core.group_members VALUES ($1,$2,$3),($1,$2,$4)", firm, group, carol.PersonID(), w.bilal.PersonID())
	w.setupSQL("INSERT INTO core.matter_groups VALUES ($1,$2,$3,'owner')", firm, second, group)
	agree("a group gives more than a membership")
	w.must(w.exec(w.boss, "SELECT core.add_wall(gen_random_uuid(),NULL,$1,NULL,$2,'x')", group, w.matter))
	agree("a group walled from one matter")
	w.must(w.exec(w.boss, "SELECT core.add_wall(gen_random_uuid(),$1,NULL,$2,NULL,'x')", dev.PersonID(), w.client))
	w.must(w.exec(w.asha, "SELECT core.set_member($1,$2,'editor')", w.matter, dev.PersonID()))
	agree("a person walled from the client, added anyway")
	w.setupSQL("UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = $1 WHERE group_id = $2", w.boss.PersonID(), group)
	agree("a wall lifted")
	w.must(w.exec(w.boss, "SELECT core.add_wall(gen_random_uuid(),NULL,$1,$2,NULL,'x')", group, w.client))
	agree("a group walled from the whole client")
	w.setupSQL("UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = $1 WHERE group_id = $2 AND lifted_at IS NULL", w.boss.PersonID(), group)
	agree("that wall lifted")
	w.setupSQL("DELETE FROM core.ethical_walls WHERE person_id = $1", dev.PersonID())
	agree("a person's wall removed")
	w.setupSQL("DELETE FROM core.group_members WHERE group_id = $1 AND person_id = $2", group, w.bilal.PersonID())
	agree("leaving a group")
	w.setupSQL("UPDATE core.people SET active = false WHERE id = $1", carol.PersonID())
	agree("someone who left")

	// A rebuild with nothing to change writes nothing.
	before := xmins(t, w.admin)
	w.setupSQL("SELECT core.refresh_access($1, id) FROM core.people WHERE firm_id = $1", firm)
	if after := xmins(t, w.admin); after != before {
		t.Errorf("an unchanged rebuild rewrote rows:\n%s\n%s", before, after)
	}
}

func xmins(t *testing.T, c *pgx.Conn) (out string) {
	t.Helper()
	if err := c.QueryRow(context.Background(), `SELECT coalesce(string_agg(xmin::text, ',' ORDER BY person_id, matter_id), '') FROM core.matter_access`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}
