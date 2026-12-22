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

func clauseItem(item, version uuid.UUID, text string) string {
	raw, _ := json.Marshal(map[string]any{"id": item, "versionId": version, "kind": "clause", "title": "Notice", "about": "For leases", "fromMatter": false, "text": text})
	return string(raw)
}

func (o *testFirm) library(who uuid.UUID) (out []LibraryLine) {
	o.t.Helper()
	var l LibraryList
	if err := json.Unmarshal([]byte(o.ok(200, who, "GET", "/library", "")), &l); err != nil {
		o.t.Fatal(err)
	}
	return l.Items
}

const approveIt, refuseIt = `{"approve":true,"note":"","reviewBy":"2099-01-01"}`, `{"approve":false,"note":"Too vague"}`

func TestOnlyAnApprovedVersionIsOffered(t *testing.T) {
	o := newOffice(t)
	item, v1, v2 := uuid.New(), uuid.New(), uuid.New()
	o.ok(404, o.asha, "PUT", "/people/"+o.vera.String()+"/approver", `{"approver":true}`)
	o.ok(204, o.boss, "PUT", "/people/"+o.vera.String()+"/approver", `{"approver":true}`)
	o.ok(204, o.asha, "POST", "/library", clauseItem(item, v1, "Thirty days' notice in writing."))
	o.ok(204, o.asha, "POST", "/library", clauseItem(item, v1, "Thirty days' notice in writing.")) // the same again
	at, decide := "/library/"+item.String(), "/library-versions/"+v1.String()+"/decision"

	// A suggestion is for its maker and the approvers. An admin has no say in it.
	for _, who := range []uuid.UUID{o.omar, o.boss, o.eve} {
		o.ok(404, who, "GET", at, "")
		o.ok(404, who, "POST", decide, approveIt)
		if n := len(o.library(who)); n != 0 {
			t.Errorf("%d items are offered before anyone approved them", n)
		}
	}
	o.ok(404, o.asha, "POST", decide, approveIt) // not an approver
	if got := o.library(o.vera); len(got) != 1 || got[0].Live || got[0].Waiting != 1 || got[0].Mine {
		t.Errorf("the approver sees %+v", got)
	}
	o.ok(400, o.vera, "POST", decide, `{"approve":true,"note":""}`) // no day to look at it again
	o.ok(400, o.vera, "POST", decide, `{"approve":true,"note":"","reviewBy":"2020-01-01"}`)
	o.ok(204, o.vera, "POST", decide, approveIt)
	o.ok(404, o.vera, "POST", decide, refuseIt) // decided
	if got := o.library(o.omar); len(got) != 1 || !got[0].Live || *got[0].Number != 1 || got[0].Waiting != 0 {
		t.Errorf("everyone sees %+v", got)
	}
	if len(o.library(o.eve)) != 0 {
		t.Error("another firm sees it")
	}
	o.ok(404, o.eve, "GET", at, "")
	o.ok(404, o.eve, "POST", at+"/versions", clauseItem(item, uuid.New(), "x"))

	// A new version changes nothing until it is approved, and an author never approves their own.
	o.ok(204, o.vera, "POST", at+"/versions", clauseItem(item, v2, "Sixty days' notice in writing."))
	o.ok(400, o.vera, "POST", "/library-versions/"+v2.String()+"/decision", approveIt)
	if got := o.ok(200, o.omar, "GET", at, ""); strings.Contains(got, "Sixty") || !strings.Contains(got, "Thirty") {
		t.Errorf("Omar reads %s", got)
	}
	o.ok(204, o.boss, "PUT", "/people/"+o.asha.String()+"/approver", `{"approver":true}`)
	o.ok(204, o.asha, "POST", "/library-versions/"+v2.String()+"/decision", approveIt)
	var i LibraryItem
	if err := json.Unmarshal([]byte(o.ok(200, o.omar, "GET", at, "")), &i); err != nil || *i.LiveVersion != v2 || len(i.Versions) != 2 || i.Versions[1].Text != "Thirty days' notice in writing." {
		t.Errorf("after the second version: %+v, %v", i, err)
	}

	o.ok(404, o.omar, "PUT", at+"/retired", `{"retired":true}`)
	o.ok(204, o.vera, "PUT", at+"/retired", `{"retired":true}`)
	if got := o.library(o.omar); len(got) != 1 || !got[0].Retired {
		t.Errorf("a retired item shows as %+v", got)
	}
	o.ok(404, o.omar, "PUT", at+"/owner", `{"personId":"`+o.omar.String()+`"}`)
	o.ok(400, o.asha, "PUT", at+"/owner", `{"personId":"`+o.eve.String()+`"}`)
	o.ok(204, o.asha, "PUT", at+"/owner", `{"personId":"`+o.omar.String()+`"}`)

	l := o.log(o.boss, "/activity?kind=library")
	if len(find(l, "Approved a clause for the library")) != 2 || len(find(l, "Retired a library item")) != 1 || len(find(o.log(o.boss, "/activity?kind=access"), "Made Vera a library approver")) != 1 {
		t.Errorf("the log says %+v", l.Entries)
	}
	if strings.Contains(o.ok(200, o.boss, "GET", "/activity", ""), "notice in writing") {
		t.Error("the log repeats wording")
	}
}

