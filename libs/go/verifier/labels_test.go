package verifier

import "testing"

func TestOurLabelsAreNeverShown(t *testing.T) {
	given := map[string]string{"S1": "", "S2": ""}
	for in, want := range map[string]string{
		"S1 says that either side may end it.":      "The source says that either side may end it.",
		"Either side may end it (S1).":              "Either side may end it.",
		"Either side may end it [S1, S2].":          "Either side may end it.",
		"It ended. S2 says why.":                    "It ended. The source says why.",
		"As source S1 and S2 show, it ended.":       "As the source and the source show, it ended.",
		"The S1 says so.":                           "The source says so.",
		"Payment is due under S9 of the contract.":  "Payment is due under S9 of the contract.",
		"Section 138 and BS1 stay, and so does s1.": "Section 138 and BS1 stay, and so does s1.",
		"Nothing to change.":                        "Nothing to change.",
	} {
		if got := WithoutLabels(in, given); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}
