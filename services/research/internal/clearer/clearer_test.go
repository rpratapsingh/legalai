package clearer

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestAProposalSaysOnlyWhatWasAsked(t *testing.T) {
	const asked = `was notice under section 138 sent by Ramesh in time, see "notice scan.pdf", cheque 4 march 2024`
	for name, c := range map[string]struct {
		proposed string
		want     Outcome
	}{
		"clearer":            {`Was the notice under section 138 sent by Ramesh in time? The cheque is dated 4 March 2024. See "notice scan.pdf".`, Clearer},
		"in points":          {"1. Was the notice under section 138 sent by Ramesh in time, given the cheque of 4 March 2024?\n2. What does \"notice scan.pdf\" say?", Clearer},
		"a new section":      {`Was the notice under section 138 or 142 sent by Ramesh in time? The cheque is dated 4 March 2024. See "notice scan.pdf".`, Same},
		"a date left out":    {`Was the notice under section 138 sent by Ramesh in time? See "notice scan.pdf".`, Same},
		"a new person":       {`Did Ramesh send Suresh the notice under section 138 in time? The cheque is dated 4 March 2024. See "notice scan.pdf".`, Same},
		"another file":       {`Was the notice under section 138 sent by Ramesh in time? The cheque is dated 4 March 2024. See "the notice".`, Same},
		"nothing changed":    {`Was notice under Section 138 sent by Ramesh in time, see "notice scan.pdf", cheque 4 March 2024?`, Same},
		"nothing written":    {"", Same},
		"an answer in reply": {"Yes, the notice was sent within 15 days.", Same},
	} {
		reply, _ := json.Marshal(map[string]string{"clearer": c.proposed})
		got, text, err := Propose(context.Background(), nil, says(string(reply), nil), asked)
		if err != nil || got != c.want || (got == Clearer) != (text == c.proposed && text != "") {
			t.Errorf("%s: got %q %q %v, want %q", name, got, text, err, c.want)
		}
	}
}

func says(reply string, err error) func(context.Context, string, string, string) (string, error) {
	return func(context.Context, string, string, string) (string, error) { return reply, err }
}

func TestAModelsControlWordsNeverReachTheLawyer(t *testing.T) {
	for reply, want := range map[string]string{
		`{"clearer":"was the lease signed /no_think"}`:  "",
		`{"clearer":"Who signed the lease? /no_think"}`: "Who signed the lease?",
	} {
		if _, text, err := Propose(context.Background(), nil, says(reply, nil), "was the lease signed"); err != nil || text != want {
			t.Errorf("%s gave %q %v", reply, text, err)
		}
	}
}

func TestOtherEndings(t *testing.T) {
	never := func(context.Context, string, string, string) (string, error) {
		t.Error("a refused request was sent to be reworded")
		return "", nil
	}
	if got, _, _ := Propose(context.Background(), nil, never, "Draw me a picture of a cat"); got != Refused {
		t.Errorf("a picture: %q", got)
	}
	// Unclear is no reason to refuse: rewording is what such a question needs.
	if got, _, _ := Propose(context.Background(), says(`{"decision":"unclear"}`, nil), says(`{"clearer":"Who signed it, and when?"}`, nil), "who signed and when"); got != Clearer {
		t.Errorf("an unclear one: %q", got)
	}
	if got, _, err := Propose(context.Background(), nil, says(`{"clearer":"Was the lea`, nil), "was the lease signed"); got != Same || err != nil {
		t.Errorf("a reply cut short: %q %v", got, err)
	}
	if _, _, err := Propose(context.Background(), nil, says("", errors.New("down")), "was the lease signed"); err == nil {
		t.Error("an outage was hidden")
	}
}
