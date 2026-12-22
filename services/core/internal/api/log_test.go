package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (o *testFirm) log(who uuid.UUID, path string) (l Activity) {
	o.t.Helper()
	if err := json.Unmarshal([]byte(o.ok(200, who, "GET", path, "")), &l); err != nil {
		o.t.Fatal(err)
	}
	return l
}

// find returns the entries that say this.
func find(l Activity, what string) (out []ActivityEntry) {
	for _, e := range l.Entries {
		if strings.HasPrefix(e.What, what) {
			out = append(out, e)
		}
	}
	return out
}

func TestWhoReadsTheActivityLog(t *testing.T) {
	o := newOffice(t)
	own := "/matters/" + o.matter.String() + "/activity"
	for _, c := range []struct {
		name        string
		who         uuid.UUID
		firm, owner int
	}{{"owner", o.asha, 404, 200}, {"viewer", o.vera, 404, 404}, {"outsider", o.omar, 404, 404}, {"admin", o.boss, 200, 404}, {"another firm", o.eve, 200, 404}} {
		for path, want := range map[string]int{"/activity": c.firm, "/activity/export": c.firm, own: c.owner, own + "/export": c.owner} {
			if got, text := o.call(c.who, "GET", path, ""); got != want {
				t.Errorf("%s: %s answered %d, want %d: %.200s", c.name, path, got, want, text)
			}
		}
	}
	for _, e := range o.log(o.eve, "/activity").Entries {
		if e.Who != "Eve" {
			t.Errorf("another firm sees %+v", e)
		}
	}
}

func TestWhatTheActivityLogSays(t *testing.T) {
	o := newOffice(t)
	matter := "/matters/" + o.matter.String()
	for range 3 {
		o.ok(200, o.asha, "GET", matter, "") // three times within the hour is one entry
	}
	o.ok(204, o.asha, "PUT", matter+"/members/"+o.omar.String(), `{"role":"editor"}`)
	o.ok(201, o.asha, "POST", matter+"/files", `{"name":"plaint zanzibar.pdf","bytes":10}`)
	o.ok(201, o.asha, "POST", matter+"/folders", `{"name":"zanzibar"}`)
	wall := o.wall(204, o.boss, "personId", o.vera, "matterId", o.matter)

	all := o.log(o.boss, "/activity")
	for what, n := range map[string]int{"Opened the matter": 1, "Put Omar on the matter as editor": 1, "Uploaded a file": 1, "Created a folder": 1, "Put up an ethical wall for Vera": 1} {
		if got := find(all, what); len(got) != n || n == 1 && (got[0].Matter != "Matter" || got[0].Client != "Client") {
			t.Errorf("%q is in the log as %+v", what, got)
		}
	}
	if text := o.ok(200, o.boss, "GET", "/activity", ""); strings.Contains(text, "zanzibar") || strings.Contains(text, "other side") {
		t.Errorf("the log repeats words: %s", text)
	}
	// The owner sees this matter only, and no walls.
	own := o.log(o.asha, matter+"/activity")
	if len(find(own, "Uploaded")) != 1 || len(find(own, "Put up")) != 0 || len(find(own, "Put Omar")) != 1 {
		t.Errorf("the owner sees %+v", own.Entries)
	}

	count := func(query string) int { t.Helper(); return len(o.log(o.boss, "/activity?"+query).Entries) }
	if n := count("kind=files"); n != 2 {
		t.Errorf("%d entries about files", n)
	}
	if n := count("person=" + o.asha.String() + "&kind=access"); n != 1 {
		t.Errorf("%d access changes by Asha", n)
	}
	if n := count("matter=" + o.matter.String() + "&kind=use"); n != 1 {
		t.Errorf("%d uses of the matter", n)
	}
	if n := count("to=2020-01-01"); n != 0 {
		t.Errorf("%d entries before 2020", n)
	}
	o.ok(400, o.boss, "GET", "/activity?kind=everything", "")

	// The second admin is kept from the client: its entries have no name and no
	// details, and the wall itself is not mentioned.
	second := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$2,'second@f.test','Second',true)", second, o.firm)
	o.wall(204, o.boss, "personId", second, "clientId", o.client)
	hidden := o.ok(200, second, "GET", "/activity", "")
	if strings.Contains(hidden, `"Matter"`) || strings.Contains(hidden, `"Client"`) || strings.Contains(hidden, "Omar") || strings.Contains(hidden, "wall for Second") || !strings.Contains(hidden, "A restricted matter") {
		t.Errorf("the admin behind a wall reads %s", hidden)
	}
	if n := len(o.log(second, "/activity?matter="+o.matter.String()).Entries); n != 0 {
		t.Errorf("the admin finds %d entries by the matter's ID", n)
	}
	o.ok(204, o.boss, "DELETE", "/ethical-walls/"+wall, "")
}