func TestRefusedAndWithdrawnSuggestions(t *testing.T) {
	o := newOffice(t)
	o.sql("UPDATE core.people SET is_library_approver=true WHERE id=$1", o.vera)
	item, v1, v2, v3 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	at := "/library/" + item.String()
	o.ok(204, o.asha, "POST", "/library", clauseItem(item, v1, "One."))
	o.ok(204, o.vera, "POST", "/library-versions/"+v1.String()+"/decision", refuseIt)
	if got := o.ok(200, o.asha, "GET", at, ""); !strings.Contains(got, "Too vague") {
		t.Errorf("the author is not told why: %s", got)
	}
	o.ok(404, o.omar, "GET", at, "")
	o.ok(404, o.omar, "POST", at+"/versions", clauseItem(item, uuid.New(), "Guess.")) // and cannot add to what is hidden
	o.ok(204, o.asha, "POST", at+"/versions", clauseItem(item, v2, "Two."))
	o.ok(404, o.vera, "DELETE", "/library-versions/"+v2.String(), "")
	o.ok(204, o.asha, "POST", at+"/versions", clauseItem(item, v3, "Three."))
	o.ok(204, o.vera, "POST", "/library-versions/"+v3.String()+"/decision", approveIt)
	o.ok(409, o.vera, "POST", "/library-versions/"+v2.String()+"/decision", approveIt) // older than what is approved
	o.ok(204, o.asha, "DELETE", "/library-versions/"+v2.String(), "")
	o.ok(404, o.asha, "DELETE", "/library-versions/"+v3.String(), "") // approved, so it stays
	if _, err := o.admin.Exec(context.Background(), "UPDATE core.library_versions SET body='{\"text\":\"x\"}' WHERE id=$1", v3); err == nil {
		t.Error("an approved version was changed")
	}
	// An approver who left decides nothing.
	o.ok(204, o.asha, "POST", at+"/versions", clauseItem(item, uuid.New(), "Four."))
	o.sql("UPDATE core.people SET active=false WHERE id=$1", o.vera)
	if len(o.library(o.vera)) != 0 {
		t.Error("someone who left still sees the library")
	}
}

func TestWhatALibraryItemMayHold(t *testing.T) {
	o := newOffice(t)
	try := func(want int, kind, rest string) {
		t.Helper()
		o.ok(want, o.asha, "POST", "/library", fmt.Sprintf(`{"id":%q,"versionId":%q,"kind":%q,"title":"T","about":"","fromMatter":true,%s}`, uuid.New(), uuid.New(), kind, rest))
	}
	rule := func(more string) string {
		return `"rules":[{"topic":"Liability","position":"Capped at the fees.","fallback":"","never":"","clause":"","required":false` + more + `}]`
	}
	try(204, "template", `"sections":[{"heading":"Notice","text":"To [[name of the tenant]],\nyou owe [[sum]]."}]`)
	try(204, "clause", `"text":"किराया हर महीने की पहली तारीख को देय है।"`)
	try(204, "playbook", rule(""))
	for kind, rests := range map[string][]string{
		"template": {`"text":"x"`, `"sections":[]`, `"sections":[{"heading":"","text":"x"}]`, `"sections":[{"heading":"H","text":"To [[ ]]"}]`, `"sections":[{"heading":"H","text":"To [[name"}]`, `"sections":[{"heading":"H","text":"name]]"}]`, `"sections":[{"heading":"H","text":"a\u0007b"}]`},
		"clause":   {`"text":""`, `"text":"` + strings.Repeat("x", 20001) + `"`, `"text":"x",` + rule("")},
		"playbook": {`"rules":[]`, `"text":"x"`, strings.Replace(rule(""), `"required":false`, `"required":true`, 1), strings.Replace(rule(""), "Liability", " ", 1)},
		"poem":     {`"text":"x"`},
	} {
		for _, rest := range rests {
			try(400, kind, rest)
		}
	}
	// The approver learns that it came from a matter, and no one which.
	o.sql("UPDATE core.people SET is_library_approver=true WHERE id=$1", o.vera)
	if got := o.library(o.vera); len(got) != 3 {
		t.Errorf("%d suggestions", len(got))
	}
}

// Two approvers decide at the same moment: one decision stands.
func TestTwoDecisionsAtOnce(t *testing.T) {
	o := newOffice(t)
	o.sql("UPDATE core.people SET is_library_approver=true WHERE id IN ($1,$2)", o.vera, o.omar)
	for range 15 {
		item, v := uuid.New(), uuid.New()
		o.ok(204, o.asha, "POST", "/library", clauseItem(item, v, "One."))
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i, c := range []struct {
			who  uuid.UUID
			body string
		}{{o.vera, approveIt}, {o.omar, refuseIt}} {
			wg.Go(func() { codes[i], _ = o.call(c.who, "POST", "/library-versions/"+v.String()+"/decision", c.body) })
		}
		wg.Wait()
		if codes[0]+codes[1] != 204+404 {
			t.Fatalf("answers %v", codes)
		}
	}
}

func TestTheSamplesAreValid(t *testing.T) {
	all, err := LibrarySamples()
	if err != nil || len(all) != 3 {
		t.Fatalf("%d samples, %v", len(all), err)
	}
	for _, s := range all {
		if !strings.Contains(s.Title, "(sample)") || !strings.Contains(s.About, "Invented") {
			t.Errorf("%q does not say that it is invented", s.Title)
		}
	}
}
