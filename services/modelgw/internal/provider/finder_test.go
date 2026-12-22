package provider

import (
	"context"
	"strings"
	"testing"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

func TestTheFinderAnswersFromTheText(t *testing.T) {
	system := "<source id=\"S1\">\n(Document from the case)\nThe monthly rent is Rs. 25,000/- for the yard. Loom 1 was delivered on 3 May 2015.\n</source>\n<source id=\"S2\">\nNothing about money here at all. A penalty of 5 rupees falls due. Loom 1 was delivered on 4 May 2015.\n</source>"
	ask := func(schema, prompt string) (out string) {
		t.Helper()
		_, err := Fake{}.Generate(context.Background(), routes.Route{Model: finderModel}, Prompt{System: system, Schema: []byte(schema), Messages: []Message{{Role: "user", Blocks: []Block{{Text: prompt}}}}}, func(e Event) error { out += e.Text; return nil })
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := ask(`{"answers"}`, "Question:\nWhat is the monthly rent?\nAnswer with one amount."); !strings.Contains(got, `"source":"S1"`) || !strings.Contains(got, "Rs. 25,000/- for the yard.") || strings.Count(got, `"quote"`) != 1 {
		t.Errorf("got %s", got)
	}
	if got := ask(`{"answers"}`, "Question:\nDo disputes go to arbitration?"); got != `{"answers":[]}` {
		t.Errorf("what is not there is not found: %s", got)
	}
	if got := ask(`{"problems"}`, "x"); strings.Count(got, `"risk"`) != 1 || strings.Count(got, "delivered on") != 2 {
		t.Errorf("got %s", got)
	}
	if got := ask(`{"pairs"}`, "x"); strings.Count(got, `"first":"S1"`) != 1 || !strings.Contains(got, `"second":"S2"`) {
		t.Errorf("got %s", got)
	}
}