func TestPagesAndExportOfTheLog(t *testing.T) {
	o := newOffice(t)
	o.sql("INSERT INTO core.activity (firm_id,person_id,matter_id,action) SELECT $1,$2,$3,'question.asked' FROM generate_series(1,120)", o.firm, o.asha, o.matter)
	seen, path := map[int64]bool{}, "/activity?kind=use"
	for pages := 1; ; pages++ {
		l := o.log(o.boss, path)
		for _, e := range l.Entries {
			if seen[e.Id] {
				t.Fatal("an entry came twice")
			}
			seen[e.Id] = true
		}
		if !l.More {
			if len(seen) != 120 || pages != 3 {
				t.Errorf("%d entries on %d pages", len(seen), pages)
			}
			break
		}
		path = fmt.Sprintf("/activity?kind=use&before=%d", l.Entries[len(l.Entries)-1].Id)
	}
	raw := o.ok(200, o.boss, "GET", "/activity/export?kind=use", "")
	z, err := zip.NewReader(bytes.NewReader([]byte(raw)), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, f := range z.File {
		r, _ := f.Open()
		_, _ = io.Copy(&text, r)
	}
	if !strings.Contains(text.String(), "Asked a question") || !strings.Contains(text.String(), "Asha") {
		t.Error("the file does not hold the entries")
	}
	if got := find(o.log(o.boss, "/activity?kind=exports"), "Saved the activity log as Excel, 120 entries"); len(got) != 1 {
		t.Errorf("saving the log was not written down: %+v", got)
	}
}

func TestTheLogCannotBeChangedOrHoldWords(t *testing.T) {
	o := newOffice(t)
	ctx := context.Background()
	o.ok(200, o.asha, "GET", "/matters/"+o.matter.String(), "")
	for what, q := range map[string]string{
		"change":             "UPDATE core.activity SET action='x'",
		"delete":             "DELETE FROM core.activity",
		"a sentence":         `INSERT INTO core.activity (firm_id,person_id,action,detail) SELECT firm_id,id,'x','{"a":"What is the notice period?"}' FROM core.people LIMIT 1`,
		"a nested file name": `INSERT INTO core.activity (firm_id,person_id,action,detail) SELECT firm_id,id,'x','{"a":[{"b":"notice.pdf"}]}' FROM core.people LIMIT 1`,
	} {
		if _, err := o.admin.Exec(ctx, q); err == nil {
			t.Errorf("%s: even the database's own admin must be refused", what)
		}
	}
	// Someone who was deactivated and tries again shows up for the admin.
	o.sql("UPDATE core.people SET active=false WHERE id=$1", o.omar)
	var in bool
	if err := o.admin.QueryRow(ctx, "SELECT core.start_session('OMAR@f.test','\\x01')").Scan(&in); err != nil || in {
		t.Errorf("he got in: %v, %v", in, err)
	}
	if err := o.admin.QueryRow(ctx, "SELECT core.start_session('nobody@f.test','\\x02')").Scan(&in); err != nil || in {
		t.Errorf("a stranger got in: %v, %v", in, err)
	}
	if got := find(o.log(o.boss, "/activity?kind=signin"), "Tried to sign in"); len(got) != 1 || got[0].Who != "Omar" {
		t.Errorf("the admin sees %+v", got)
	}
}
