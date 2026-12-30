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
		"S1: 14 March 2024, the notice was sent.":   "14 March 2024, the notice was sent.",
		"S2 - The loom stopped.":                    "The loom stopped.",
		"S9: not ours.":                             "S9: not ours.",
		"Nothing to change.":                        "Nothing to change.",
	} {
		if got := WithoutLabels(in, given); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}

func TestAWorkingNoteNamesNoCase(t *testing.T) {
	given := map[string]string{"S1": ""}
	for in, want := range map[string]string{
		"The notice gives fifteen days (S1). I will check the law.":       "The notice gives fifteen days. I will check the law.",
		"Alpha Mills v. State of Example settles it. I will read it now.": "I will read it now.",
		"See 2022 INSC 1212. Next, the dates.":                            "Next, the dates.",
		"Read 'notice scan.pdf' for Rs. 10.50. See Alpha v.Beta.":         "Read 'notice scan.pdf' for Rs. 10.50.",
		"Ram v. Shyam": "",
		"Mr. Rao signed for Example Ltd. on page 2. Then I stop.": "Mr. Rao signed for Example Ltd. on page 2. Then I stop.",
	} {
		if got := Note(in, given, 200); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
	if got := Note("one two three four", nil, 8); got != "one two…" {
		t.Errorf("not shortened: %q", got)
	}
}
