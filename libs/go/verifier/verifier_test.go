package verifier

import (
	"context"
	"errors"
	"testing"
)

var given = map[string]string{
	"S1": "The employer with-held gratuity for three years. We hold that the employer had no power to withhold gratuity without an order.",
	"S2": "अपील स्वीकार की जाती है और आदेश रद्द किया जाता है।",
}

func TestCheck(t *testing.T) {
	says := func(v Verdict, err error) Support {
		return func(context.Context, string, map[string]string) (Verdict, error) { return v, err }
	}
	yes, no, offTopic := says(Verdict{true, true}, nil), says(Verdict{false, true}, nil), says(Verdict{true, false}, nil)
	down := says(Verdict{}, errors.New("down"))
	never := func(context.Context, string, map[string]string) (Verdict, error) {
		t.Error("paid for a model call after an exact check had failed")
		return Verdict{true, true}, nil
	}
	const claim = "An employer cannot withhold gratuity without an order."
	for name, c := range map[string]struct {
		p    Paragraph
		s    Support
		want Reason
	}{
		"good":                          {Paragraph{claim, []string{"S1"}, "had no power to withhold gratuity", nil}, yes, OK},
		"quote differs in spacing":      {Paragraph{claim, []string{"S1"}, "The employer   had NO power,\nto withhold gratuity", nil}, yes, OK},
		"hindi quote":                   {Paragraph{"The appeal was allowed.", []string{"S2"}, "अपील स्वीकार की जाती है", nil}, yes, OK},
		"no text":                       {Paragraph{" ", []string{"S1"}, "", nil}, never, Empty},
		"no source":                     {Paragraph{claim, nil, "", nil}, never, NoSource},
		"invented source":               {Paragraph{claim, []string{"S1", "S9"}, "", nil}, never, UnknownSource},
		"typed a citation":              {Paragraph{claim + " See (2017) 10 SCC 1.", []string{"S1"}, "", nil}, never, WroteCitation},
		"typed a case name":             {Paragraph{"In Ram Lal v. State of Bihar the court agreed.", []string{"S1"}, "", nil}, never, WroteCitation},
		"one word changed":              {Paragraph{claim, []string{"S1"}, "had full power to withhold gratuity", nil}, never, QuoteMissing},
		"quote is in another source":    {Paragraph{claim, []string{"S2"}, "had no power to withhold gratuity", nil}, never, QuoteMissing},
		"half a word":                   {Paragraph{claim, []string{"S1"}, "ower to withhold gratuity", nil}, never, QuoteMissing},
		"false quote in the text":       {Paragraph{`The court said "the employer may do as it likes".`, []string{"S1"}, "", nil}, never, QuoteMissing},
		"not supported":                 {Paragraph{claim, []string{"S1"}, "", nil}, no, NotSupported},
		"true but about something else": {Paragraph{claim, []string{"S1"}, "", nil}, offTopic, OffTopic},
		"checker is down":               {Paragraph{claim, []string{"S1"}, "", nil}, down, CouldNotVerify},
	} {
		if got, err := Check(context.Background(), c.p, given, c.s); err != nil || got != c.want {
			t.Errorf("%s: got %q (%v), want %q", name, got, err, c.want)
		}
	}
}

func TestParseVerdict(t *testing.T) {
	for reply, want := range map[string]Verdict{
		`{"verdict":"supported","answers_question":true}`: {true, true}, `{"verdict":"supported","answers_question":false}`: {true, false},
		`{"verdict":"partly","answers_question":true}`: {false, true}, `{"verdict":"not_supported","answers_question":true}`: {false, true},
	} {
		if ok, err := ParseVerdict(reply); err != nil || ok != want {
			t.Errorf("%s: %v %v", reply, ok, err)
		}
	}
	for _, reply := range []string{"", "supported", `{}`, `{"verdict":"supported"}`, `{"verdict":"SUPPORTED!","answers_question":true}`} {
		if ok, err := ParseVerdict(reply); err == nil || ok != (Verdict{}) {
			t.Errorf("%q was accepted", reply)
		}
	}
}

