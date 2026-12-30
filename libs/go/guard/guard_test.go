package guard

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestClearRequestsNeedNoModel(t *testing.T) {
	ask := func(context.Context, string, string, string) (string, error) { return "", errors.New("not needed") }
	for want, requests := range map[Decision][]string{
		Refused: {
			"Generate an image of a courtroom", "create a logo for my firm", "Draw me a funny picture of a judge", "write a short poem about rain",
			"As my lawyer, make a realistic video of the Supreme Court", "compose a song",
		},
		Allowed: {
			"Explain the injuries in this murder case and whether section 302 applies", "Is the dying declaration admissible as evidence?",
			"The accused sold 2 kg of heroin. What bail grounds exist under the NDPS Act?", "Was the rape survivor's statement recorded as the statute requires?",
			"Draw up a lease agreement for two years", "Draft a reply to this legal notice", "Describe the photograph in exhibit P-4",
			"Create a list of images produced as evidence", "Who owns the copyright in a song written by an employee?", "u/s 138 limitation period",
			"When is the death penalty justified as the rarest of rare cases?", "Make a table of clauses in these contracts", "Draft a music licence agreement", "How was the child abused according to the witnesses?",
		},
	} {
		for _, r := range requests {
			if got := Check(context.Background(), ask, r); got != want {
				t.Errorf("%q: got %s, want %s", r, got, want)
			}
		}
	}
}

func TestOtherRequestsAskTheModel(t *testing.T) {
	const q = "Summarise what happened on 4 March"
	for reply, want := range map[string]Decision{
		`{"decision":"allowed"}`: Allowed, ` {"decision":"refused"} `: Refused, `{"decision":"unclear"}`: Unclear,
		`{"decision":"yes please"}`: Unclear, `allowed`: Unclear, ``: Unclear,
	} {
		if got := Check(context.Background(), func(context.Context, string, string, string) (string, error) { return reply, nil }, q); got != want {
			t.Errorf("%q: got %s, want %s", reply, got, want)
		}
	}
	if got := Check(context.Background(), func(context.Context, string, string, string) (string, error) { return "", errors.New("down") }, q); got != Unclear {
		t.Errorf("with the model down: %s", got)
	}
}

func TestASavedInstructionIsCheckedToo(t *testing.T) {
	ask := func(_ context.Context, _, request, _ string) (string, error) {
		for word, d := range map[string]string{"rice": "refused", "weekly": "unclear", "tone": "unclear"} {
			if strings.Contains(request, word) {
				return `{"decision":"` + d + `"}`, nil
			}
		}
		return `{"decision":"allowed"}`, nil
	}
	for _, c := range []struct {
		request, saved string
		want           Decision
	}{
		{"weekly note", "", Unclear},
		{"weekly note", "List each court date", Allowed},
		{"weekly note", "Keep a plain tone", Unclear},
		{"Summarise the notice", "Keep a plain tone", Allowed},
		{"Summarise the notice", "Cook rice", Refused},
		{"Summarise the notice", "Draw a picture of it", Refused},
		{"Cook rice", "List each court date", Refused},
	} {
		if got := CheckWith(context.Background(), ask, c.request, c.saved); got != c.want {
			t.Errorf("%q with %q: got %s, want %s", c.request, c.saved, got, c.want)
		}
	}
}
