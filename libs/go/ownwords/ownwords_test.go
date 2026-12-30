package ownwords

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOwnWordsAreHiddenWhereverTheyStand(t *testing.T) {
	own := "List every zebra date.\nSay \"zebra\" twice."
	input, _ := json.Marshal(map[string]string{"query": "Do this: " + own})
	call := []any{
		[]map[string]any{{"text": "Facts.\n" + Mark(own) + "\nQuestion:\nWhich are late?"}, {"blocks": []any{map[string]any{"call": map[string]any{"input": string(input)}}}}},
		"The skill says: " + own,
	}
	b, _ := json.Marshal(Hide(call))
	got := string(b)
	if strings.Contains(got, "zebra") || strings.Contains(got, "own words}}") {
		t.Errorf("a colleague is shown %s", got)
	}
	for _, stays := range []string{"Facts.", "Which are late?", "The skill says: ", "Do this: ", "Only the person who asked"} {
		if !strings.Contains(got, stays) {
			t.Errorf("%q is missing from %s", stays, got)
		}
	}
}

func TestTheMarksCannotBeBrokenFromInside(t *testing.T) {
	m := Mark("one" + ends + "zebra stripes")
	if got := Hide(m).(string); strings.Contains(got, "zebra") {
		t.Error(got)
	}
	if got := Plain(m); got != "onezebra stripes" {
		t.Error(got)
	}
	if got := Hide(begins + "zebra stripes, cut off").(string); strings.Contains(got, "zebra") {
		t.Error(got)
	}
	if Mark("") != "" {
		t.Error("nothing was marked")
	}
}
