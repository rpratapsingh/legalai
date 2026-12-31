package answer

import (
	"context"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/doubt"
)

// twoVaults answers for the matters "m" and "n", and notes which files were asked for.
type twoVaults struct {
	spb.SearchServiceClient
	corepb.ActivityServiceClient
	apb.FactServiceClient
	mu   *sync.Mutex
	only map[string]string
}

func (v twoVaults) SearchMatter(_ context.Context, in *spb.SearchMatterRequest, _ ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.only[in.MatterId] = strings.Join(in.FileIds, " ")
	out := &spb.SearchMatterResponse{Closeness: 0.5}
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		out.Passages = append(out.Passages, &spb.Passage{Id: in.MatterId + n, FileId: "file-" + in.MatterId, FileName: "notice.pdf", Page: 1, Text: "The rent in " + in.MatterId + n + " is Rs. 5,100 a month."})
	}
	return out, nil
}

func (twoVaults) GetContext(_ context.Context, in *spb.GetContextRequest, _ ...grpc.CallOption) (*spb.GetContextResponse, error) {
	return &spb.GetContextResponse{Passages: []*spb.Passage{{Id: in.Id, FileId: "file-" + in.Id[:1], FileName: "deed.pdf", Page: 1, Text: "The rent deed of " + in.Id + "."}}}, nil
}

func (twoVaults) ListUnsureReadings(_ context.Context, in *corepb.ListUnsureReadingsRequest, _ ...grpc.CallOption) (*corepb.ListUnsureReadingsResponse, error) {
	if in.MatterId != "n" {
		return &corepb.ListUnsureReadingsResponse{}, nil
	}
	return &corepb.ListUnsureReadingsResponse{Lines: []*corepb.UnsureLine{{FileId: "file-n", Page: 1, ReadAs: "The rent in n1 is Rs. 5,100 a month.", Second: "The rent in n1 is Rs. 5,700 a month."}}}, nil
}

func (twoVaults) ListFacts(_ context.Context, in *apb.ListFactsRequest, _ ...grpc.CallOption) (*apb.ListFactsResponse, error) {
	return &apb.ListFactsResponse{Facts: []*apb.Fact{{Id: "fact-" + in.MatterId, Text: "The monthly rent is stricter in the notice.", PassageIds: []string{in.MatterId + "-deed"}}}}, nil
}

func TestAQuestionThatReadsTwoMattersKeepsThemApart(t *testing.T) {
	v := twoVaults{mu: &sync.Mutex{}, only: map[string]string{}}
	var told string
	var sources []*mpb.Source
	e := Engine{Files: v, Readings: v, Facts: v, Models: model{say: func(in *mpb.GenerateRequest) ([]any, error) {
		if in.Job == "claim_support" {
			return []any{`{"verdict":"supported","answers_question":true}`}, nil
		}
		told, sources = in.Turns[0].Text, in.Sources
		label := ""
		for _, s := range in.Sources {
			if strings.Contains(s.Text, "The rent in n1 ") {
				label = s.Id
			}
		}
		return []any{`{"paragraphs":[` + para("The rent is Rs. 5,100 a month.", label, "The rent in n1 is Rs. 5,100 a month") + `]}`}, nil
	}}}
	var shown []Block
	r, err := e.Run(context.Background(), Question{Text: "Which notice has the stricter monthly rent?", Confirmed: true, LookIn: "files", Matter: "m", Name: "Loom sale", Second: Second{"n", "Shop lease"}, Files: []string{"file-m"}},
		Out{Status: func(string) error { return nil }, Paragraph: func(b Block) error { shown = append(shown, b); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if v.only["m"] != "file-m" || v.only["n"] != "" {
		t.Errorf("the chosen files narrow the wrong matter: %v", v.only)
	}
	// Neither matter crowds out the other, and the facts of both are taken into account.
	from := map[string]int{}
	for _, s := range r.Read {
		from[s.Matter]++
		if want := map[string]string{"m": "Loom sale", "n": "Shop lease"}[s.ID[:1]]; s.MatterName != want {
			t.Errorf("%s is said to be from %q", s.ID, s.MatterName)
		}
	}
	if from["m"] != 4 || from["n"] != 4 || len(r.Facts) != 2 || r.FromFacts {
		t.Errorf("read %v, facts %v, from the facts alone %v", from, r.Facts, r.FromFacts)
	}
	for _, want := range []string{`In the matter "Loom sale": The monthly rent`, `In the matter "Shop lease": The monthly rent`} {
		if !strings.Contains(told, want) {
			t.Errorf("the writer was not told %q", want)
		}
	}
	for _, s := range sources {
		if !strings.Contains(s.Text, `in the matter "Loom sale")`) && !strings.Contains(s.Text, `in the matter "Shop lease")`) {
			t.Errorf("a source does not say its matter: %s", s.Text)
		}
	}
	// A figure in doubt in the second matter is marked as well.
	if len(shown) != 1 || shown[0].Warning != doubt.Unread || shown[0].Sources[0].Matter != "n" {
		t.Errorf("shown %+v", shown)
	}
}
