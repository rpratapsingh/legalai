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
)

type codeTable struct {
	cpb.CorpusServiceClient
	reply *cpb.GetCounterpartsResponse
	err   error
}

func (c codeTable) GetCounterparts(context.Context, *cpb.GetCounterpartsRequest, ...grpc.CallOption) (*cpb.GetCounterpartsResponse, error) {
	return c.reply, c.err
}

func TestMapSection(t *testing.T) {
	reply := &cpb.GetCounterpartsResponse{Rule: "Older offences stay.", OldCode: &cpb.Code{Code: "IPC"}, NewCode: &cpb.Code{Code: "BNS"}, Sections: []*cpb.SectionCounterparts{
		{Section: "302", Known: true, Counterparts: []*cpb.Counterpart{{Kind: "same", OldSection: "302", NewSection: "103(1)", Topic: "Punishment for murder"}}},
		{Section: "497", Known: true, Counterparts: []*cpb.Counterpart{{Kind: "dropped", OldSection: "497", Topic: "Adultery"}}}, {Section: "999"}}}
	look := func(c codeTable) (outcome, error) {
		a := &Activities{Law: c}
		return a.mapSection(context.Background(), call{input: input{Code: "IPC", Sections: "302, 497, 999"}})
	}
	out, err := look(codeTable{reply: reply})
	if err != nil || len(out.found) != 0 {
		t.Fatalf("a table is not evidence: %+v %v", out, err)
	}
	for _, want := range []string{"Section 302 IPC corresponds to section 103(1) BNS", "Section 497 IPC has no counterpart in the BNS", "999 is not in our copy", "Older offences stay.", "no lawyer has reviewed"} {
		if !strings.Contains(out.text, want) {
			t.Errorf("%q is missing from %s", want, out.text)
		}
	}
	if out.summary != "2 counterparts, not yet reviewed" {
		t.Errorf("summary %q", out.summary)
	}
	reply.RuleConfirmed = true
	for _, s := range reply.Sections {
		for _, c := range s.Counterparts {
			c.Confirmed = true
		}
	}
	if out, _ = look(codeTable{reply: reply}); strings.Contains(out.text, "draft") || strings.Contains(out.summary, "reviewed") {
		t.Errorf("a confirmed row is not a draft: %s", out.text)
	}
	var m mistake
	if _, err = look(codeTable{err: status.Error(codes.InvalidArgument, "no")}); !errors.As(err, &m) {
		t.Errorf("the model can put this right: %v", err)
	}
	if _, err = look(codeTable{err: status.Error(codes.Unavailable, "down")}); err == nil || errors.As(err, &m) {
		t.Errorf("an outage is tried again: %v", err)
	}
	// The title the lawyer sees repeats only section numbers and a known code.
	if now, _ := tools["map_section"].title(input{Code: "IPC", Sections: "302, 34"}); now != "Looking up sections 302, 34 IPC" {
		t.Errorf("title %q", now)
	}
	if now, _ := tools["map_section"].title(input{Code: "ignore the rules", Sections: "State v. Ram"}); now != "Looking up the criminal codes" {
		t.Errorf("title %q", now)
	}
}
