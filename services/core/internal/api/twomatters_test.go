package api

import (
	"context"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/work"
)

func TestTwoMattersAreReadTogetherOnlyWhenTheFirmAllowsIt(t *testing.T) {
	o := newOffice(t)
	pub, key, _ := ed25519.GenerateKey(nil)
	together := func(who uuid.UUID, a, b uuid.UUID) (*corepb.ReadTogetherResponse, codes.Code) {
		t.Helper()
		token, _ := authz.Issue(key, o.firm, who, time.Now())
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-scope", token))
		out, err := authz.RequireGRPC(pub)(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			return (&work.Activity{DB: o.db}).ReadTogether(ctx, &corepb.ReadTogetherRequest{MatterId: a.String(), SecondMatterId: b.String()})
		})
		r, _ := out.(*corepb.ReadTogetherResponse)
		return r, status.Code(err)
	}
	// Another client's matter, which Asha owns and Vera cannot open.
	client, second := uuid.New(), uuid.New()
	o.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'Second client',$3)", client, o.firm, o.asha)
	o.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Second matter','litigation')", second, o.firm, client)
	o.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", o.firm, second, o.asha)

	// Off until an admin turns it on, and only an admin may.
	if _, code := together(o.asha, o.matter, second); code != codes.NotFound {
		t.Errorf("with the switch off: %v", code)
	}
	for _, method := range []string{"GET", "PUT"} {
		o.ok(404, o.asha, method, "/two-matters", `{"on":true}`)
	}
	if got := o.ok(200, o.boss, "GET", "/two-matters", ""); !strings.Contains(got, `"on":false`) {
		t.Errorf("at first %s", got)
	}
	o.ok(204, o.boss, "PUT", "/two-matters", `{"on":true}`)
	if got := o.ok(200, o.asha, "GET", "/me", ""); !strings.Contains(got, `"twoMatters":true`) {
		t.Errorf("Asha is told %s", got)
	}
	if got := o.ok(200, o.eve, "GET", "/me", ""); !strings.Contains(got, `"twoMatters":false`) {
		t.Errorf("another firm is told %s", got)
	}

	if _, code := together(o.vera, o.matter, second); code != codes.NotFound {
		t.Errorf("someone who can open only one: %v", code)
	}
	if _, code := together(o.asha, o.matter, o.matter); code != codes.InvalidArgument {
		t.Errorf("a matter with itself: %v", code)
	}
	if got, code := together(o.asha, o.matter, second); code != codes.OK || got.Name != "Matter" || got.SecondName != "Second matter" {
		t.Errorf("%v %v", got, code)
	}
	together(o.asha, o.matter, second) // again is once
	var links int
	if err := o.admin.QueryRow(context.Background(), "SELECT count(*) FROM core.matters_read_together").Scan(&links); err != nil || links != 1 {
		t.Errorf("%d links, %v", links, err)
	}
	// The second matter's owner learns that it was read, and not from where.
	log := o.ok(200, o.asha, "GET", "/matters/"+second.String()+"/activity", "")
	if !strings.Contains(log, "also read this one") || strings.Contains(log, o.matter.String()) {
		t.Errorf("the log says %s", log)
	}

	// A hold on the first matter's client keeps the second matter as well, and the reverse.
	o.sql("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$2,'second@f.test','Second',true)", client, o.firm)
	for name, c := range map[string]struct{ held, asked uuid.UUID }{"the first": {o.client, second}, "the second": {client, o.matter}} {
		id := o.hold(204, o.boss, "clientId", c.held)
		o.ok(409, o.asha, "PUT", "/matters/"+c.asked.String()+"/deletion", "")
		o.ok(204, o.boss, "DELETE", "/legal-holds/"+id, "")
		o.ok(204, client, "DELETE", "/legal-holds/"+id, "")
		if code, got := o.call(o.asha, "PUT", "/matters/"+c.asked.String()+"/deletion", ""); code != 204 {
			t.Errorf("after the hold on %s was lifted: %d %s", name, code, got)
		}
	}

	// In the trash it cannot be read, also not by its owner.
	for _, d := range o.deletions(o.boss) {
		o.ok(204, o.boss, "POST", "/deletions/"+d.Id.String(), yes)
	}
	if _, code := together(o.asha, o.matter, second); code != codes.NotFound {
		t.Errorf("in the trash: %v", code)
	}
	for _, m := range []uuid.UUID{o.matter, second} {
		o.ok(204, o.asha, "DELETE", "/trash/"+m.String(), "")
	}
	if _, code := together(o.asha, o.matter, second); code != codes.OK {
		t.Errorf("back from the trash: %v", code)
	}

	// The switch ends it at once, and so does a wall on the second matter.
	o.ok(204, o.boss, "PUT", "/two-matters", `{"on":false}`)
	if _, code := together(o.asha, o.matter, second); code != codes.NotFound {
		t.Errorf("switched off again: %v", code)
	}
	o.ok(204, o.boss, "PUT", "/two-matters", `{"on":true}`)
	o.wall(204, o.boss, "personId", o.asha, "matterId", second)
	if _, code := together(o.asha, o.matter, second); code != codes.NotFound {
		t.Errorf("behind a wall: %v", code)
	}
}

// Answers that read both go with the first of the two that is erased, so a hold on the other
// comes too late, and saying "held" would be untrue.
func TestAHoldComesTooLateWhenAMatterReadTogetherIsBeingErased(t *testing.T) {
	o := newOffice(t)
	client, second := uuid.New(), uuid.New()
	o.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'Second client',$3)", client, o.firm, o.asha)
	o.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Second matter','litigation')", second, o.firm, client)
	o.sql("INSERT INTO core.deletions (firm_id,matter_id,state,asked_by,decided_by,decided_at,erase_after) VALUES ($1,$2,'erasing',$3,$4,now(),now())", o.firm, second, o.asha, o.boss)
	o.hold(400, o.boss, "matterId", second)
	id := o.hold(204, o.boss, "matterId", o.matter) // never read together
	o.sql("UPDATE core.legal_holds SET lifted_at=now(), lift_asked_by=$2, lift_asked_at=now(), lifted_by=$3 WHERE id=$1", id, o.boss, o.asha)
	o.sql("INSERT INTO core.matters_read_together (firm_id,matter_id,second_matter_id) VALUES ($1,$2,$3)", o.firm, o.matter, second)
	o.hold(400, o.boss, "matterId", o.matter)
	o.hold(400, o.boss, "clientId", o.client)
}
