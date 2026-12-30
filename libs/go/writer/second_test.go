package writer

import (
	"context"
	"strings"
	"testing"

	"legalai.local/legalai/libs/go/verifier"
)

func reread(t *testing.T, m model, opposed bool) ([]*Block, Reading) {
	t.Helper()
	all := []Block{{Text: "The pump cost two lakh.", Sources: papers[:1]}, {Text: "Fitting is free.", Sources: papers[1:2]}, {Text: "The site is in Pune.", Sources: papers[2:]}}
	got, r, err := Writer{Models: m}.Reread(context.Background(), "What is due?", papers, all, opposed)
	if err != nil || len(got) != len(all) {
		t.Fatal(len(got), err)
	}
	return got, r
}

func TestAFindingNeedsProof(t *testing.T) {
	free := `{"text":"Fitting costs Rs. 3,50,000.","sources":["S2"],"quote":"Amount payable Rs. 3,50,000"}`
	none := `{"text":"","sources":[],"quote":""}`
	find := func(problem, source, quote, better string) string {
		return `{"findings":[{"paragraph":2,"problem":"` + problem + `","source":"` + source + `","quote":"` + quote + `","better":` + better + `}]}`
	}
	for name, c := range map[string]struct {
		m             model
		opposed       bool
		text, warning string // of the second block; no text means it was removed
		want          Reading
	}{
		"repaired":           {model{reply: find("contradicted", "S2", "Amount payable Rs. 3,50,000", free)}, false, "Fitting costs Rs. 3,50,000.", "", Reading{true, 3, 1, 0}},
		"repair unsupported": {model{reply: find("contradicted", "S2", "Amount payable Rs. 3,50,000", free), denies: "Fitting costs"}, false, "", "", Reading{true, 3, 0, 1}},
		"no repair":          {model{reply: find("missing_condition", "S2", "Amount payable Rs. 3,50,000", none)}, false, "", "", Reading{true, 3, 0, 1}},
		"another's words":    {model{reply: find("contradicted", "S1", "Amount payable Rs. 3,50,000", none)}, false, "Fitting is free.", "", Reading{true, 3, 0, 0}},
		"too few words":      {model{reply: find("contradicted", "S2", "Amount payable", none)}, false, "Fitting is free.", "", Reading{true, 3, 0, 0}},
		"a firm rule":        {model{reply: find("breaks_rule", "", "", none)}, false, "Fitting is free.", RuleBroken, Reading{true, 3, 0, 0}},
		"disagrees":          {model{reply: find("contradicts_itself", "", "", none)}, false, "Fitting is free.", Disagrees, Reading{true, 3, 0, 0}},
		"meant to disagree":  {model{reply: find("contradicts_itself", "", "", none)}, true, "Fitting is free.", "", Reading{true, 3, 0, 0}},
		"unreadable":         {model{reply: "Fine."}, false, "Fitting is free.", "", Reading{}},
		"another shape":      {model{reply: `{"all":"well"}`}, false, "Fitting is free.", "", Reading{}},
	} {
		got, r := reread(t, c.m, c.opposed)
		if r != c.want || got[0] == nil || got[2] == nil {
			t.Errorf("%s: %+v", name, r)
		}
		switch b := got[1]; {
		case b == nil && c.text != "":
			t.Errorf("%s: removed", name)
		case b != nil && (b.Text != c.text || b.Warning != c.warning):
			t.Errorf("%s: %q, %q", name, b.Text, b.Warning)
		}
	}
}

func TestPointsOfTheOtherSide(t *testing.T) {
	point := func(text, sources, strength, reply string) string {
		return `{"text":"` + text + `","sources":[` + sources + `],"quote":"Interest at 18% per annum on delay","strength":"` + strength + `","reply":{"text":"` + reply + `","sources":["S2"],"quote":"Invoice for fitting work"}}`
	}
	m := model{reply: `{"points":[` + strings.Join([]string{
		point("Interest runs.", `"S1","S2"`, "strong", "Not on fitting."),
		point("Interest runs still.", `"S1"`, "strong", ""),
		point("Interest is small.", `"S1"`, "weak", "Denied reply."),
		point("Interest is owed.", `"S9"`, "strong", "Never seen."),
	}, ",") + `]}`, denies: "Claim:\nDenied"}
	got, r, err := Writer{Models: m}.Against(context.Background(), "What is due?", Sides{Client: "Asha Mills"}, papers)
	if err != nil || len(got) != 3 || r.Removed != 2 || r.Reasons[verifier.UnknownSource] != 1 {
		t.Fatalf("%d points, %+v, %v", len(got), r, err)
	}
	if got[0].Strength != Strong || got[0].Reply == nil || got[1].Strength != Fair || got[1].Reply != nil || got[2].Strength != Weak || got[2].Reply != nil {
		t.Errorf("%+v", got)
	}
	if s := (Sides{Client: "Asha Mills", Ours: "buyer"}).Told(); s != "We act for Asha Mills (buyer). The other side is whoever opposes our client." {
		t.Error(s)
	}
}

func TestAPointIsLookedAtAgainAfterARepair(t *testing.T) {
	reply := Block{Text: "Not so."}
	was := Point{Claim: Block{Text: "Less.", Sources: papers[:1], Quoted: true}, Strength: Strong, Reply: &reply}
	if got := was.Again(); got.Strength != Fair || got.Reply.Warning != Reworded || reply.Warning != "" {
		t.Errorf("%+v, reply %+v", got, got.Reply)
	}
}
