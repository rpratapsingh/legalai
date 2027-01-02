package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/work"
)

func (v *vault) progress(file, status string, more func(*corepb.ReportProgressRequest)) {
	v.t.Helper()
	in := &corepb.ReportProgressRequest{FileId: file, Status: status}
	if more != nil {
		more(in)
	}
	if _, err := v.jobs().ReportProgress(context.Background(), in); err != nil {
		v.t.Fatal(err)
	}
}

func TestEachStepIsKeptOnceWithItsTime(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "notice.pdf", "uploading")
	for _, s := range []string{"checking", "checking", "reading", "indexing", "ready"} {
		v.progress(f, s, nil)
	}
	var list StepList
	_ = json.Unmarshal([]byte(v.ok(200, v.asha, "GET", v.matter+"/files/"+f+"/steps", "")), &list)
	got := []string{}
	for _, s := range list.Steps {
		got = append(got, string(s.Step))
	}
	if len(got) != 4 || got[0] != "checking" || got[3] != "ready" {
		t.Errorf("steps %v", got)
	}
	var feed ReadingFeed
	_ = json.Unmarshal([]byte(v.ok(200, v.vera, "GET", v.matter+"/reading", "")), &feed)
	if len(feed.Items) != 4 || feed.Items[0].Step != "ready" || feed.Items[0].Name != "notice.pdf" {
		t.Errorf("feed %+v", feed.Items)
	}
	// Someone not on the matter learns nothing.
	v.ok(404, v.bilal, "GET", v.matter+"/reading", "")
	v.ok(404, v.bilal, "GET", v.matter+"/files/"+f+"/steps", "")
}

func TestFiguresReadTwiceWaitForALawyer(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "scan.pdf", "indexing")
	v.progress(f, "ready", func(in *corepb.ReportProgressRequest) {
		in.Figures = "partly"
		in.Doubts = []*corepb.Doubt{{Page: 1, ReadAs: "Bearing sets 40 5,1 100", Second: "Bearing sets 40 5,100"}, {Page: 0, ReadAs: "bad page"}}
	})
	if got := v.one("SELECT figures FROM core.files WHERE id=$1", f); got != "partly" {
		t.Errorf("figures %q", got)
	}
	if got := v.one("SELECT count(*)::text||' '||min(read_as)||' '||min(second) FROM core.readings_to_check WHERE file_id=$1 AND decision=''", f); got != "1 Bearing sets 40 5,1 100 Bearing sets 40 5,100" {
		t.Errorf("readings to check: %s", got)
	}
	if got := v.listed(v.matter, f).Figures; got != "partly" {
		t.Errorf("listed as %q", got)
	}
}

// Research asks which lines are not settled, as the person who asked the question.
func TestResearchLearnsWhichLinesAreNotSettled(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "scan.pdf", "indexing")
	v.progress(f, "ready", func(in *corepb.ReportProgressRequest) {
		in.Figures = "partly"
		in.Doubts = []*corepb.Doubt{{Page: 2, ReadAs: "Paid Rs. 5,100", Second: "Paid Rs. 5,700"}, {Page: 3, ReadAs: "Paid Rs. 900", Second: "Paid Rs. 300"}}
	})
	lines := func(person uuid.UUID, matter string) []*corepb.UnsureLine {
		t.Helper()
		token, _ := authz.Issue(v.key, v.firm, person, time.Now())
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-scope", token))
		out, err := authz.RequireGRPC(v.key.Public().(ed25519.PublicKey))(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			return (&work.Activity{DB: v.db}).ListUnsureReadings(ctx, &corepb.ListUnsureReadingsRequest{MatterId: matter})
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.(*corepb.ListUnsureReadingsResponse).Lines
	}
	matter := v.one("SELECT matter_id::text FROM core.files WHERE id=$1", f)
	if got := lines(v.asha, matter); len(got) != 2 || got[0].FileId != f || got[0].Page != 2 || got[0].Second != "Paid Rs. 5,700" {
		t.Errorf("%v", got)
	}
	if got := lines(v.bilal, matter); len(got) != 0 {
		t.Errorf("someone not on the matter saw %v", got)
	}
	if _, err := v.admin.Exec(context.Background(), "UPDATE core.readings_to_check SET decision='right', decided_by=$1, decided_at=now() WHERE page=2", v.asha); err != nil {
		t.Fatal(err)
	}
	if got := lines(v.asha, matter); len(got) != 1 || got[0].Page != 3 {
		t.Errorf("a settled line still counts: %v", got)
	}
}

// Agents reach the same list on their own port, and nothing else of that service.
func TestAgentsReachOnlyTheUnsureLines(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "scan.pdf", "indexing")
	v.progress(f, "ready", func(in *corepb.ReportProgressRequest) {
		in.Doubts = []*corepb.Doubt{{Page: 2, ReadAs: "Paid Rs. 5,100", Second: "Paid Rs. 5,700"}}
	})
	server := grpc.NewServer(grpc.UnaryInterceptor(work.Guard(v.key.Public().(ed25519.PublicKey))))
	corepb.RegisterActivityServiceServer(server, &work.Readings{Activity: &work.Activity{DB: v.db}})
	at, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(at) }()
	defer server.Stop()
	link, err := grpc.NewClient(at.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	agents := corepb.NewActivityServiceClient(link)
	matter := v.one("SELECT matter_id::text FROM core.files WHERE id=$1", f)
	if _, err := agents.ListUnsureReadings(t.Context(), &corepb.ListUnsureReadingsRequest{MatterId: matter}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("without an identity: %v", err)
	}
	token, _ := authz.Issue(v.key, v.firm, v.asha, time.Now())
	ctx := metadata.AppendToOutgoingContext(t.Context(), "x-legalai-scope", token)
	if got, err := agents.ListUnsureReadings(ctx, &corepb.ListUnsureReadingsRequest{MatterId: matter}); err != nil || len(got.Lines) != 1 {
		t.Errorf("%v %v", got, err)
	}
	if _, err := agents.LogUse(ctx, &corepb.LogUseRequest{MatterId: matter, Action: "question.asked"}); status.Code(err) != codes.Unimplemented {
		t.Errorf("agents could log a use: %v", err)
	}
}

