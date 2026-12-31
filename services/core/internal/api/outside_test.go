package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	outpb "legalai.local/legalai/contracts/gen/go/outboundv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/work"
)

// wayOut stands in for the service that reaches the internet. It keeps every word it got.
type wayOut struct {
	outpb.OutboundServiceClient
	got  []string
	fail error
	gone bool   // the whole service does not answer
	also func() // runs while a search is on its way
}

func (w *wayOut) ListSources(context.Context, *outpb.ListSourcesRequest, ...grpc.CallOption) (*outpb.ListSourcesResponse, error) {
	if w.gone {
		return nil, status.Error(codes.Unavailable, "down")
	}
	return &outpb.ListSourcesResponse{Sources: []*outpb.Source{
		{Id: "kanoon", Name: "Indian Kanoon", Kind: "judgments", Courts: []*outpb.Choice{{Id: "delhi", Name: "Delhi High Court"}}},
		{Id: "board", Name: "Example Board", Kind: "site"},
		{Id: "court", Name: "High Court of Example", Kind: "court", CaseTypes: []*outpb.Choice{{Id: "CS", Name: "CS"}}},
	}}, nil
}

func (w *wayOut) Search(_ context.Context, in *outpb.SearchRequest, _ ...grpc.CallOption) (*outpb.SearchResponse, error) {
	w.got = append(w.got, in.Source+"|"+in.Court+"|"+in.Words)
	if w.also != nil {
		w.also()
	}
	return &outpb.SearchResponse{Leads: []*outpb.Lead{{Title: "Example v. Sample", Link: "https://example.org/1"}}}, w.fail
}

func (w *wayOut) FindCase(_ context.Context, in *outpb.FindCaseRequest, _ ...grpc.CallOption) (*outpb.FindCaseResponse, error) {
	w.got = append(w.got, in.Source+"|"+in.CaseType+"|"+in.Number)
	return &outpb.FindCaseResponse{Title: "Example v. Sample", Court: "High Court of Example", CaseNumber: "CS 412/2025"}, w.fail
}

type itsFiles struct {
	spb.SearchServiceClient
	text string
	fail error
}

func (f *itsFiles) SearchMatter(context.Context, *spb.SearchMatterRequest, ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	return &spb.SearchMatterResponse{Passages: []*spb.Passage{{Text: f.text, FileName: "notice.pdf"}}}, f.fail
}

type goingOut struct {
	*testFirm
	way   *wayOut
	files *itsFiles
	as    func(who uuid.UUID, do func(context.Context, *work.Outside) (any, error)) (any, codes.Code)
}

func newGoingOut(t *testing.T) *goingOut {
	o := &goingOut{testFirm: newOffice(t), way: &wayOut{}, files: &itsFiles{text: "The goods were taken by Pereira of Kanpur. The supplier shall not be liable for any indirect loss."}}
	o.gate.Outbound, o.gate.Files = o.way, o.files
	o.sql("UPDATE core.clients SET name='Banyan Example Textiles' WHERE id=$1", o.client)
	o.sql("UPDATE core.matters SET opposing_party='Orvane Example', case_number='CS 412/2025' WHERE id=$1", o.matter)
	pub, key, _ := ed25519.GenerateKey(nil)
	o.as = func(who uuid.UUID, do func(context.Context, *work.Outside) (any, error)) (any, codes.Code) {
		token, _ := authz.Issue(key, o.firm, who, time.Now())
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-scope", token))
		out, err := authz.RequireGRPC(pub)(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) { return do(ctx, &work.Outside{Gate: o.gate}) })
		return out, status.Code(err)
	}
	return o
}

func (o *goingOut) send(who uuid.UUID, id uuid.UUID, words, held string) (*corepb.SendSearchResponse, codes.Code) {
	r, code := o.as(who, func(ctx context.Context, w *work.Outside) (any, error) {
		return w.SendSearch(ctx, &corepb.SendSearchRequest{Id: id.String(), MatterId: o.matter.String(), Source: "kanoon", Court: "delhi", Words: words, Held: held})
	})
	out, _ := r.(*corepb.SendSearchResponse)
	return out, code
}

