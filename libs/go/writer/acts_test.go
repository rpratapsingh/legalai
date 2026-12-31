package writer

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/verifier"
)

// turns gives one reply after another, and backs every claim.
type turns struct {
	mpb.ModelGatewayServiceClient
	replies []string
	asked   []string
}

func (m *turns) Generate(ctx context.Context, in *mpb.GenerateRequest, _ ...grpc.CallOption) (mpb.ModelGatewayService_GenerateClient, error) {
	if in.Job == "claim_support" {
		return model{}.Generate(ctx, in)
	}
	m.asked = append(m.asked, in.Turns[0].Text)
	return &said{text: m.replies[min(len(m.asked), len(m.replies))-1]}, nil
}

var confession = []Source{
	{Kind: Law, ID: "j1", Title: "Ram Lal v. State of Bihar", Text: "A confession hit by Section 25 cannot be used against the accused."},
	{Kind: Law, ID: "j2", Title: "In re the Evidence Act, 1872", Text: "Section 26 deals with a confession in custody."},
}

func says(text, source string) string {
	return `{"text":"` + text + `","sources":["` + source + `"],"quote":""}`
}

func ask(t *testing.T, m *turns, w Writer, question string) (string, Result) {
	t.Helper()
	w.Models = m
	var shown []string
	r, err := w.Compose(context.Background(), question, confession, func(b Block) error {
		shown = append(shown, b.Text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(shown, "\n"), r
}

const isIt = "Is a confession made to a police officer admissible?"

func TestAWrongActIsWrittenAgainOnce(t *testing.T) {
	wrong, right := answer(says("Section 25 of the Indian Penal Code bars it.", "S1")), answer(says("Section 25 bars it.", "S1"))
	m := &turns{replies: []string{wrong, right}}
	got, r := ask(t, m, Writer{}, isIt)
	if got != "Section 25 bars it." || !r.Retried || len(m.asked) != 2 || !strings.Contains(m.asked[1], "named an Act or a code that its source does not name") {
		t.Errorf("%q %+v %q", got, r, m.asked)
	}
	// Twice wrong is not shown, so nothing says what section 25 of that code became.
	m = &turns{replies: []string{wrong}}
	got, r = ask(t, m, Writer{}, isIt)
	if got != "" || r.Reasons[verifier.WrongAct] != 1 || len(m.asked) != 2 || len(citation.CodeSections(isIt+"\n"+got)) != 0 {
		t.Errorf("%q %+v", got, r)
	}
	// Beside a good paragraph it is only left out.
	m = &turns{replies: []string{answer(says("Section 25 bars it.", "S1") + "," + says("Section 25 IPC bars it.", "S1"))}}
	if got, r = ask(t, m, Writer{}, isIt); got != "Section 25 bars it." || r.Removed != 1 || r.Retried {
		t.Errorf("%q %+v", got, r)
	}
}

func TestATitleOrTheLawyerMayNameTheAct(t *testing.T) {
	const under26, under25 = "Section 26 of the Evidence Act covers custody.", "Section 25 of the Evidence Act bars it."
	if got, r := ask(t, &turns{replies: []string{answer(says(under26, "S2"))}}, Writer{}, isIt); got != under26 {
		t.Errorf("a title: %q %+v", got, r)
	}
	if got, r := ask(t, &turns{replies: []string{answer(says(under25, "S1"))}}, Writer{}, "Does the Evidence Act let it in?"); got != under25 {
		t.Errorf("the question: %q %+v", got, r)
	}
	// Here a model worded the question, and the lawyer named no Act.
	if got, r := ask(t, &turns{replies: []string{answer(says(under25, "S1"))}}, Writer{Asked: isIt}, "Does the Evidence Act let it in?"); got != "" || r.Reasons[verifier.WrongAct] == 0 {
		t.Errorf("a model's question: %q %+v", got, r)
	}
}

func TestAWrongActOutsideAParagraph(t *testing.T) {
	cells := func(act string) string {
		return answer(`{"text":"Provisions","sources":[],"quote":"","table":{"columns":["Section","Law"],"rows":[[{"text":"Section 25","source":"S1","quote":""},{"text":"` + act + `","source":"S1","quote":""}],[{"text":"Section 26","source":"S2","quote":""},{"text":"Evidence Act","source":"S2","quote":""}]],"total":""}}`)
	}
	if got, r := ask(t, &turns{replies: []string{cells("Indian Penal Code")}}, Writer{}, isIt); strings.Contains(got, "Penal") || !strings.Contains(got, "Evidence Act") || r.Reasons[verifier.WrongAct] != 1 {
		t.Errorf("a cell: %q %+v", got, r)
	}
	next := `{"paragraphs":[` + says("Section 25 bars it.", "S1") + `],"ask_next":["Does section 25 of the Indian Penal Code have exceptions?","Does section 26 of the Evidence Act have exceptions?"]}`
	if _, r := ask(t, &turns{replies: []string{next}}, Writer{}, isIt); len(r.AskNext) != 1 || strings.Contains(r.AskNext[0], "Penal") {
		t.Errorf("the next questions: %q", r.AskNext)
	}
	var open []string
	w := Writer{Unsourced: func(text string) error { open = append(open, text); return nil }}
	if got, _ := ask(t, &turns{replies: []string{answer(says("Section 25 of the Indian Penal Code bars it.", "S1"))}}, w, isIt); got != "" || len(open) != 1 {
		t.Errorf("a draft keeps it without a source, for a lawyer to check: %q %q", got, open)
	}
}
