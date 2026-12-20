package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
)

type codeTable struct {
	cpb.CorpusServiceClient
	err   error
	asked []string
}

func (c *codeTable) GetCounterparts(_ context.Context, in *cpb.GetCounterpartsRequest, _ ...grpc.CallOption) (*cpb.GetCounterpartsResponse, error) {
	c.asked = append(c.asked, in.Code+" "+in.Text)
	if c.err != nil {
		return nil, c.err
	}
	out := &cpb.GetCounterpartsResponse{Rule: "Older offences stay.", OldCode: &cpb.Code{Code: "IPC"}, NewCode: &cpb.Code{Code: "BNS"}}
	row := func(section string, kind string, ok bool, old, new string) {
		out.Sections = append(out.Sections, &cpb.SectionCounterparts{Section: section, Known: true, Counterparts: []*cpb.Counterpart{{Kind: kind, Confirmed: ok, OldSection: old, NewSection: new, Topic: "Cheating"}}})
	}
	for _, s := range strings.Split(in.Text, ", ") {
		switch in.Code + s {
		case "IPC420":
			row(s, "merged", true, "420", "318(4)")
		case "IPC497":
			row(s, "dropped", false, "497", "")
		case "BNS318":
			row(s, "merged", true, "420", "318(4)")
		default:
			out.Sections = append(out.Sections, &cpb.SectionCounterparts{Section: s})
		}
	}
	return out, nil
}

func notes(t *testing.T, c *codeTable, text string) SectionNotes {
	t.Helper()
	r, err := (&server{law: c}).SectionNotes(context.Background(), SectionNotesRequestObject{Body: &SectionNotesJSONRequestBody{Text: text}})
	if err != nil {
		t.Fatal(err)
	}
	return SectionNotes(r.(SectionNotes200JSONResponse))
}

func TestSectionNotes(t *testing.T) {
	got := notes(t, &codeTable{}, "He was charged under sections 420 and 497 of the Indian Penal Code and section 999 IPC. See section 318 BNS.")
	if !got.Checked || len(got.Notes) != 2 || len(got.Rules) != 1 {
		t.Fatalf("one note for each change, and the rule once: %+v", got)
	}
	if n := got.Notes[0]; n.Section != "420" || !n.Old || n.OtherCode != "BNS" || n.Others[0].Section != "318(4)" || !n.Confirmed {
		t.Errorf("%+v", n)
	}
	if n := got.Notes[1]; n.Section != "497" || len(n.Others) != 0 || n.Confirmed {
		t.Errorf("a section that was dropped, not reviewed: %+v", n)
	}
	if got = notes(t, &codeTable{}, "Section 318 BNS applies."); len(got.Notes) != 1 || got.Notes[0].Old || got.Notes[0].OtherCode != "IPC" || got.Notes[0].Others[0].Section != "420" {
		t.Errorf("new to old: %+v", got)
	}
	quiet := &codeTable{}
	if got = notes(t, quiet, "Section 138 of the Negotiable Instruments Act."); !got.Checked || len(got.Notes) != 0 || len(quiet.asked) != 0 {
		t.Errorf("nothing to look up: %+v, asked %v", got, quiet.asked)
	}
	for name, err := range map[string]error{"down": errors.New("down"), "not loaded": status.Error(codes.NotFound, "no")} {
		if got = notes(t, &codeTable{err: err}, "section 420 IPC"); got.Checked || len(got.Notes) != 0 {
			t.Errorf("%s must not look like a clean result: %+v", name, got)
		}
	}
	if _, err := (&server{law: quiet}).SectionNotes(context.Background(), SectionNotesRequestObject{Body: &SectionNotesJSONRequestBody{Text: strings.Repeat("a", 60_001)}}); !errors.Is(err, errInvalid) {
		t.Errorf("a text that is too long: %v", err)
	}
}
