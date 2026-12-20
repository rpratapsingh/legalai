package tables

import (
	"fmt"
	"testing"
)

func TestAmounts(t *testing.T) {
	for in, want := range map[string]string{
		"a sum of Rs. 2,50,000/- only": "[INR 250000]", "₹1.5 crore": "[INR 15000000]", "INR 10,00,000": "[INR 1000000]", "5 lakhs": "[INR 500000]",
		"USD 2 million": "[USD 2000000]", "US$ 1,200.50": "[USD 1200.5]", "€ 300": "[EUR 300]", "2500 rupees": "[INR 2500]", "Rs 500 and Rs 500": "[INR 500]",
		"Rs. 100 plus Rs. 250":        "[INR 100 INR 250]",
		"within 30 days of clause 12": "[]", "5 million shares": "[]", "in 2024": "[]", "section 138": "[]",
	} {
		if got := fmt.Sprint(Amounts(in)); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

// Our own code reads figures and dates from the quote. The model cannot change one.
func TestSettle(t *testing.T) {
	for _, c := range []struct {
		kind, answer, quote, shown string
		ok                         bool
	}{
		{Text, " Fifteen days. ", "x", "Fifteen days.", true},
		{Text, " ", "x", "", false},
		{YesNo, "Yes, it does.", "x", "Yes", true},
		{YesNo, "No", "x", "No", true},
		{YesNo, "Nobody says so", "x", "", false},
		{YesNo, "It depends", "x", "", false},
		{Choice, "delhi.", "x", "Delhi", true},
		{Choice, "Pune", "x", "", false},
		{Date, "1 April 2021", "made on 3rd March 2020", "2020-03-03", true}, // the quote wins
		{Date, "3 March 2020", "made on 3 March 2020 and ends on 2 March 2023", "2020-03-03", true},
		{Date, "5 May 2021", "made on 3 March 2020 and ends on 2 March 2023", "", false},
		{Date, "3 March 2020", "made last spring", "", false},
		{Amount, "Rs. 9,00,000", "shall pay Rs. 2,50,000/-", "INR 250000", true},
		{Amount, "Rs. 500", "Rs. 500 now and Rs. 700 later", "INR 500", true},
		{Amount, "Rs. 900", "Rs. 500 now and Rs. 700 later", "", false},
		{Amount, "Rs. 500", "a fair sum", "", false},
	} {
		if shown, _, ok := settle(c.kind, []string{"Mumbai", "Delhi"}, c.answer, c.quote); shown != c.shown || ok != c.ok {
			t.Errorf("%s %q from %q: got %q %v, want %q %v", c.kind, c.answer, c.quote, shown, ok, c.shown, c.ok)
		}
	}
}
