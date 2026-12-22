package citator

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Invented cases. "Mohan Lal" appears twice, so a name alone must not decide.
func library() (*Register, map[string]*Case) {
	var cases []Case
	add := func(title string, year, bench int, keys ...string) {
		cases = append(cases, Case{uuid.New(), title, time.Date(year, 6, 1, 0, 0, 0, 0, time.UTC), bench, keys})
	}
	add("SHEETAL AGARWAL AND ANOTHER versus STATE OF MADHYA PRADESH", 1984, 2, "SCR:1985:1:719")
	add("ANIL HOODA versus INDIAN ACRYLIC LTD.", 1999, 2, "INSC:1999:400")
	add("ANITA GODBOLE versus M/S. GODFATHER TRAVELS & TOURS PVT. LTD.", 2012, 3, "INSC:2012:200")
	add("PUNE CITY CORPORATION & ANR. versus HARAKCHAND MISRILAL SOLANKE & ORS.", 2014, 3, "INSC:2014:45")
	add("MOHAN LAL versus STATE OF PUNJAB", 2018, 3, "INSC:2018:700")
	add("MOHAN LAL versus STATE OF RAJASTHAN", 2015, 2, "INSC:2015:300")
	add("INDORE AUTHORITY versus MANOHAR LALWANI & ORS.", 2020, 5, "INSC:2020:250")
	add("THE BIG BENCH CASE versus UNION OF INDIA", 1980, 7, "INSC:1980:10")
	add("E. V. CHINNASWAMI versus STATE OF U. P. AND ORS.", 2004, 5, "INSC:2004:600")
	add("M/S. S.B.Q. AND CO. versus M/S. PATIL ENGINEERING LTD. AND ANR.", 2005, 7, "INSC:2005:700")
	add("CITING COURT versus SOMEBODY ELSE", 2022, 2, "INSC:2022:900")
	for i := range 300 { // enough others that common words weigh little
		add(fmt.Sprintf("UNRELATED%d PERSON%d versus STATE OF %s", i, i, []string{"PUNJAB", "BIHAR", "KERALA"}[i%3]), 1990, 2)
	}
	r, by := NewRegister(cases), map[string]*Case{}
	for i := range cases {
		by[strings.ToLower(strings.Fields(cases[i].Title)[0])] = &cases[i]
	}
	by["lal"], by["big"] = &cases[4], &cases[7]
	by["chinnaswami"], by["sbq"] = &cases[8], &cases[9]
	return r, by
}

func TestFindsTheCaseMeant(t *testing.T) {
	r, by := library()
	now := time.Date(2022, 6, 1, 0, 0, 0, 0, time.UTC)
	for text, want := range map[string]*Case{
		"See Sheetal Agarwal v. State of M.P., (1984) 4 SCC 352.":                                by["sheetal"],
		"in Sheetal Agarwai v. State of Madhya Pradesh [1985] 1 SCR 719 it was":                  by["sheetal"], // a scan error
		"as held in Pune City Corpn. v. Harakchand Misrilal Solanke, (2014) 3 SCC 183 by":        by["pune"],
		"the decision in Mohan Lal v. State of Punjab, (2018) 17 SCC 627":                        by["lal"],
		"In Anita Godbole Vs. Godfather Travels and Tours (P) Ltd. reported in (2012) 5 SCC 661": by["anita"],
		"in E.V. Chinnaswami v. State of Uttar Pradesh, (2005) 1 SCC 394":                        by["chinnaswami"],
		"in E. V. Chinnaswami v. State of U.P., (2005) 1 SCC 394":                                by["chinnaswami"],
		"in SBQ & Co. v. Patil Engg. Ltd., (2005) 8 SCC 618":                                     by["sbq"],
		"Mohan Lal v. State of Gujarat, (2001) 3 SCC 10":                                         nil, // another case with a common name
		"Anita Godbole v. Godfather Travels, (1995) 5 SCC 661":                                   nil, // wrong year
		"Sheetal Agarwal v. State of M.P., AIR 1984 Bom 10":                                      nil, // another court
	} {
		m := r.Find(text, now)
		if len(m) != 1 || m[0].Case != want {
			t.Errorf("%q gave %+v", text, m)
		}
	}
}