// A lawyer may only point at files of this matter that can be read.
func TestOnlyReadyFilesOfTheMatterCanBeChosen(t *testing.T) {
	v := newVault(t)
	ready, waiting := v.file(v.matter, "lease.pdf", "indexing"), v.file(v.matter, "scan.pdf", "indexing")
	v.progress(ready, "ready", func(*corepb.ReportProgressRequest) {})
	matter := v.one("SELECT matter_id::text FROM core.files WHERE id=$1", ready)
	check := func(person uuid.UUID, matter string, files ...string) codes.Code {
		t.Helper()
		token, _ := authz.Issue(v.key, v.firm, person, time.Now())
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-scope", token))
		_, err := authz.RequireGRPC(v.key.Public().(ed25519.PublicKey))(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
			return (&work.Activity{DB: v.db}).CheckFiles(ctx, &corepb.CheckFilesRequest{MatterId: matter, FileIds: files})
		})
		return status.Code(err)
	}
	for name, c := range map[string]struct{ got, want codes.Code }{
		"a ready file":           {check(v.asha, matter, ready), codes.OK},
		"one still being read":   {check(v.asha, matter, ready, waiting), codes.NotFound},
		"a file that is not":     {check(v.asha, matter, uuid.NewString()), codes.NotFound},
		"named in another place": {check(v.asha, uuid.NewString(), ready), codes.NotFound},
		"someone not on it":      {check(v.bilal, matter, ready), codes.NotFound},
		"no file":                {check(v.asha, matter), codes.InvalidArgument},
	} {
		if c.got != c.want {
			t.Errorf("%s: %v, want %v", name, c.got, c.want)
		}
	}
}

func TestAFileIsDescribedOnceAndALawyerCanPutItRight(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "scan0042.pdf", "indexing")
	if may, err := v.jobs().MayDescribe(context.Background(), &corepb.MayDescribeRequest{FileId: f}); err != nil || !may.May {
		t.Fatalf("may describe: %v %v", may, err)
	}
	p := uuid.NewString()
	if _, err := v.jobs().Describe(context.Background(), &corepb.DescribeRequest{FileId: f, Title: "Invented claim letter", Date: "2024-11-18", DocType: "correspondence",
		Summary: "The buyer claims damages for late delivery.", Sources: []*corepb.SummarySource{{PassageId: p, Page: 1, Quote: "claims damages"}}}); err != nil {
		t.Fatal(err)
	}
	d := v.listed(v.matter, f)
	if d.Title != "Invented claim letter" || d.DocType != "correspondence" || d.DocDate == nil || d.DocDate.Format("2006-01-02") != "2024-11-18" || d.Summary == "" || len(d.SummarySources) != 1 {
		t.Errorf("described as %+v", d)
	}
	if got := v.one("SELECT count(*)::text FROM core.file_steps WHERE file_id=$1 AND step='described'", f); got != "1" {
		t.Errorf("%s described steps", got)
	}
	// A lawyer's title stays, and a later description does not overwrite it.
	v.ok(204, v.asha, "PUT", v.matter+"/files/"+f+"/about", `{"title":"Claim letter of 18 Nov","docType":"evidence"}`)
	if _, err := v.jobs().Describe(context.Background(), &corepb.DescribeRequest{FileId: f, Title: "Something else", DocType: "other"}); err != nil {
		t.Fatal(err)
	}
	if d := v.listed(v.matter, f); d.Title != "Claim letter of 18 Nov" || d.DocType != "evidence" {
		t.Errorf("after a lawyer's change: %q %q", d.Title, d.DocType)
	}
	v.ok(404, v.vera, "PUT", v.matter+"/files/"+f+"/about", `{"title":"A viewer cannot"}`)
	v.ok(400, v.asha, "PUT", v.matter+"/files/"+f+"/about", `{"docType":"poem"}`)
	for _, bad := range []*corepb.DescribeRequest{{FileId: f, DocType: "poem"}, {FileId: f, DocType: "other", Date: "18/11/2024"}} {
		if _, err := v.jobs().Describe(context.Background(), bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestAFirmCanStopLegalAIDescribingByItself(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "a.pdf", "indexing")
	v.sql("UPDATE core.firms SET auto_work=false WHERE id=$1", v.firm)
	if may, err := v.jobs().MayDescribe(context.Background(), &corepb.MayDescribeRequest{FileId: f}); err != nil || may.May {
		t.Errorf("may describe with the switch off: %v %v", may, err)
	}
	v.sql("UPDATE core.firms SET auto_work=true, monthly_tokens=10 WHERE id=$1", v.firm)
	v.sql("INSERT INTO core.usage (firm_id, day, matter_id, person_id, job, model, input_tokens, output_tokens, cached_tokens, calls) VALUES ($1, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $2, 'answer', 'm', 100, 0, 0, 1)", v.firm, v.asha, v.matter)
	if may, err := v.jobs().MayDescribe(context.Background(), &corepb.MayDescribeRequest{FileId: f}); err != nil || may.May {
		t.Errorf("may describe past the limit: %v %v", may, err)
	}
}
