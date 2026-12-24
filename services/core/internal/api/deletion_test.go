package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/services/core/internal/work"
)

func (o *testFirm) file(name string) uuid.UUID {
	o.t.Helper()
	id := uuid.New()
	o.sql("INSERT INTO core.files (id,firm_id,matter_id,name,bytes,status,uploaded_by) VALUES ($1,$2,$3,$4,1,'ready',$5)", id, o.firm, o.matter, name, o.asha)
	return id
}

func (o *testFirm) deletions(who uuid.UUID) (out []DeletionRecord) {
	o.t.Helper()
	var l DeletionList
	if err := json.Unmarshal([]byte(o.ok(200, who, "GET", "/deletions", "")), &l); err != nil {
		o.t.Fatal(err)
	}
	return l.Deletions
}

// eraser takes the erasing job's steps, as core does for it.
func (o *testFirm) eraser() *work.Eraser { return &work.Eraser{DB: o.db} }

func (o *testFirm) due() int {
	o.t.Helper()
	got, err := o.eraser().ListDue(context.Background(), &pb.ListDueRequest{})
	if err != nil {
		o.t.Fatal(err)
	}
	return len(got.DeletionIds)
}

// start starts erasing one deletion, and says 1 when it has begun.
func (o *testFirm) start(id uuid.UUID) int {
	o.t.Helper()
	got, err := o.eraser().StartErasing(context.Background(), &pb.StartErasingRequest{DeletionId: id.String()})
	if err != nil {
		o.t.Fatal(err)
	}
	if got.Started {
		return 1
	}
	return 0
}

// startTrash starts erasing every deletion in the trash, and counts those begun.
func (o *testFirm) startTrash() (n int) {
	o.t.Helper()
	rows, err := o.admin.Query(context.Background(), "SELECT id FROM core.deletions WHERE state='trash'")
	if err != nil {
		o.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		o.t.Fatal(err)
	}
	for _, id := range ids {
		n += o.start(id)
	}
	return n
}

func (o *testFirm) hold(want int, by uuid.UUID, what string, target uuid.UUID) string {
	o.t.Helper()
	id := uuid.NewString()
	o.ok(want, by, "POST", "/legal-holds", fmt.Sprintf(`{"id":%q,%q:%q,"reason":"a court ordered it"}`, id, what, target))
	return id
}

const yes, no = `{"approve":true}`, `{"approve":false}`

func TestDeletingAMatterTakesTwoPeople(t *testing.T) {
	o := newOffice(t)
	matter := "/matters/" + o.matter.String()
	for name, who := range map[string]uuid.UUID{"viewer": o.vera, "outsider": o.omar, "admin": o.boss, "another firm": o.eve} {
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			if got, _ := o.call(who, method, matter+"/deletion", ""); got != 404 {
				t.Errorf("%s: %s answered %d", name, method, got)
			}
		}
	}
	o.ok(204, o.asha, "PUT", matter+"/deletion", "")
	o.ok(204, o.asha, "PUT", matter+"/deletion", "") // twice is once
	o.ok(200, o.vera, "GET", matter, "")             // nothing happens until an admin decides
	asked := o.deletions(o.boss)
	if len(asked) != 1 || asked[0].State != DeletionAsked || asked[0].Matter != "Matter" || asked[0].AskedBy != "Asha" {
		t.Fatalf("the admin sees %+v", asked)
	}
	at := "/deletions/" + asked[0].Id.String()
	o.ok(404, o.asha, "POST", at, yes)
	o.ok(404, o.eve, "POST", at, yes)
	o.ok(404, o.asha, "GET", "/deletions", "")
	// An owner who is also an admin cannot approve their own request.
	o.sql("UPDATE core.people SET is_admin=true WHERE id=$1", o.asha)
	o.ok(400, o.asha, "POST", at, yes)
	o.ok(204, o.boss, "POST", at, no)
	o.ok(404, o.boss, "POST", at, yes) // decided already
	o.ok(204, o.asha, "PUT", matter+"/deletion", "")
	o.ok(204, o.asha, "DELETE", matter+"/deletion", "")
	if len(o.deletions(o.boss)) != 0 {
		t.Error("a withdrawn request is still there")
	}

	o.ok(204, o.asha, "PUT", matter+"/deletion", "")
	o.ok(204, o.boss, "POST", "/deletions/"+o.deletions(o.boss)[0].Id.String(), yes)
	for _, who := range []uuid.UUID{o.asha, o.vera, o.boss} {
		o.ok(404, who, "GET", matter, "")
	}
	o.ok(204, o.boss, "PUT", "/people/"+o.omar.String(), `{"name":"Omar","isAdmin":false,"active":true}`)
	if o.role(o.asha) != "none" || o.due() != 0 {
		t.Errorf("in the trash Asha is %s and %d are due", o.role(o.asha), o.due())
	}
	if got := o.ok(200, o.boss, "GET", "/matters-without-owner", ""); strings.Contains(got, "Matter") {
		t.Error("a matter in the trash was offered a new owner")
	}
	if got := o.ok(200, o.vera, "GET", "/trash", ""); !strings.Contains(got, `"matters":[]`) {
		t.Errorf("a viewer sees the trash: %s", got)
	}
	o.ok(404, o.vera, "DELETE", "/trash/"+o.matter.String(), "")
	o.ok(404, o.boss, "DELETE", "/trash/"+o.matter.String(), "")
	if got := o.ok(200, o.asha, "GET", "/trash", ""); !strings.Contains(got, `"name":"Matter"`) {
		t.Errorf("the owner's trash: %s", got)
	}
	o.ok(204, o.asha, "DELETE", "/trash/"+o.matter.String(), "")
	if o.role(o.asha) != "owner" || o.role(o.vera) != "viewer" {
		t.Error("restoring did not give everyone their role back")
	}
	o.ok(404, o.asha, "DELETE", "/trash/"+o.matter.String(), "")
}