func TestReadsWhatHappened(t *testing.T) {
	r, by := library()
	self := by["citing"]
	intro := "We refer to Sheetal Agarwal v. State of M.P., (1984) 4 SCC 352, Anil Hooda v. Indian Acrylic Ltd., (2000) 1 SCC 1, Anita Godbole v. Godfather Travels, (2012) 5 SCC 661, Pune City Corpn. v. Harakchand Misrilal Solanke, (2014) 3 SCC 183, Indore Authority v. Manohar Lalwani, (2020) 8 SCC 129 and The Big Bench Case v. Union of India, 1980 INSC 10. "
	type want struct {
		cited, by string
		kind      Kind
	}
	for text, expect := range map[string][]want{
		"The view expressed in Sheetal Agarwal does not correctly lay down the law and, accordingly, is hereby overruled.": {{"sheetal", "citing", Overruled}},
		"The decision in Anil Hooda is overruled with the qualifier stated above.":                                         {{"anil", "citing", PartlyOverruled}},
		"The decisions in Sheetal Agarwal (supra) and Anil Hooda (supra) stand overruled.":                                 {{"sheetal", "citing", Overruled}, {"anil", "citing", Overruled}},
		"Sheetal Agarwal (supra) was overruled by a larger Bench in Anita Godbole (supra).":                                {{"sheetal", "anita", Overruled}},
		"A Constitution Bench in Indore Authority (supra) overruled the decision in Pune City Corpn. (supra).":             {{"pune", "indore", Overruled}},
		"The guidelines in Pune City Corpn. (supra) bind nobody. The said decision has been overruled.":                    {{"pune", "", Overruled}},
		"Anil Hooda (supra) is no longer good law.":                                                                        {{"anil", "citing", Disapproved}},
		"The decision in Anil Hooda (supra) was rendered per incuriam.":                                                    {{"anil", "", PerIncuriam}},
		"This Court doubted the correctness of the decision in Pune City Corpn. (supra).":                                  {{"pune", "", Doubted}},
		"The law in Pune City Corpn. (supra) has been legislatively overruled.":                                            {{"pune", "", Superseded}},
		"The decision in Anil Hooda (supra) is distinguishable on facts.":                                                  {{"anil", "", Distinguished}},
		"This Court followed the decision in Anita Godbole (supra) to reach the same result.":                              {{"anita", "", Followed}},
		"The decision in Anil Hooda (supra) was followed by this Court in Anita Godbole (supra).":                          {{"anil", "", Followed}},
		"Mr. Garg relied on Anil Hooda (supra).":                                                                           nil,
		"That judgment in Anil Hooda (supra) throws doubt on the correctness of an older decision.":                        nil,
		// Learned from mistakes on real judgments.
		"In Anita Godbole (supra) the view taken in the earlier cases was overruled by a majority.":                                                                                       nil,
		"This Court had impliedly overruled that decision in Anita Godbole (supra).":                                                                                                      nil,
		"It was overruled by this Court in Anita Godbole (supra) on another point.":                                                                                                       nil,
		"The case, in so far as it is contrary to the opinion expressed in Anita Godbole (supra), is not correctly decided.":                                                              nil,
		"Before us the overruled decision in Ram Hooda (supra) was relied upon.":                                                                                                          nil,
		"The decisions of the High Courts against that view cannot be considered good law.":                                                                                               nil,
		"It cannot be said that Anil Hooda (supra) can be deemed to have overruled the view of the High Court.":                                                                           nil,
		"In Anil Hooda (supra), which we may mention has since been overruled, the facts were different.":                                                                                 {{"anil", "", Overruled}},
		"The view of this Court in Anil Hooda (supra) was overruled.":                                                                                                                     {{"anil", "", Overruled}},
		"Overruling an earlier decision in Anil Hooda (supra), this Court held otherwise.":                                                                                                {{"anil", "", Overruled}},
		"In view of Indore Authority (supra), which overruled Pune City Corpn. (supra), the claim fails.":                                                                                 {{"pune", "indore", Overruled}},
		"We are not prepared to hold that the decision in Anil Hooda (supra) is overruled.":                                                                                               nil,
		"The decision in Anil Hooda (supra) is neither overruled nor departed from.":                                                                                                      nil,
		"We are unable to agree that the law in Anil Hooda (supra) is no longer a good law.":                                                                                              nil,
		"Nothing has been advanced which could lead us to the conclusion that Anil Hooda (supra) was not correctly decided.":                                                              nil,
		"Reliance was placed on Anil Hooda (supra) where it was held that the older view has been rightly overruled.":                                                                     nil,
		"In the light of Anil Hooda (supra), the law laid down in Krishnaji's case (supra) cannot be considered good law any longer.":                                                     nil,
		"We overruled both decisions of the High Court being contrary to the law laid down in Anil Hooda (supra).":                                                                        nil,
		"Ajit's case (supra) failed to take note of Anil Hooda (supra) and therefore does not represent the correct law.":                                                                 nil,
		"The correctness of an older decision was doubted in Anil Hooda (supra).":                                                                                                         nil,
		"In the third case namely Anil Hooda v. Indian Acrylic Ltd.(1) the view taken in the earlier cases was overruled by a majority.":                                                  nil,
		"Anil Hooda (supra) was wrongly decided by the High Court and that decision is hereby overruled.":                                                                                 nil,
		"The principle of.per incuriam was explained in Anil Hooda (supra) at length.":                                                                                                    nil,
		"In the result we overrule the statement of the law laid down in Sheetal Agarwal (supra) and in Anil Hooda (supra).":                                                              {{"sheetal", "citing", Overruled}, {"anil", "citing", Overruled}},
		"The decision rendered in Anil Hooda (supra) was held not to be good law.":                                                                                                        {{"anil", "", Disapproved}},
		"The correctness of the view in Anil Hooda (supra) was doubted by another Bench.":                                                                                                 {{"anil", "", Doubted}},
		"In our view, the observations in Sheetal Agarwal's case do not lay down the correct law and the said decision is overruled.":                                                     {{"sheetal", "citing", Overruled}},
		"The larger Bench overruled the decision in Sardari v. Union of India(4) Mr. Gupta, however, relied upon the decision in Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400.":       nil,
		"It was observed: \"in Anil Hooda (supra) the decision in Metal Corporation was overruled.\"":                                                                                     nil,
		"Anil Hooda (supra) was referred to, but the Supreme Court did not state that it was not correctly decided.":                                                                      nil,
		"Ajit's case failed to take note of the decisions in Ram v. Shyam, (1966) 3 SCR 437 and Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400 and does not represent the correct law.": nil,
		"The decision of a Division Bench of this Court in Anil Hooda (supra), wherein Section 309 has been held to be unconstitutional, is not correct.":                                 {{"anil", "citing", Disapproved}},
		"It is not correct to say that Anil Hooda (supra) settles the point.":                                                                                                             nil,
		"The decision in Anil Hooda (supra) stands over-ruled.":                                                                                                                           {{"anil", "citing", Overruled}},
		"The Court overruled its previous decision in A.K. Gopal111 and held in its landmark judgment in Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400 that the law is fair.":          nil,
		"Anil Hooda (supra) and the majority in Pune City Corpn. (supra), to the extent that they indicate to the contrary, stand overruled.":                                             {{"anil", "citing", PartlyOverruled}, {"pune", "citing", PartlyOverruled}},
		"Overruling Sheetal Agarwal and Anil Hooda, in Anita Godbole v. Godfather Travels (2012) 5 SCC 661, a larger Bench held the opposite.":                                            {{"sheetal", "", Overruled}, {"anil", "", Overruled}},
		"That cannot have the effect of overruling the decision in Anil Hooda (supra).":                                                                                                   nil,
		"In over-ruling an earlier decision, this Court affirmed the view taken in Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400.":                                                     {{"anil", "", Followed}},
		"Both these decisions were considered by a Three-Judge Bench in Anita Godbole's case (supra) and were over-ruled.":                                                                nil,
		"A delay of 16 hours would cast a serious doubt of its correctness, has relied upon the decision in Anil Hooda (supra).":                                                          nil,
		"The legislature cannot by a bare declaration directly overrule or set aside any decision (See also Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400).":                           nil,
		"No observation is found in the entire decision to have doubted the correctness of the dictum in Anil Hooda (supra).":                                                             nil,
		"In over-ruling the decision in Mahesh, this Court has affinned the view taken in Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400.":                                              nil,
		"There is nothing said in Anil Hooda (supra) or elsewhere from which it may be possible to hold that Sheetal Agarwal (supra) is no longer a good law.":                            nil,
		"The decision in Anita Godbole case was rendered by a larger Bench and by majority Golak case395 was overruled.":                                                                  nil,
		"There is nothing in Anil Hooda (supra) which can be said to be per incuriam.":                                                                                                    nil,
		"The doctrine of prospective overruling began with Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400.":                                                                             nil,
		"Assuming that Anil Hooda (supra) is overruled, the result is the same.":                                                                                                          nil,
		"In Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400 by which the older decision was partly overruled, it was so held.":                                                           nil,
		"In a recent judgment of this Court in Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400 Air Bharat case (supra) is specifically overruled.":                                       nil,
		"While addressing the problem of per incuriam, the Bench in Anil Hooda (supra) said much.":                                                                                        nil,
		"It is not that the decision in Anil Hooda (supra) does not hold the field, having been overruled.":                                                                               nil,
		// None of these is a court saying that a case is bad law.
		"Learned counsel submitted that Anil Hooda (supra) has been overruled.":                            nil,
		"The preliminary objection based on Anil Hooda (supra), that objection being weak, was overruled.": nil,
		"The question is whether Anil Hooda (supra) has been overruled.":                                   nil,
		"Anil Hooda (supra) has not been overruled.":                                                       nil,
		"The view of the Karnataka High Court in A.K. Hooda's case does not lay down the correct law.":     nil, // a High Court case
		"A smaller bench cannot overrule Anil Hooda (supra).":                                              nil,
		"Anil Hooda (supra) cannot be said to be per incuriam.":                                            nil,
		"There is no reason to doubt the correctness of Anil Hooda (supra).":                               nil,
		"This is a personal claim as distinguished from the one in Anil Hooda (supra).":                    nil,
	} {
		got := []Finding{}
		for _, f := range r.Read(self, []string{intro, text}) {
			if f.Passage == 1 {
				got = append(got, f)
			}
		}
		if len(got) != len(expect) {
			t.Errorf("%q\n  gave %d findings, want %d: %+v", text, len(got), len(expect), got)
			continue
		}
		for _, w := range expect {
			found := false
			for _, f := range got {
				found = found || f.Cited == by[w.cited] && f.Kind == w.kind && (w.by == "" && f.By == nil || w.by != "" && f.By == by[w.by])
			}
			if !found {
				t.Errorf("%q\n  has no %+v, got %+v", text, w, got)
			}
		}
	}
}

