package alike

import "testing"

func TestWhatASentenceIsAbout(t *testing.T) {
	got := Read("How long does the warranty for the looms run?")
	if len(got.Words) != 3 || !got.Words["warranty"] || !got.Words["loom"] || !got.Words["run"] || got.Not {
		t.Errorf("%+v", got)
	}
	if n := Shared(got, Read("The warranty for the loom runs for 18 months.")); n != 3 {
		t.Errorf("%d words in common", n)
	}
	day := Read("It wasn't sent on 3rd March, for Rs. 25,000.")
	if !day.Not || !day.Figures["3"] || !day.Figures["mar"] || !day.Figures["25000"] {
		t.Errorf("%+v", day)
	}
	if hindi := Read("नोटिस मार्च में भेजा गया था"); !hindi.Words["नोटिस"] {
		t.Errorf("%+v", hindi)
	}
}