func (o *goingOut) log(who uuid.UUID) []OutsideSearch {
	o.t.Helper()
	var out OutsideLog
	if err := json.Unmarshal([]byte(o.ok(200, who, "GET", "/outside-searches/log", "")), &out); err != nil {
		o.t.Fatal(err)
	}
	return out.Searches
}

const allowAll = `{"on":true,"sources":["kanoon","board","court"]}`

func TestNothingLeavesUntilAnAdminAllowsIt(t *testing.T) {
	o := newGoingOut(t)
	for _, path := range []string{"/outside-searches", "/outside-searches/log"} {
		o.ok(404, o.asha, "GET", path, "")
	}
	o.ok(404, o.asha, "PUT", "/outside-searches", allowAll)
	if got := o.ok(200, o.boss, "GET", "/outside-searches", ""); !strings.Contains(got, `"on":false`) || strings.Contains(got, `"allowed":true`) || !strings.Contains(got, `"keptInside":[]`) {
		t.Errorf("at first %s", got)
	}
	never := func(when string) {
		t.Helper()
		if r, code := o.send(o.asha, uuid.New(), "dishonour of cheque", ""); code != codes.OK || r.State != "held" || r.Reason != "not_allowed" {
			t.Errorf("%s: %v %v", when, r, code)
		}
		if got := o.ok(200, o.asha, "GET", "/courts", ""); !strings.Contains(got, `"courts":[]`) && when != "kept inside" {
			t.Errorf("%s: %s", when, got)
		}
	}
	never("before")
	o.ok(400, o.asha, "POST", "/court-record", `{"court":"court","caseType":"CS","number":"412","year":2025}`)
	o.ok(204, o.boss, "PUT", "/outside-searches", `{"on":true,"sources":[]}`)
	never("no source allowed")
	o.ok(400, o.boss, "PUT", "/outside-searches", `{"on":true,"sources":["elsewhere"]}`)
	o.ok(204, o.boss, "PUT", "/outside-searches", allowAll)
	if got := o.ok(200, o.asha, "GET", "/me", ""); !strings.Contains(got, `"outsideSearches":true`) {
		t.Error(got)
	}
	if got := o.ok(200, o.eve, "GET", "/me", ""); !strings.Contains(got, `"outsideSearches":false`) {
		t.Errorf("another firm: %s", got)
	}

	// The matter's own switch: a viewer may turn it on, and only the owner or an admin off.
	kept := "/matters/" + o.matter.String() + "/kept-inside"
	o.ok(404, o.omar, "GET", kept, "")
	o.ok(404, o.omar, "PUT", kept, "")
	o.ok(204, o.vera, "PUT", kept, "")
	o.ok(204, o.vera, "PUT", kept, "")
	if got := o.ok(200, o.vera, "GET", kept, ""); !strings.Contains(got, `"mayStop":false`) || !strings.Contains(got, `"on":true`) {
		t.Error(got)
	}
	never("kept inside")
	o.ok(404, o.vera, "DELETE", kept, "")
	o.ok(404, o.omar, "DELETE", kept, "")
	if got := o.ok(200, o.boss, "GET", "/outside-searches", ""); !strings.Contains(got, "Banyan Example Textiles") {
		t.Errorf("the admin sees %s", got)
	}
	o.ok(204, o.boss, "DELETE", kept, "")
	o.ok(204, o.asha, "PUT", kept, "")
	o.ok(204, o.asha, "DELETE", kept, "")
	if len(o.way.got) > 0 {
		t.Errorf("these left: %q", o.way.got)
	}
	if r, code := o.send(o.asha, uuid.New(), "dishonour of cheque", ""); code != codes.OK || r.State != "sent" || len(r.Leads) != 1 {
		t.Errorf("%v %v", r, code)
	}
	for name, who := range map[string]uuid.UUID{"a viewer": o.vera, "an outsider": o.omar, "an admin": o.boss} {
		if _, code := o.send(who, uuid.New(), "dishonour of cheque", ""); code != codes.NotFound {
			t.Errorf("%s: %v", name, code)
		}
	}
	if len(o.way.got) != 1 {
		t.Errorf("left: %q", o.way.got)
	}
}

