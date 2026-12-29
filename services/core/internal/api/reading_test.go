package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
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
	v.sql("INSERT INTO core.usage (firm_id, day, matter_id, person_id, job, model, input_tokens, output_tokens, cached_tokens, calls) VALUES ($1, current_date, $3, $2, 'answer', 'm', 100, 0, 0, 1)", v.firm, v.asha, v.matter)
	if may, err := v.jobs().MayDescribe(context.Background(), &corepb.MayDescribeRequest{FileId: f}); err != nil || may.May {
		t.Errorf("may describe past the limit: %v %v", may, err)
	}
}