func TestSilenceIsNotAPoint(t *testing.T) {
	given := map[string]string{"S1": "Either side may end this agreement on sixty days written notice."}
	yes := func(context.Context, string, map[string]string) (Verdict, error) { return Verdict{true, true}, nil }
	for text, want := range map[string]Reason{
		"The sources do not provide information about the managing director.": OnlyAbsence,
		"The provided documents don't say who signed.":                        OnlyAbsence,
		"None of the passages mentions it; the source is silent on interest.": OnlyAbsence,
		"There is no mention of a policy number in the sources.":              OnlyAbsence,
		"The agreement does not need a reason to be given.":                   OK,
		"The court held that silence is not consent.":                         OK,
		"Either side may end it on sixty days notice.":                        OK,
	} {
		if got, err := Check(context.Background(), Paragraph{Text: text, Sources: []string{"S1"}}, given, yes); err != nil || got != want {
			t.Errorf("%q: %q, %v", text, got, err)
		}
	}
}

// A judgment said only "Section 25", and a model wrote "of the Indian Penal Code".
// It is the Evidence Act.
func TestAnActNeedsASource(t *testing.T) {
	given := map[string]string{
		"S1": "A confession hit by Section 25 cannot be used against the accused.",
		"S2": "Section 25 of the Evidence Act bars a confession made to a police officer. He was tried under the IPC.",
		"S3": "The charge was under section 302 IPC.",
		"S4": "धारा 25 के अधीन पुलिस अधिकारी के समक्ष की गई संस्वीकृति साबित नहीं की जा सकती।",
	}
	yes := func(context.Context, string, map[string]string) (Verdict, error) { return Verdict{true, true}, nil }
	never := func(context.Context, string, map[string]string) (Verdict, error) {
		t.Error("paid for a model call after an exact check had failed")
		return Verdict{true, true}, nil
	}
	const bars = " bars a confession made to a police officer."
	for name, c := range map[string]struct {
		text    string
		sources []string
		named   []string
		want    Reason
	}{
		"wrong Act":                         {"Section 25 of the Indian Penal Code" + bars, []string{"S1"}, nil, WrongAct},
		"wrong Act, short":                  {"S. 25 IPC" + bars, []string{"S1"}, nil, WrongAct},
		"wrong Act, away from the section":  {"Under the Indian Penal Code, a confession to the police is barred (section 25).", []string{"S1"}, nil, WrongAct},
		"right Act, but the source is bare": {"Section 25 of the Evidence Act" + bars, []string{"S1"}, nil, WrongAct},
		"right Act":                         {"Section 25 of the Indian Evidence Act, 1872" + bars, []string{"S2"}, nil, OK},
		"another code has the section":      {"Section 25 of the IPC" + bars, []string{"S2"}, nil, WrongAct},
		"no Act":                            {"Section 25" + bars, []string{"S1"}, nil, OK},
		"an Act without a section":          {"The Indian Penal Code does not deal with it.", []string{"S1"}, nil, OK},
		"named by another source used":      {"Section 25 of the Evidence Act" + bars, []string{"S1", "S2"}, nil, OK},
		"named by a source not used":        {"Section 302 of the Indian Penal Code punishes murder.", []string{"S1"}, nil, WrongAct},
		"named by the question":             {"Section 25 of the Evidence Act" + bars, []string{"S1"}, []string{"Is a confession under the Evidence Act admissible?"}, OK},
		"named by a file's name":            {"Section 25 of the Evidence Act" + bars, []string{"S1"}, []string{"", "note_on_Evidence_Act.pdf"}, OK},
		"the question names another":        {"Section 25 of the IPC" + bars, []string{"S1"}, []string{"Is a confession under the Evidence Act admissible?"}, WrongAct},
		"two Acts, both named":              {"Section 25 of the Evidence Act bars it on a charge under section 302 of the Indian Penal Code.", []string{"S2", "S3"}, nil, OK},
		"two Acts, one named":               {"Section 25 of the Evidence Act bars it on a charge under section 302 of the Indian Penal Code.", []string{"S3"}, nil, WrongAct},
		"a source in another script":        {"Section 25 of the Evidence Act" + bars, []string{"S4"}, nil, OK},
	} {
		support := yes
		if c.want != OK {
			support = never
		}
		if got, err := Check(context.Background(), Paragraph{Text: c.text, Sources: c.sources, Named: c.named}, given, support); err != nil || got != c.want {
			t.Errorf("%s: got %q (%v), want %q", name, got, err, c.want)
		}
	}
}