func TestANameOrAnAmountNeverLeaves(t *testing.T) {
	o := newGoingOut(t)
	o.ok(204, o.boss, "PUT", "/outside-searches", allowAll)
	for asked, want := range map[string]string{
		"Banyan Example Textiles cheque of Rs 10,50,000 dishonoured on 2 May 2024": "cheque of dishonoured on",
		"pereira cheque dishonour": "cheque dishonour", // only the files name him
		"clause supplier shall not be liable for any indirect loss valid": "clause valid",
		"orvane 445566":     "",
		"Pereira Rs 500000": "", // too short to send, and still no name in the log
	} {
		r, _ := o.as(o.asha, func(ctx context.Context, w *work.Outside) (any, error) {
			return w.CleanSearch(ctx, &corepb.CleanSearchRequest{MatterId: o.matter.String(), Words: asked})
		})
		if got := r.(*corepb.CleanSearchResponse); got.Words != want || len(got.TakenOut) == 0 {
			t.Errorf("%q became %v", asked, got)
		}
		// Approved as it was, it is held back, and the log names only the kind of thing.
		if r, code := o.send(o.asha, uuid.New(), asked, ""); code != codes.OK || r.State != "held" || len(r.Leads) > 0 {
			t.Errorf("%q: %v %v", asked, r, code)
		}
	}
	o.send(o.asha, uuid.New(), "a jeweller shot by his partner", "points")
	if len(o.way.got) > 0 {
		t.Errorf("these left: %q", o.way.got)
	}
	log := o.log(o.boss)
	all, _ := json.Marshal(log)
	for _, bad := range []string{"banyan example textiles c", "orvane", "10,50,000", "445566", "2 may", "pereira"} {
		if strings.Contains(strings.ToLower(string(all)), bad) {
			t.Errorf("the log holds %q: %s", bad, all)
		}
	}
	if len(log) != 6 || log[0].Reason != HeldPoints || log[0].Matter != "Matter" || !strings.Contains(string(all), "[amount]") || !strings.Contains(string(all), "[date]") {
		t.Errorf("the log says %s", all)
	}

	// Without the files it cannot be checked, so it does not leave.
	o.files.fail = status.Error(codes.Unavailable, "down")
	if _, code := o.send(o.asha, uuid.New(), "dishonour of cheque", ""); code == codes.OK {
		t.Error("sent without looking at the files")
	}
	if len(o.way.got) > 0 {
		t.Errorf("these left: %q", o.way.got)
	}
}

