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
		"good":                          {Paragraph{claim, []string{"S1"}, "had no power to withhold gratuity"}, yes, OK},
		"quote differs in spacing":      {Paragraph{claim, []string{"S1"}, "The employer   had NO power,\nto withhold gratuity"}, yes, OK},
		"hindi quote":                   {Paragraph{"The appeal was allowed.", []string{"S2"}, "अपील स्वीकार की जाती है"}, yes, OK},
		"no text":                       {Paragraph{" ", []string{"S1"}, ""}, never, Empty},
		"no source":                     {Paragraph{claim, nil, ""}, never, NoSource},
		"invented source":               {Paragraph{claim, []string{"S1", "S9"}, ""}, never, UnknownSource},
		"typed a citation":              {Paragraph{claim + " See (2017) 10 SCC 1.", []string{"S1"}, ""}, never, WroteCitation},
		"typed a case name":             {Paragraph{"In Ram Lal v. State of Bihar the court agreed.", []string{"S1"}, ""}, never, WroteCitation},
		"one word changed":              {Paragraph{claim, []string{"S1"}, "had full power to withhold gratuity"}, never, QuoteMissing},
		"quote is in another source":    {Paragraph{claim, []string{"S2"}, "had no power to withhold gratuity"}, never, QuoteMissing},
		"half a word":                   {Paragraph{claim, []string{"S1"}, "ower to withhold gratuity"}, never, QuoteMissing},
		"false quote in the text":       {Paragraph{`The court said "the employer may do as it likes".`, []string{"S1"}, ""}, never, QuoteMissing},
		"not supported":                 {Paragraph{claim, []string{"S1"}, ""}, no, NotSupported},
		"true but about something else": {Paragraph{claim, []string{"S1"}, ""}, offTopic, OffTopic},
		"checker is down":               {Paragraph{claim, []string{"S1"}, ""}, down, CouldNotVerify},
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
