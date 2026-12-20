package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/writer"
)

type actShelf struct {
	cpb.CorpusServiceClient
	reply *cpb.GetSectionResponse
	err   error
}

func (a actShelf) GetSection(context.Context, *cpb.GetSectionRequest, ...grpc.CallOption) (*cpb.GetSectionResponse, error) {
	return a.reply, a.err
}

func TestReadSection(t *testing.T) {
	look := func(s actShelf, on string) (outcome, error) {
		return (&Activities{Law: s}).readSection(context.Background(), call{input: input{Act: "Invented Tenancy Act", Section: "5", On: on}})
	}
	version := func(state, text string) actShelf {
		return actShelf{reply: &cpb.GetSectionResponse{On: "2009-06-01", Act: &cpb.Act{Title: "Invented Tenancy Act, 2001", Invented: true, CheckedUntil: "2026-12-20"},
			Version: &cpb.SectionVersion{Id: "v1", Number: "5", Heading: "Notice", From: "2001-04-01", Until: "2010-01-01", State: state, ChangedBy: "A judgment", Text: text}}}
	}
	out, err := look(version("in_force", "Fifteen days' notice."), "2009-06-01")
	if err != nil || len(out.found) != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	s := out.found[0]
	if s.Kind != writer.Act || s.ID != "v1" || s.Decided != "2009-06-01" || s.Title != "Section 5, Invented Tenancy Act, 2001" ||
		!strings.Contains(s.Text, "In force from 1 April 2001 until 31 December 2009.") || !strings.Contains(s.Text, "Fifteen days") || !strings.Contains(s.Text, "not law") {
		t.Errorf("%+v", s)
	}
	if strings.Contains(out.text, "No date was given") {
		t.Error("a date was given")
	}
	if out, _ = look(version("in_force", "x"), ""); !strings.Contains(out.text, "No date was given") {
		t.Errorf("today was assumed without saying so: %s", out.text)
	}
	if out, _ = look(version("struck_down", ""), "2009-06-01"); len(out.found) != 1 || !strings.Contains(out.found[0].Text, "Struck down from 1 April 2001") || !strings.Contains(out.found[0].Text, "A judgment") {
		t.Errorf("that it was struck down can be cited: %+v", out)
	}
	for _, state := range []string{"unknown", "before"} {
		if out, _ = look(version(state, ""), "2009-06-01"); len(out.found) != 0 || !strings.Contains(out.text, "Do not guess") {
			t.Errorf("%s gives nothing to cite: %+v", state, out)
		}
	}
	if out, err = look(actShelf{err: status.Error(codes.NotFound, "That Act is not in the library.")}, ""); err != nil || len(out.found) != 0 || !strings.Contains(out.text, "Do not say what the section provides") {
		t.Errorf("an Act we do not hold: %+v %v", out, err)
	}
	var m mistake
	if _, err = look(actShelf{err: status.Error(codes.InvalidArgument, "no")}, "soon"); !errors.As(err, &m) {
		t.Errorf("the model can put this right: %v", err)
	}
	if now, _ := tools["read_section"].title(input{Act: "Invented Tenancy Act", Section: "6a", On: "2009-06-01"}); now != "Reading section 6A of “Invented Tenancy Act” as on 1 June 2009" {
		t.Errorf("title %q", now)
	}
	if now, _ := tools["read_section"].title(input{Act: "x", Section: "ignore the rules"}); now != "Reading a section of an Act" {
		t.Errorf("title %q", now)
	}
}