func TestTheLogIsWrittenFirstAndHidesAWalledMatter(t *testing.T) {
	o := newGoingOut(t)
	o.ok(204, o.boss, "PUT", "/outside-searches", allowAll)
	id := uuid.New()
	o.way.also = func() {
		if log := o.log(o.boss); len(log) != 1 || log[0].State != OutsideSending || log[0].Words != "dishonour of cheque" || log[0].Court != "Delhi High Court" {
			t.Errorf("while it is on its way the log says %+v", log)
		}
	}
	o.send(o.asha, id, "dishonour of cheque", "")
	o.way.also = nil
	// Tried again after a crash, also when the matter was kept inside meanwhile: it does
	// not leave twice, and nobody is told that it never left.
	o.ok(204, o.asha, "PUT", "/matters/"+o.matter.String()+"/kept-inside", "")
	for _, words := range []string{"dishonour of cheque", "another search here"} {
		if r, code := o.send(o.asha, id, words, ""); code != codes.OK || r.State != "failed" || len(o.way.got) != 1 {
			t.Errorf("again with %q: %v %v, sent %q", words, r, code, o.way.got)
		}
	}
	o.ok(204, o.boss, "DELETE", "/matters/"+o.matter.String()+"/kept-inside", "")
	o.way.fail = status.Error(codes.Unavailable, "down")
	if r, code := o.send(o.asha, uuid.New(), "limitation for a suit", ""); code != codes.OK || r.State != "failed" {
		t.Errorf("%v %v", r, code)
	}
	if log := o.log(o.boss); len(log) != 2 || log[0].State != OutsideFailed || log[1].State != OutsideSent || log[1].Results != 1 {
		t.Errorf("%+v", log)
	}
	if got := strings.Join(o.way.got, ";"); strings.Contains(got, "another") {
		t.Errorf("left: %s", got)
	}
	if got := o.log(o.eve); len(got) > 0 {
		t.Errorf("another firm's admin sees %+v", got)
	}
	o.wall(204, o.boss, "personId", o.asha, "matterId", o.matter) // not against this admin
	second := uuid.New()
	o.sql("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$2,'second@f.test','Second',true)", second, o.firm)
	o.wall(204, o.boss, "personId", second, "matterId", o.matter)
	for _, e := range o.log(second) {
		if !e.Restricted || e.Words != "" || e.Client != "" || e.Matter != "A restricted matter" {
			t.Errorf("behind a wall the admin sees %+v", e)
		}
	}
	if got := o.ok(200, o.boss, "GET", "/activity", ""); !strings.Contains(got, "Sent a search outside the firm") || strings.Contains(got, "dishonour") {
		t.Errorf("the activity log says %s", got)
	}
}

func TestACourtsRecord(t *testing.T) {
	o := newGoingOut(t)
	o.ok(204, o.boss, "PUT", "/outside-searches", allowAll)
	if got := o.ok(200, o.omar, "GET", "/courts", ""); !strings.Contains(got, "High Court of Example") || strings.Contains(got, "Kanoon") {
		t.Error(got)
	}
	ask := `{"court":"court","caseType":"CS","number":"0412","year":2025}`
	if got := o.ok(200, o.omar, "POST", "/court-record", ask); !strings.Contains(got, `"petitioners":[]`) || !strings.Contains(got, "Example v. Sample") {
		t.Error(got)
	}
	for _, bad := range []string{`{"court":"court","caseType":"Banyan","number":"1","year":2025}`, `{"court":"kanoon","caseType":"CS","number":"1","year":2025}`, `{"court":"court","caseType":"CS","number":"1 Banyan","year":2025}`, `{"court":"court","caseType":"CS","number":"1","year":25}`} {
		o.ok(400, o.omar, "POST", "/court-record", bad)
	}
	o.way.fail = status.Error(codes.NotFound, "none")
	o.ok(404, o.omar, "POST", "/court-record", ask)
	o.way.fail = status.Error(codes.Unavailable, "down")
	o.ok(502, o.omar, "POST", "/court-record", ask)
	if log := o.log(o.boss); len(log) != 3 || log[2].Words != "CS 412/2025" || log[2].Matter != "" || log[0].State != OutsideFailed || log[1].State != OutsideSent {
		t.Errorf("%+v", log)
	}
	if got := strings.Join(o.way.got, ";"); got != "court|CS|412;court|CS|412;court|CS|412" {
		t.Errorf("left: %s", got)
	}
}

func TestAnAdminCanTurnItOffWhileTheWayOutIsDown(t *testing.T) {
	o := newGoingOut(t)
	o.ok(204, o.boss, "PUT", "/outside-searches", allowAll)
	o.way.gone = true
	if got := o.ok(200, o.boss, "GET", "/outside-searches", ""); !strings.Contains(got, `"on":true`) || !strings.Contains(got, `"id":"kanoon"`) {
		t.Errorf("the page does not show what is allowed: %s", got)
	}
	o.ok(204, o.boss, "PUT", "/outside-searches", `{"on":false,"sources":["kanoon"]}`)
	if got := o.ok(200, o.boss, "GET", "/outside-searches", ""); !strings.Contains(got, `"on":false`) {
		t.Errorf("still on: %s", got)
	}
}
