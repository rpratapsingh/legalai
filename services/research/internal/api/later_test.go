package api

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/later"
)

// library stands in for the law library.
type library struct {
	cpb.CorpusServiceClient
	reply *cpb.GetTreatmentResponse // nil means it is down
	asked [][]string
}

func (l *library) GetTreatment(_ context.Context, in *cpb.GetTreatmentRequest, _ ...grpc.CallOption) (*cpb.GetTreatmentResponse, error) {
	l.asked = append(l.asked, in.PassageIds)
	if l.reply == nil {
		return nil, errors.New("down")
	}
	return l.reply, nil
}

func marked(l *library) (law, unknown, file *LaterSummary) {
	ps := []Paragraph{{Sources: []Source{{Kind: "law", PassageId: "a"}, {Kind: "law", PassageId: "gone"}, {Kind: "file", PassageId: "f"}}}, {Sources: []Source{{Kind: "law", PassageId: "a"}}}}
	(&server{law: l}).addLater(context.Background(), ps)
	return ps[0].Sources[0].Later, ps[0].Sources[1].Later, ps[0].Sources[2].Later
}

func TestSourcesSayWhatHappenedLater(t *testing.T) {
	l := &library{reply: &cpb.GetTreatmentResponse{JudgmentsChecked: 9, CheckedUntil: "2024-01-01", ByPassage: map[string]*cpb.Treatment{"a": {Negative: []*cpb.LaterEvent{{Kind: "overruled"}, {Kind: "doubted", Confirmed: true}}}}}}
	law, unknown, file := marked(l)
	if !law.Checked || *law.Kind != "overruled" || *law.Confirmed {
		t.Errorf("the worst event must lead, unconfirmed: %+v", law)
	}
	if unknown.Checked || unknown.Kind != nil {
		t.Errorf("a passage the library does not know was not checked: %+v", unknown)
	}
	if file != nil {
		t.Errorf("a case file has no later treatment: %+v", file)
	}
	if len(l.asked) != 1 || len(l.asked[0]) != 2 {
		t.Errorf("one call, each passage once, no case files: %v", l.asked)
	}
}

func TestNoCheckIsNeverACleanResult(t *testing.T) {
	for name, l := range map[string]*library{
		"library down":  {},
		"never checked": {reply: &cpb.GetTreatmentResponse{ByPassage: map[string]*cpb.Treatment{"a": {}}}},
	} {
		if law, _, _ := marked(l); law.Checked {
			t.Errorf("%s: shown as checked", name)
		}
		s := &server{law: l}
		if v := laterTreatment(later.Read(context.Background(), s.law, []string{"a"}), "a"); v.JudgmentsChecked != 0 {
			t.Errorf("%s: the panel claims a check", name)
		}
	}
}