func TestFilesInTheTrash(t *testing.T) {
	o := newOffice(t)
	matter := "/matters/" + o.matter.String()
	file, other := o.file("notice.pdf"), o.file("letter.docx")
	bin := matter + "/trash/" + file.String()
	for _, who := range []uuid.UUID{o.vera, o.omar, o.boss, o.eve} {
		o.ok(404, who, "PUT", bin, "")
	}
	o.ok(404, o.asha, "PUT", matter+"/trash/"+uuid.NewString(), "")
	folder := uuid.New()
	o.sql("INSERT INTO core.folders (id,firm_id,matter_id,name,created_by) VALUES ($1,$2,$3,'F',$4)", folder, o.firm, o.matter, o.asha)
	o.sql("UPDATE core.files SET folder_id=$1 WHERE id=$2", folder, file)
	o.ok(204, o.asha, "PUT", bin, "")
	o.ok(204, o.asha, "PUT", bin, "")
	if got := o.ok(200, o.vera, "GET", matter+"/files", ""); strings.Contains(got, "notice") || !strings.Contains(got, "letter") {
		t.Errorf("the list shows %s", got)
	}
	o.ok(404, o.asha, "POST", matter+"/files/"+file.String()+"/link", "")
	o.ok(200, o.asha, "POST", matter+"/files/"+other.String()+"/link", "")
	o.ok(204, o.asha, "DELETE", matter+"/folders/"+folder.String(), "") // a trashed file does not block its folder
	if got := o.ok(200, o.vera, "GET", matter+"/trash", ""); !strings.Contains(got, `"name":"notice.pdf"`) || !strings.Contains(got, `"trashedBy":"Asha"`) {
		t.Errorf("the trash shows %s", got)
	}
	o.ok(404, o.boss, "GET", matter+"/trash", "")
	if len(o.deletions(o.boss)) != 0 {
		t.Error("a file in the trash is the matter's business, not the admin's")
	}
	o.ok(404, o.vera, "DELETE", bin, "")
	o.ok(204, o.asha, "DELETE", bin, "")
	o.ok(200, o.asha, "POST", matter+"/files/"+file.String()+"/link", "")
}

