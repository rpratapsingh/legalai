package store

import (
	"slices"
	"testing"

	pb "legalai.local/legalai/contracts/gen/go/searchv1"
)

func TestACorrectionNeedsExactlyOnePlace(t *testing.T) {
	page := []string{"Seals 40 at 5,1 100 each. Paid 40 and 1,400.", "मूल्य ₹ 90 है। Total 90.50 due"}
	for name, c := range map[string]struct {
		read, says string
		want       []string
	}{
		"a line":                       {"Seals 40 at 5,1 100", "Seals 40 at 5,100", []string{"Seals 40 at 5,100 each. Paid 40 and 1,400.", page[1]}},
		"spaces do not matter":         {"  Paid   40 ", "Paid  46", []string{"Seals 40 at 5,1 100 each. Paid 46 and 1,400.", page[1]}},
		"twice on the page":            {"40", "46", nil},
		"a piece of a longer figure":   {"400", "460", nil},
		"a piece before a decimal":     {"Total 90", "Total 96", nil},
		"in the second passage":        {"₹ 90", "₹ 96", []string{page[0], "मूल्य ₹ 96 है। Total 90.50 due"}},
		"not there":                    {"Impellers 12", "Impellers 13", nil},
		"before the end of a sentence": {"1,400", "1,460", []string{"Seals 40 at 5,1 100 each. Paid 40 and 1,460.", page[1]}},
	} {
		got, applied := correct(page, []*pb.Correction{{ReadAs: squeeze(c.read), Corrected: c.says}})
		if applied[0] != (c.want != nil) || c.want != nil && !slices.Equal(got, c.want) || c.want == nil && !slices.Equal(got, page) {
			t.Errorf("%s: %v %q", name, applied, got)
		}
	}
	// Several at once, of other lengths, and one inside another.
	got, applied := correct(page, []*pb.Correction{{ReadAs: "1,400", Corrected: "14,00,000"}, {ReadAs: "Seals 40", Corrected: "Mechanical seals 4"}, {ReadAs: "Seals", Corrected: "x"}})
	if !slices.Equal(applied, []bool{true, true, false}) || got[0] != "Mechanical seals 4 at 5,1 100 each. Paid 40 and 14,00,000." {
		t.Errorf("together: %v %q", applied, got)
	}
}
