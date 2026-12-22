package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// wall puts one up and returns its ID.
func (o *testFirm) wall(want int, by uuid.UUID, side string, who uuid.UUID, what string, target uuid.UUID) string {
	o.t.Helper()
	id := uuid.NewString()
	o.ok(want, by, "POST", "/ethical-walls", fmt.Sprintf(`{"id":%q,%q:%q,%q:%q,"reason":"acted for the other side"}`, id, side, who, what, target))
	return id
}

func TestWallsKeepPeopleApart(t *testing.T) {
	o := newOffice(t)
	matter := "/matters/" + o.matter.String()
	for name, who := range map[string]uuid.UUID{"owner": o.asha, "viewer": o.vera, "outsider": o.omar} {
		if got, _ := o.call(who, "GET", "/ethical-walls", ""); got != 404 {
			t.Errorf("%s got %d for the list of walls", name, got)
		}
		if got, _ := o.call(who, "GET", "/wall-targets?name=ma", ""); got != 404 {
			t.Errorf("%s got %d for names of matters", name, got)
		}
		o.wall(404, who, "personId", o.vera, "matterId", o.matter)
	}
	o.ok(200, o.vera, "GET", matter, "")
	id := o.wall(204, o.boss, "personId", o.vera, "matterId", o.matter)
	o.ok(404, o.vera, "GET", matter, "")
	o.wall(409, o.boss, "personId", o.vera, "matterId", o.matter)
	o.wall(404, o.eve, "personId", o.vera, "matterId", o.matter) // another firm's admin
	if got, _ := o.call(o.boss, "GET", matter, ""); got != 404 {
		t.Error("adding a wall showed the admin the matter")
	}

	// The owner learns that Vera cannot open it, and not why. Others learn nothing.
	if got := o.ok(200, o.asha, "GET", matter+"/access", ""); strings.Count(got, `"keptOut":true`) != 1 || strings.Contains(got, "other side") {
		t.Errorf("the owner sees %s", got)
	}
	o.ok(204, o.asha, "PUT", matter+"/members/"+o.omar.String(), `{"role":"editor"}`)
	if got := o.ok(200, o.omar, "GET", matter+"/access", ""); strings.Contains(got, `"keptOut":true`) {
		t.Errorf("an editor was told: %s", got)
	}

	got := o.ok(200, o.boss, "GET", "/ethical-walls", "")
	if !strings.Contains(got, id) || !strings.Contains(got, `"who":"Vera"`) || !strings.Contains(got, `"target":"Matter"`) || !strings.Contains(got, `"createdBy":"Boss"`) {
		t.Errorf("the list says %s", got)
	}
	if got := o.ok(200, o.eve, "GET", "/ethical-walls", ""); !strings.Contains(got, `"walls":[]`) {
		t.Errorf("another firm sees %s", got)
	}
	o.ok(404, o.eve, "DELETE", "/ethical-walls/"+id, "")
	o.ok(404, o.asha, "DELETE", "/ethical-walls/"+id, "")
	o.ok(204, o.boss, "DELETE", "/ethical-walls/"+id, "")
	o.ok(404, o.boss, "DELETE", "/ethical-walls/"+id, "")
	o.ok(200, o.vera, "GET", matter, "")
	o.wall(204, o.boss, "personId", o.vera, "matterId", o.matter) // the same wall again, after it was lifted
	var kept, logged int
	if err := o.admin.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM core.ethical_walls WHERE lifted_by=$1 AND reason<>''), (SELECT count(*) FROM core.activity WHERE action LIKE 'wall.%' AND detail::text NOT LIKE '%other side%')`, o.boss).Scan(&kept, &logged); err != nil || kept != 1 || logged != 3 {
		t.Errorf("%d lifted walls were kept and %d entries logged, %v", kept, logged, err)
	}

	o.ok(400, o.boss, "POST", "/ethical-walls", fmt.Sprintf(`{"id":%q,"personId":%q,"reason":"x"}`, uuid.New(), o.omar))
	o.ok(400, o.boss, "POST", "/ethical-walls", fmt.Sprintf(`{"id":%q,"personId":%q,"groupId":%q,"clientId":%q,"reason":"x"}`, uuid.New(), o.omar, uuid.New(), o.client))
	o.ok(400, o.boss, "POST", "/ethical-walls", fmt.Sprintf(`{"id":%q,"personId":%q,"clientId":%q,"reason":" "}`, uuid.New(), o.omar, o.client))
	o.wall(400, o.boss, "personId", o.eve, "clientId", o.client) // a person of another firm
	o.wall(404, o.boss, "personId", o.omar, "clientId", uuid.New())
}

func TestWallsForGroups(t *testing.T) {
	o := newOffice(t)
	matter, group := "/matters/"+o.matter.String(), uuid.New()
	at := "/groups/" + group.String()
	o.ok(204, o.boss, "PUT", at, `{"name":"Tax"}`)
	o.ok(204, o.boss, "PUT", at+"/members/"+o.vera.String(), "")
	id := o.wall(204, o.boss, "groupId", group, "clientId", o.client)
	if o.role(o.vera) != "none" {
		t.Error("the group's member still gets in")
	}
	// Whoever joins is kept out too, also from the client's future matters.
	o.ok(204, o.asha, "PUT", matter+"/members/"+o.omar.String(), `{"role":"editor"}`)
	o.ok(204, o.boss, "PUT", at+"/members/"+o.omar.String(), "")
	o.ok(404, o.omar, "GET", matter, "")
	o.ok(204, o.asha, "PUT", matter+"/groups/"+group.String(), `{"role":"viewer"}`)
	if got := o.ok(200, o.asha, "GET", matter+"/access", ""); !strings.Contains(got, `"keptOut":2`) {
		t.Errorf("the owner sees %s", got)
	}
	o.ok(404, o.omar, "POST", "/matters", fmt.Sprintf(`{"clientId":%q,"name":"New","kind":"contract"}`, o.client))
	o.ok(400, o.boss, "DELETE", at, "") // a wall uses it
	o.ok(204, o.boss, "DELETE", at+"/members/"+o.omar.String(), "")
	o.ok(200, o.omar, "GET", matter, "")
	o.ok(204, o.boss, "DELETE", "/ethical-walls/"+id, "")
	o.ok(200, o.vera, "GET", matter, "")
	o.ok(204, o.boss, "DELETE", at, "")
	var kept int
	if err := o.admin.QueryRow(context.Background(), "SELECT count(*) FROM core.ethical_walls WHERE old_group=$1 AND lifted_at IS NOT NULL", group).Scan(&kept); err != nil || kept != 1 {
		t.Errorf("the record of the lifted wall is gone: %d, %v", kept, err)
	}
}

// An admin behind a wall learns nothing about it here and cannot get around it.
func TestAnAdminCannotLiftTheirOwnWall(t *testing.T) {
	o := newOffice(t)
	matter, group := "/matters/"+o.matter.String(), uuid.New()
	at := "/groups/" + group.String()
	o.ok(204, o.boss, "PUT", "/people/"+o.omar.String(), `{"name":"Omar","isAdmin":true,"active":true}`)
	o.wall(400, o.boss, "personId", o.boss, "clientId", o.client)
	o.ok(204, o.boss, "PUT", at, `{"name":"Tax"}`)
	o.ok(204, o.omar, "PUT", at+"/members/"+o.boss.String(), "")
	o.wall(400, o.boss, "groupId", group, "clientId", o.client)
	id := o.wall(204, o.omar, "groupId", group, "clientId", o.client)
	other := o.wall(204, o.omar, "personId", o.vera, "matterId", o.matter)
	if got := o.ok(200, o.boss, "GET", "/ethical-walls", ""); !strings.Contains(got, `"walls":[]`) {
		t.Errorf("the admin sees the wall: %s", got)
	}
	if got := o.ok(200, o.boss, "GET", "/wall-targets?name=Ma", ""); !strings.Contains(got, `"targets":[]`) {
		t.Errorf("the admin finds the matter by name: %s", got)
	}
	o.ok(404, o.boss, "DELETE", "/ethical-walls/"+id, "")
	o.ok(404, o.boss, "DELETE", "/ethical-walls/"+other, "") // it would show that the matter exists
	o.wall(404, o.boss, "personId", o.asha, "matterId", o.matter)
	o.ok(400, o.boss, "DELETE", at+"/members/"+o.boss.String(), "")
	o.ok(400, o.boss, "DELETE", at, "")
	o.ok(204, o.asha, "PUT", matter+"/members/"+o.boss.String(), `{"role":"owner"}`)
	o.ok(404, o.boss, "GET", matter, "")
	if got := o.ok(200, o.omar, "GET", "/ethical-walls", ""); strings.Count(got, `"id"`) != 2 {
		t.Errorf("the other admin sees %s", got)
	}
}

func TestFindingWhatAWallIsFor(t *testing.T) {
	o := newOffice(t)
	var found EthicalWallTargetList
	if err := json.Unmarshal([]byte(o.ok(200, o.boss, "GET", "/wall-targets?name=MAT", "")), &found); err != nil || len(found.Targets) != 1 || *found.Targets[0].MatterId != o.matter || found.Targets[0].ClientName != "Client" {
		t.Errorf("found %+v, %v", found, err)
	}
	if got := o.ok(200, o.boss, "GET", "/wall-targets?name=%25%25", ""); !strings.Contains(got, `"targets":[]`) {
		t.Errorf("a wildcard lists everything: %s", got)
	}
	if got := o.ok(200, o.eve, "GET", "/wall-targets?name=mat", ""); !strings.Contains(got, `"targets":[]`) {
		t.Errorf("another firm finds %s", got)
	}
	o.ok(400, o.boss, "GET", "/wall-targets?name=m", "")
}

// Joining a group and walling it off at the same moment must never let anyone slip through.
func TestJoiningAGroupWhileItGetsAWall(t *testing.T) {
	o := newOffice(t)
	for range 25 {
		group := uuid.New()
		at := "/groups/" + group.String()
		o.ok(204, o.boss, "PUT", at, fmt.Sprintf(`{"name":%q}`, group))
		var wg sync.WaitGroup
		var id string
		wg.Go(func() { o.ok(204, o.boss, "PUT", at+"/members/"+o.vera.String(), "") })
		wg.Go(func() { id = o.wall(204, o.boss, "groupId", group, "matterId", o.matter) })
		wg.Wait()
		if o.role(o.vera) != "none" {
			t.Fatal("she slipped past the wall")
		}
		o.ok(204, o.boss, "DELETE", "/ethical-walls/"+id, "")
		if o.role(o.vera) != "viewer" {
			t.Fatal("lifting the wall did not give her back her role")
		}
	}
}