func TestALegalHoldBlocksEveryStep(t *testing.T) {
	o := newOffice(t)
	matter, file := "/matters/"+o.matter.String(), o.file("notice.pdf")
	o.hold(404, o.asha, "matterId", o.matter)
	o.hold(404, o.eve, "matterId", o.matter)
	first := o.hold(204, o.boss, "clientId", o.client) // a client's hold covers its matters
	o.hold(409, o.boss, "clientId", o.client)
	o.ok(409, o.asha, "PUT", matter+"/deletion", "")
	o.ok(409, o.asha, "PUT", matter+"/trash/"+file.String(), "")
	if got := o.ok(200, o.asha, "GET", matter+"/deletion", ""); !strings.Contains(got, `"held":true`) || strings.Contains(got, "court") {
		t.Errorf("the owner is told %s", got)
	}
	// One admin cannot lift it alone.
	lift := func(want int, by uuid.UUID, id string) { t.Helper(); o.ok(want, by, "DELETE", "/legal-holds/"+id, "") }
	lift(404, o.asha, first)
	lift(404, o.eve, first)
	lift(204, o.boss, first)
	lift(400, o.boss, first)
	o.ok(409, o.asha, "PUT", matter+"/deletion", "")
	second := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$2,'second@f.test','Second',true)", second, o.firm)
	lift(204, second, first)
	lift(404, second, first)

	// Placed after the request: it cannot be approved. Placed in the trash: it stays there.
	o.ok(204, o.asha, "PUT", matter+"/deletion", "")
	at := "/deletions/" + o.deletions(o.boss)[0].Id.String()
	id := o.hold(204, o.boss, "matterId", o.matter)
	o.ok(409, o.boss, "POST", at, yes)
	lift(204, o.boss, id)
	lift(204, second, id)
	o.ok(204, o.boss, "POST", at, yes)
	o.sql("UPDATE core.deletions SET erase_after=now()-interval '1 minute' WHERE state='trash'")
	if o.due() != 1 {
		t.Error("it is due")
	}
	id = o.hold(204, o.boss, "matterId", o.matter)
	var started int
	if started = o.startTrash(); started != 0 || o.due() != 0 {
		t.Errorf("a held matter was started: %d, due %d", started, o.due())
	}
	lift(204, o.boss, id)
	lift(204, second, id)
	if started = o.startTrash(); started != 1 {
		t.Errorf("started %d", started)
	}
	// Once it has begun, nothing can hold it or bring it back, and nobody is told otherwise.
	o.hold(400, o.boss, "matterId", o.matter)
	o.hold(400, o.boss, "clientId", o.client)
	o.ok(404, o.asha, "DELETE", "/trash/"+o.matter.String(), "")
}

