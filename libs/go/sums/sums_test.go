package sums

import (
	"testing"
	"time"
)

var now = time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)

func TestAFigureMustStandInItsSource(t *testing.T) {
	for _, c := range []struct {
		value, source string
		want          bool
	}{
		{"Rs. 5,00,000", "The buyer paid Rs. 5,00,000/- on delivery.", true},
		{"₹5,00,000", "The buyer paid Rs 5 lakhs on delivery.", true},
		{"Rs. 5", "The buyer paid Rs. 5 lakh on delivery.", false},
		{"Rs. 5,00,000", "The buyer paid Rs. 5,10,000 on delivery.", false},
		{"Rs. 5 lakh", "The buyer paid Rs. 5 lakh 20 thousand.", false},
		{"Rs. 5 lakh", "Between Rs. 5 to 6 lakh was paid.", false},
		{"Rs. 2 crores", "A price of INR 2,00,00,000.00 was agreed.", true},
		{"Rs. 2 million", "A price of Rs. 2 million was agreed.", false},
		{"1,25,000", "Particulars Amount (Rs.) Pump set 1,25,000 Fitting 15,000", true},
		{"15,000", "Particulars Amount (Rs.) Pump set 1,15,000", false},
		{"25,000", "Rs. 10 was the fee. USD 25,000 was the price.", false},
		{"25,000", "The price was 25,000.", false}, // of what?
		{"18% per annum", "with interest at 18% p.a. until payment", true},
		{"18%", "with interest at 18 per cent per annum", true},
		{"18% per annum", "with interest at 18% per month", false},
		{"2% per annum", "with interest at 2% on delay", false}, // nothing says for how long
		{"24% per annum", "with interest at 18% per annum", false},
		{"5 March 2024", "Notice was served on 05.03.2024.", true},
		{"5 March 2024", "Notice was served on 05.04.2024.", false},
		{"5 March", "Notice was served on 5 March.", false},
		{"fifteen days", "to pay within 15 days of receipt of this notice", true},
		{"15 days", "to pay within 15 working days of receipt of this notice", false},
		{"30 days", "to pay within 15 days of receipt of this notice", false},
		{"Today", "", true},
		{"some money", "some money was paid", false},
		{"", "Rs. 5", false},
	} {
		if _, ok := Read(c.value, c.source, now); ok != c.want {
			t.Errorf("Read(%q, %q) = %v", c.value, c.source, ok)
		}
	}
}

func TestSums(t *testing.T) {
	const source = `Rs. 2,00,000 and Rs. 3,50,000.50 and Rs. 5,00,000 were paid. Interest at 18% per annum. Dated 31 January 2024, 1 March 2024 and 5 March 2025. Pay within one month of receipt.`
	for _, c := range []struct {
		kind    string
		values  []string
		answer  string
		working string
	}{
		{Sum, []string{"Rs. 2,00,000", "Rs. 3,50,000.50"}, "₹5,50,000.50", "₹2,00,000 + ₹3,50,000.50 = ₹5,50,000.50"},
		{Sum, []string{"Rs. 2,00,000"}, "", ""},
		{Sum, []string{"Rs. 2,00,000", "1 March 2024"}, "", ""},
		{Difference, []string{"Rs. 2,00,000", "Rs. 5,00,000"}, "−₹3,00,000", "₹2,00,000 − ₹5,00,000 = −₹3,00,000"},
		{Days, []string{"31 January 2024", "1 March 2024"}, "30 days", "31 January 2024 to 1 March 2024 = 30 days"},
		{Days, []string{"1 March 2024", "31 January 2024"}, "", ""},
		{DateAfter, []string{"31 January 2024", "one month"}, "29 February 2024", "31 January 2024 + 1 month = 29 February 2024"},
		// 5,00,000 × 0.18 × 369 ÷ 365
		{Interest, []string{"Rs. 5,00,000", "18% per annum", "1 March 2024", "5 March 2025"}, "₹90,986.30", "₹5,00,000 × 18% a year × 369 days ÷ 365 = ₹90,986.30"},
		{Interest, []string{"Rs. 5,00,000", "18% per annum", "1 March 2024"}, "", ""},
		{"product", []string{"Rs. 2,00,000", "Rs. 5,00,000"}, "", ""},
	} {
		var figures []Figure
		for _, v := range c.values {
			f, ok := Read(v, source, now)
			if !ok {
				t.Fatalf("%q was not found", v)
			}
			figures = append(figures, f)
		}
		r, ok := Work(c.kind, figures)
		if ok != (c.answer != "") || r.Answer != c.answer || r.Working != c.working {
			t.Errorf("%s of %v = %+v, %v", c.kind, c.values, r, ok)
		}
	}
}
