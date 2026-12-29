package api

import (
	"encoding/json"
	"strings"
	"testing"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
)

func TestALawyerDecidesWhatAnUnsureLineReads(t *testing.T) {
	v := newVault(t)
	f := v.file(v.matter, "scan.pdf", "indexing")
	v.progress(f, "ready", func(in *corepb.ReportProgressRequest) {
		in.Figures = "partly"
		in.Doubts = []*corepb.Doubt{{Page: 1, ReadAs: "Seals 40 5,1 100", Second: "Seals 40 5,100"}, {Page: 1, ReadAs: "twice 40", Second: "twice 46"}, {Page: 2, ReadAs: "Total 90", Second: "Total 9O"}}
	})
	list := func() (l ReadingList) {
		t.Helper()
		if err := json.Unmarshal([]byte(v.ok(200, v.vera, "GET", v.matter+"/readings", "")), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	at := map[string]string{}
	for _, u := range list().Readings {
		at[u.ReadAs] = v.matter + "/readings/" + u.Id.String()
	}
	if l := list(); l.Open != 3 || len(at) != 3 || l.Readings[0].FileName != "scan.pdf" || l.Readings[0].Decision != "open" {
		t.Fatalf("listed %+v", l)
	}
	seals, twice, total := at["Seals 40 5,1 100"], at["twice 40"], at["Total 90"]
	fixed := `{"decision":"corrected","corrected":"Seals 40 5,100"}`

	v.ok(404, v.bilal, "GET", v.matter+"/readings", "")
	v.ok(404, v.bilal, "PUT", seals, fixed)
	v.ok(404, v.vera, "PUT", seals, fixed) // a viewer
	v.ok(404, v.asha, "PUT", v.other+"/readings/"+strings.TrimPrefix(seals, v.matter+"/readings/"), fixed)
	for _, bad := range []string{`{"decision":"maybe"}`, `{"decision":"corrected"}`, `{"decision":"corrected","corrected":"  "}`, `{"decision":"right","corrected":"x"}`} {
		v.ok(400, v.asha, "PUT", seals, bad)
	}
	if len(v.search.pages) != 0 {
		t.Fatal("search was changed for someone who may not, or by a bad request")
	}

	// Search is changed first; when it cannot be, nothing is decided.
	v.search.broken = true
	if code, _ := v.call(v.asha, "PUT", seals, fixed); code < 500 {
		t.Errorf("answered %d while search was down", code)
	}
	v.search.broken = false
	if list().Open != 3 {
		t.Error("a decision was kept that search does not know")
	}

	v.ok(204, v.asha, "PUT", seals, fixed)
	// The next one on the page sends both; the one that cannot be placed says so.
	v.ok(204, v.asha, "PUT", twice, `{"decision":"corrected","corrected":"twice 46"}`)
	for _, u := range list().Readings {
		if u.Used != (u.ReadAs != "twice 40") {
			t.Errorf("%q is used: %v", u.ReadAs, u.Used)
		}
	}
	if last := v.search.pages[len(v.search.pages)-1]; len(last.Corrections) != 2 || last.Page != 1 || last.FileId != f {
		t.Errorf("search was told %v", last)
	}
	if got := v.listed(v.matter, f).Figures; got != "partly" {
		t.Errorf("figures %q while a line waits", got)
	}
	told := len(v.search.pages)
	v.ok(204, v.asha, "PUT", total, `{"decision":"right"}`)
	if len(v.search.pages) != told {
		t.Error("saying a line is right changed search")
	}
	if l := list(); l.Open != 0 || v.listed(v.matter, f).Figures != "checked" {
		t.Errorf("after the last decision: %d open, figures %q", l.Open, v.listed(v.matter, f).Figures)
	}

	// Opened again: the correction is taken back and the file waits again.
	v.ok(204, v.asha, "PUT", seals, `{"decision":"open"}`)
	if last := v.search.pages[len(v.search.pages)-1]; len(last.Corrections) != 1 || last.Corrections[0].ReadAs != "twice 40" {
		t.Errorf("search was told %v", last)
	}
	if l := list(); l.Open != 1 || l.Readings[0].Corrected != "" || v.listed(v.matter, f).Figures != "partly" {
		t.Errorf("after opening again: %+v", l)
	}
	if got := v.one("SELECT string_agg(action, ' ' ORDER BY id) FROM core.activity WHERE action LIKE 'reading.%'"); got != "reading.corrected reading.corrected reading.right reading.reopened" {
		t.Errorf("logged %s", got)
	}
	if got := v.one("SELECT count(*)::text FROM core.activity WHERE detail::text LIKE '%Seals%'"); got != "0" {
		t.Error("words from the file are in the activity log")
	}
}
