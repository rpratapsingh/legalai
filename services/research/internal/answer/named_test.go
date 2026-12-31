package answer

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
)

// shelf holds one passage of each file, and remembers which files were asked for.
type shelf struct {
	spb.SearchServiceClient
	only *[]string
}

func (s shelf) SearchMatter(_ context.Context, in *spb.SearchMatterRequest, _ ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	*s.only = in.FileIds
	return &spb.SearchMatterResponse{Closeness: 0.1, Passages: []*spb.Passage{{Id: "a1", FileId: "a", FileName: "lease.pdf", Text: "The lease ends in May."}}}, nil
}

func (shelf) GetContext(_ context.Context, in *spb.GetContextRequest, _ ...grpc.CallOption) (*spb.GetContextResponse, error) {
	if in.Id == "gone" {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &spb.GetContextResponse{Passages: []*spb.Passage{{Id: "before", FileId: in.Id[:1]}, {Id: in.Id, FileId: in.Id[:1], FileName: "f.pdf", Text: "Words of " + in.Id + "."}}}, nil
}

type books struct{ law }

func (books) GetPassages(_ context.Context, in *cpb.GetPassagesRequest, _ ...grpc.CallOption) (*cpb.GetPassagesResponse, error) {
	return &cpb.GetPassagesResponse{Passages: []*cpb.Passage{{Id: in.Ids[0], Title: "OLD v. CASE", Text: "The old holding."}}}, nil
}

func (books) SearchLaw(context.Context, *cpb.SearchLawRequest, ...grpc.CallOption) (*cpb.SearchLawResponse, error) {
	return &cpb.SearchLawResponse{Closeness: 0.9, Passages: found.passages}, nil
}

func TestANamedThreadIsReadAgainAndNeverCited(t *testing.T) {
	named := []Exchange{{Question: "When does it end?", Answer: "It ends in May, as we said.", Cited: []Cited{{Kind: File, ID: "a1"}, {Kind: File, ID: "b2"}, {Kind: File, ID: "gone"}, {Kind: Law, ID: "old"}}}}
	for name, c := range map[string]struct {
		look  string
		files []string
		want  string
	}{
		"everything":        {"both", nil, "a1 b2 old a b"},
		"chosen files only": {"both", []string{"a"}, "a1 old a b"},
		"files only":        {"files", nil, "a1 b2"},
		"law only":          {"law", nil, "old a b"},
	} {
		var only []string
		var told string
		var given []string
		e := Engine{Law: books{}, Files: shelf{only: &only}, Models: model{say: func(in *mpb.GenerateRequest) ([]any, error) {
			if in.Job == "claim_support" {
				return []any{`{"verdict":"supported","answers_question":true}`}, nil
			}
			told = in.Turns[0].Text
			for _, s := range in.Sources {
				if strings.Contains(s.Text, "as we said") {
					t.Errorf("%s: an earlier answer was given as a source", name)
				}
			}
			return []any{`{"paragraphs":[]}`}, nil
		}}}
		r, err := e.Run(context.Background(), Question{Text: question, LookIn: c.look, Matter: "m", Files: c.files, Named: named}, Out{Status: func(string) error { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range r.Read {
			given = append(given, s.ID)
		}
		if got := strings.Join(given, " "); got != c.want {
			t.Errorf("%s: read %q, want %q", name, got, c.want)
		}
		if !strings.Contains(told, "Answered: It ends in May, as we said.") || !strings.Contains(told, "not a source") {
			t.Errorf("%s: the writer was told %q", name, told)
		}
		if c.look != "law" && !slices.Equal(only, c.files) {
			t.Errorf("%s: searched only %v", name, only)
		}
	}
}
