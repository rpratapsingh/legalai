package api

import "testing"

func TestEveryDecisionHasItsOwnWords(t *testing.T) {
	for on, hows := range map[string][]string{
		"date": {"confirmed", "dismissed", "reopened"}, "time_limit": {"confirmed", "dismissed", "reopened", "start_given"}, "date_check": {"confirmed", "dismissed", "reopened"},
		"problem": {"accepted", "dismissed", "reopened", "one_right", "both_right", "paper_added", "paper_given", "paper_not_needed", "paper_needed"}, "cell": {"confirmed", "corrected", "reopened"}, "edit": {"accepted", "changed", "rejected", "reopened"},
		"rule": {"settled", "unsettled"}, "draft": {"ready", "not_ready", "outline"}, "section": {"version"}, "paragraph": {"confirmed", "edited", "removed", "reopened", "added"},
		"fact": {"saved", "edited", "deleted"}, "written_document": {"ready", "not_ready", "added"}, "relation": {"confirmed", "dismissed", "reopened", "added"},
	} {
		for _, how := range hows {
			if got := decision(on, how); got == "Decided about the AI's work" || got == "" {
				t.Errorf("%s/%s has no words of its own", on, how)
			}
		}
	}
	if decision("cell", "Paid Rs. 4,50,000") != "Decided about the AI's work" {
		t.Error("something unknown should get the plain words")
	}
}