func TestSmallerBenchIsMarked(t *testing.T) {
	r, by := library()
	f := r.Read(by["citing"], []string{"The Big Bench Case v. Union of India, 1980 INSC 10, is hereby overruled."})
	if len(f) != 1 || !f[0].SmallerBench {
		t.Fatalf("two judges cannot overrule seven: %+v", f)
	}
}

func TestOneJudgmentNeverTreatsItself(t *testing.T) {
	r, by := library()
	if f := r.Read(by["anil"], []string{"Anil Hooda v. Indian Acrylic Ltd., 1999 INSC 400 is overruled."}); len(f) != 0 {
		t.Fatalf("%+v", f)
	}
}

func TestAFootnoteNumberEndsAName(t *testing.T) {
	r, by := library()
	m := r.Find("the decisions in Sheetal Agarwal v. State of Madhya Pradesh 3 and Anil Hooda v. Indian Acrylic Ltd.4 The Judge observed", time.Date(2022, 6, 1, 0, 0, 0, 0, time.UTC))
	if len(m) != 2 || m[0].Case != by["sheetal"] || m[1].Case != by["anil"] {
		t.Fatalf("%+v", m)
	}
}

func TestANeighbouringFootnoteIsNotTheCitation(t *testing.T) {
	r, by := library()
	now := time.Date(2022, 6, 1, 0, 0, 0, 0, time.UTC)
	m := r.Find("this Court overruled its earlier judgment in General Manager v. Rangan18 and held that reservation cannot continue 15 1999 INSC 400", now)
	if len(m) == 0 || m[0].Case != nil || m[0].Key != "" {
		t.Fatalf("the citation of another case was attached: %+v", m)
	}
	m = r.Find("Sheetal Agarwal v. State of M.P., reported in (1984) 4 SCC 352", now)
	if len(m) != 1 || m[0].Case != by["sheetal"] || m[0].Key != "SCC:1984:4:352" {
		t.Fatalf("%+v", m)
	}
}

func TestATitleDoesNotEndASentence(t *testing.T) {
	text := "The Bench doubted the view taken in Pt. Rishi v. Smt. Salma and Lt. Col. Rao v. Union of India. It was referred."
	if got := sentences(text); len(got) != 2 {
		t.Fatalf("%d sentences", len(got))
	}
}