func TestErasingLeavesOnlyTheRecord(t *testing.T) {
	o := newOffice(t)
	ctx := context.Background()
	matter := "/matters/" + o.matter.String()
	o.file("notice.pdf")
	o.file("letter.docx")
	o.sql("INSERT INTO core.work (id,firm_id,matter_id,started_by) VALUES ($1,$2,$3,$4)", uuid.New(), o.firm, o.matter, o.asha)
	keep := uuid.New()
	o.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Other','litigation')", keep, o.firm, o.client)
	o.ok(204, o.asha, "PUT", matter+"/deletion", "")
	id := o.deletions(o.boss)[0].Id
	run := func(q string) (n int) {
		t.Helper()
		if err := o.admin.QueryRow(ctx, q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if run("SELECT count(*) FROM core.erasing($1)") != 0 || o.start(id) != 0 {
		t.Error("only asked for, and it could be erased")
	}
	o.ok(204, o.boss, "POST", "/deletions/"+id.String(), yes)
	if o.start(id) != 0 {
		t.Error("its time in the trash is not over, and it could be erased")
	}
	if _, err := o.eraser().FinishErasing(ctx, &pb.FinishErasingRequest{DeletionId: id.String()}); err == nil {
		t.Error("it was finished before it began")
	}
	o.sql("UPDATE core.deletions SET erase_after=now() WHERE id=$1", id)
	for range 2 {
		if o.start(id) != 1 {
			t.Error("it did not start")
		}
	}
	for _, passages := range []int64{7, 0} { // after a crash: the first count stays
		if _, err := o.eraser().SaveCounts(ctx, &pb.SaveCountsRequest{DeletionId: id.String(), Passages: passages}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := o.eraser().FinishErasing(ctx, &pb.FinishErasingRequest{DeletionId: id.String()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"files", "folders", "work", "matter_members", "matter_access"} {
		var n int
		if err := o.admin.QueryRow(ctx, "SELECT count(*) FROM core."+table+" WHERE matter_id=$1", o.matter).Scan(&n); err != nil || n != 0 {
			t.Errorf("%d rows are left in %s, %v", n, table, err)
		}
	}
	if run("SELECT count(*) FROM core.matters WHERE $1::uuid IS NOT NULL") != 1 {
		t.Error("the other matter is gone too")
	}
	got := o.deletions(o.boss)
	if len(got) != 1 || got[0].State != DeletionErased || got[0].Counts["files"] != 2 || got[0].Counts["passages"] != 7 || *got[0].DecidedBy != "Boss" || got[0].Matter != "Matter" {
		t.Errorf("the record says %+v", got)
	}
	if l := find(o.log(o.boss, "/activity?kind=deletions"), "The matter was erased"); len(l) != 1 || l[0].Matter != "A deleted matter" {
		t.Errorf("the log says %+v", l)
	}
}

// A hold and an approval at the same moment: whichever wins, never both.
func TestAHoldAndAnApprovalAtOnce(t *testing.T) {
	o := newOffice(t)
	second := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,'second@f.test',true)", second, o.firm)
	for range 15 {
		o.ok(204, o.asha, "PUT", "/matters/"+o.matter.String()+"/deletion", "")
		id := o.deletions(o.boss)[0].Id.String()
		hold := uuid.NewString()
		var wg sync.WaitGroup
		var approved, held int
		wg.Go(func() { approved, _ = o.call(o.boss, "POST", "/deletions/"+id, yes) })
		wg.Go(func() {
			held, _ = o.call(second, "POST", "/legal-holds", fmt.Sprintf(`{"id":%q,"matterId":%q,"reason":"x"}`, hold, o.matter))
		})
		wg.Wait()
		if held != 204 || approved != 204 && approved != 409 {
			t.Fatalf("hold %d, approval %d", held, approved)
		}
		o.sql("UPDATE core.deletions SET erase_after=now() WHERE state='trash'")
		if o.due() != 0 {
			t.Fatal("a held matter is due")
		}
		o.ok(204, o.boss, "DELETE", "/legal-holds/"+hold, "")
		o.ok(204, second, "DELETE", "/legal-holds/"+hold, "")
		if approved == 204 {
			o.ok(204, o.asha, "DELETE", "/trash/"+o.matter.String(), "")
		} else {
			o.ok(204, o.asha, "DELETE", "/matters/"+o.matter.String()+"/deletion", "")
		}
	}
}

func TestHowLongTheTrashKeepsThings(t *testing.T) {
	o := newOffice(t)
	o.ok(404, o.asha, "PUT", "/trash-days", `{"days":5}`)
	o.ok(400, o.boss, "PUT", "/trash-days", `{"days":0}`)
	o.ok(400, o.boss, "PUT", "/trash-days", `{"days":366}`)
	o.ok(204, o.boss, "PUT", "/trash-days", `{"days":5}`)
	file := o.file("notice.pdf")
	o.ok(204, o.asha, "PUT", "/matters/"+o.matter.String()+"/trash/"+file.String(), "")
	var days, other int
	if err := o.admin.QueryRow(context.Background(), "SELECT (SELECT round(extract(epoch FROM erase_after-now())/86400) FROM core.deletions), (SELECT trash_days FROM core.firms WHERE id=$1)", o.other).Scan(&days, &other); err != nil || days != 5 || other != 30 {
		t.Errorf("kept for %d days, the other firm's setting is %d, %v", days, other, err)
	}
}

// The number behind the alert: overdue by more than a day, and not held.
func TestOverdueDeletionsAreCounted(t *testing.T) {
	o := newOffice(t)
	late := func(want int, when string) {
		t.Helper()
		n, err := work.Late(context.Background(), o.db)
		if err != nil || n != int64(want) {
			t.Errorf("%s: %d are late, want %d, %v", when, n, want, err)
		}
	}
	file := o.file("notice.pdf")
	o.ok(204, o.asha, "PUT", "/matters/"+o.matter.String()+"/trash/"+file.String(), "")
	late(0, "in the trash")
	o.sql("UPDATE core.deletions SET erase_after=now()-interval '23 hours'")
	late(0, "due since this morning")
	o.sql("UPDATE core.deletions SET erase_after=now()-interval '25 hours'")
	late(1, "due since yesterday")
	o.hold(204, o.boss, "matterId", o.matter)
	late(0, "under a legal hold")
	o.sql("UPDATE core.deletions SET state='erased', erased_at=now()")
	late(0, "erased")
}
