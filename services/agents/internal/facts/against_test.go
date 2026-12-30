package facts

import (
	"context"
	"testing"

	"legalai.local/legalai/libs/go/alike"
)

func TestOurCodeFindsAFactThatDisagrees(t *testing.T) {
	saved := []Fact{{Text: "The notice was sent on 3 March 2025."}, {Text: "The rent is Rs. 25,000 a month."}, {Text: "The buyer accepted the loom."}}
	for text, want := range map[string]int{
		"The notice was sent on 5 March 2025":     0,
		"Notice was sent on 3rd March 2025.":      -1, // the same day
		"The rent is Rs. 20,000 a month":          1,
		"The rent is Rs 25000 a month":            -1,
		"The buyer never accepted the loom.":      2,
		"The hearing is at Jaipur on 9 May 2025.": -1,
	} {
		got := -1
		for i, f := range saved {
			if clash(alike.Read(text), alike.Read(f.Text)) {
				got = i
				break
			}
		}
		if got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
	if at, err := Against(context.Background(), nil, "The hearing is at Jaipur.", saved); at != -1 || err != nil {
		t.Errorf("a fact about something else: %d %v", at, err)
	}
}
