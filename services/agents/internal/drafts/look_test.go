package drafts

import (
	"testing"

	"legalai.local/legalai/services/agents/internal/doubt"
)

const another = "The files give another figure for this as well. Check which one is right."

func TestLook(t *testing.T) {
	lease := "1. This lease is dated 9 January 2022. It covers the first floor of 21 River Street, Pune.\n2. The tenant pays a monthly rent of Rs. 30,000 on the 1st."
	change := "From 1 February 2025 the monthly rent is Rs. 36,000 in place of Rs. 30,000. Nothing else changes."
	record := "The rent for June and July 2026 has not been paid. The total sum owed on 1 August 2026 is Rs. 72,000."
	for _, c := range []struct {
		what, gap, value, source, quoted string
		all                              []string
		want                             string
	}{
		{"one figure", "monthly rent", "Rs. 30,000", lease, "a monthly rent of Rs. 30,000", []string{lease, record}, ""},
		{"written another way", "monthly rent", "Rs. 30,000.00", lease, "a monthly rent of Rs. 30,000", []string{lease}, ""},
		{"a later change", "monthly rent", "Rs. 30,000", lease, "a monthly rent of Rs. 30,000", []string{lease, change}, another},
		{"the new figure is no safer", "monthly rent", "Rs. 36,000", change, "the monthly rent is Rs. 36,000", []string{lease, change}, another},
		{"a date beside a sum", "total sum owed", "Rs. 72,000", record, "is Rs. 72,000", []string{record}, ""},
		{"two dates", "date of the lease", "9 January 2022", lease, "lease is dated 9 January 2022", []string{lease, "This lease is dated 2 May 2021."}, another},
		{"months from a date", "months not paid", "January 2022", lease, "dated 9 January 2022", []string{lease}, doubt.Far},
		{"a rent for a sum owed", "total sum owed", "Rs. 30,000", lease, "a monthly rent of Rs. 30,000", []string{lease}, doubt.Far},
		{"months", "months not paid", "June and July 2026", record, "The rent for June and July 2026 has not been paid", []string{record}, ""},
		{"days", "number of days", "15", "Give the tenant 15 days to pay.", "15 days to pay", nil, ""},
		{"no address", "name and address of the landlord", "Farah Example", lease, "x", nil, doubt.Part},
		{"an address", "name and address of the landlord", "Farah Example, 7 Hill Road", "a lease by Farah Example, 7 Hill Road (landlord)", "Farah Example, 7 Hill Road", nil, ""},
		{"a name that says nothing", "date", "9 January 2022", lease, "dated 9 January 2022", []string{lease}, ""},
		{"no figure at all", "name of the court", "City Civil Court", "x", "x", nil, ""},
	} {
		if got := look(c.gap, c.value, c.source, c.quoted, c.all); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}
