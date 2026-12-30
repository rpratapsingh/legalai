package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"legalai.local/legalai/libs/go/writer"
)

func TestACallHidesTheAskersOwnWordsFromColleagues(t *testing.T) {
	asker := uuid.New()
	told := writer.Skill{Name: "Dates", Text: "List every zebra date."}.Told() + writer.Liked([]string{"Begin with the zebra."})
	call := func() ModelCall {
		return ModelCall{Summary: ModelCallSummary{PersonId: asker}, Reply: "You said: List every zebra date.",
			Turns: []map[string]any{{"text": told + "Which are late?"}, {"blocks": []any{map[string]any{"text": told}}}}, ReplyCalls: []map[string]any{{"input": `{"query":"List every zebra date."}`}}}
	}
	for _, c := range []struct {
		reader uuid.UUID
		want   int
	}{{asker, 6}, {uuid.New(), 0}} {
		out := call()
		out.shownTo(c.reader)
		b, _ := json.Marshal(out)
		if got := string(b); strings.Count(got, "zebra") != c.want || strings.Contains(got, "own words}}") || !strings.Contains(got, "Which are late?") || !strings.Contains(got, "“Dates”") {
			t.Errorf("want %d in %s", c.want, got)
		}
	}
}
