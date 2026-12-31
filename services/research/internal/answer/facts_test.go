package answer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/writer"
)

type saved struct {
	apb.FactServiceClient
	facts []*apb.Fact
	err   error
}

func (s saved) ListFacts(context.Context, *apb.ListFactsRequest, ...grpc.CallOption) (*apb.ListFactsResponse, error) {
	return &apb.ListFactsResponse{Facts: s.facts}, s.err
}

type tastes struct{ corepb.PreferenceServiceClient }

func (tastes) ListPreferences(context.Context, *corepb.ListPreferencesRequest, ...grpc.CallOption) (*corepb.ListPreferencesResponse, error) {
	return &corepb.ListPreferencesResponse{Texts: []string{"Begin with the conclusion."}}, nil
}

const runs = "The warranty for the loom runs for eighteen months from delivery."

type deeds struct{ spb.SearchServiceClient }

func (deeds) GetContext(_ context.Context, in *spb.GetContextRequest, _ ...grpc.CallOption) (*spb.GetContextResponse, error) {
	return &spb.GetContextResponse{Passages: []*spb.Passage{{Id: "before", FileId: "f"}, {Id: in.Id, FileId: "f", FileName: "deed.pdf", Page: 1, Text: runs}}}, nil
}

func (deeds) SearchMatter(context.Context, *spb.SearchMatterRequest, ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	return &spb.SearchMatterResponse{Passages: []*spb.Passage{{Id: "searched", FileId: "g", FileName: "other.pdf", Page: 1, Text: "Something else was found by the search here."}}}, nil
}

func TestAnAnswerBuildsOnTheCaseFacts(t *testing.T) {
	sourced := &apb.Fact{Id: "one", Text: runs, PassageIds: []string{"deed"}}
	own := &apb.Fact{Id: "two", Text: "The loom warranty matters most to the client."}
	good := `{"paragraphs":[` + para("It runs for eighteen months.", "S1", "runs for eighteen months from delivery") + `]}`
	for name, c := range map[string]struct {
		asked     Question
		facts     []*apb.Fact
		reply     string
		read      string
		fromFacts bool
	}{
		"covered by a fact":         {Question{Text: "How long does the warranty for the loom run?"}, []*apb.Fact{sourced, own}, good, "deed", true},
		"look deeper":               {Question{Text: "How long does the warranty for the loom run?", Deeper: true}, []*apb.Fact{sourced, own}, good, "deed searched", false},
		"the facts do not answer":   {Question{Text: "How long does the warranty for the loom run?"}, []*apb.Fact{sourced}, `{"paragraphs":[]}`, "deed searched", false},
		"a question about the law":  {Question{Text: "Can the warranty for the loom run longer?"}, []*apb.Fact{sourced}, good, "deed searched", false},
		"only in their own words":   {Question{Text: "Does the loom warranty matter to the client?"}, []*apb.Fact{own}, good, "searched", false},
		"about something else":      {Question{Text: "Who signed the rent agreement in Jaipur?"}, []*apb.Fact{sourced}, good, "searched", false},
		"a file that is left aside": {Question{Text: "How long does the warranty for the loom run?", Files: []string{"g"}}, []*apb.Fact{sourced}, good, "searched", false},
	} {
		var told string
		e := Engine{Files: deeds{}, Facts: saved{facts: c.facts}, Preferences: tastes{}, Models: model{say: func(in *mpb.GenerateRequest) ([]any, error) {
			switch in.Job {
			case "scope_check":
				return []any{`{"decision":"allowed"}`}, nil
			case "claim_support":
				for _, turn := range in.Turns {
					if strings.Contains(turn.Text, "Case facts that") {
						t.Errorf("%s: the checker saw the facts", name)
					}
				}
				return []any{`{"verdict":"supported","answers_question":true}`}, nil
			}
			told = in.Turns[0].Text
			for _, s := range in.Sources {
				if strings.Contains(s.Text, "matters most") {
					t.Errorf("%s: a fact in the lawyer's own words was given as a source", name)
				}
			}
			return []any{c.reply}, nil
		}}}
		c.asked.LookIn, c.asked.Matter, c.asked.Confirmed = "files", "m", true
		c.asked.Skill = writer.Skill{Name: "Brief", Text: "Name the clause.", Format: "Clause: [[number]]"}
		c.asked.SoFar = []Exchange{{Question: "Who bought it?", Answer: "The buyer did."}}
		r, err := e.Run(context.Background(), c.asked, Out{Status: func(string) error { return nil }, Paragraph: func(Block) error { return nil }})
		if err != nil {
			t.Fatal(name, err)
		}
		var read []string
		for _, s := range r.Read {
			read = append(read, s.ID)
		}
		if got := strings.Join(read, " "); got != c.read || r.FromFacts != c.fromFacts || len(r.Facts) != len(c.facts) {
			t.Errorf("%s: read %q, from facts %v, %d facts", name, got, r.FromFacts, len(r.Facts))
		}
		for _, part := range []string{c.facts[0].Text, "never cite them", "Begin with the conclusion.", "Name the clause.", "Clause: [[number]]", "Main point: The buyer did."} {
			if !strings.Contains(told, part) {
				t.Errorf("%s: the writer was not told %q", name, part)
			}
		}
	}
	e := Engine{Law: law{}, Files: deeds{}, Facts: saved{err: errors.New("down")}, Models: model{say: func(*mpb.GenerateRequest) ([]any, error) { return []any{`{"decision":"allowed"}`}, nil }}}
	if _, err := e.Run(context.Background(), Question{Text: question, LookIn: "files", Matter: "m", Confirmed: true}, Out{Status: func(string) error { return nil }}); err == nil {
		t.Error("the facts were left out without a word")
	}
	if known, err := e.Run(context.Background(), Question{Text: question, LookIn: "law", Confirmed: true}, Out{Status: func(string) error { return nil }, Paragraph: func(Block) error { return nil }}); err != nil || len(known.Facts) != 0 {
		t.Errorf("without a matter there are no facts to ask for: %v", err)
	}
}
