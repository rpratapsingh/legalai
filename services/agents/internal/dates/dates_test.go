package dates

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestFind(t *testing.T) {
	for text, want := range map[string]string{
		"Served on 14 March 2024.":                "2024-03-14",
		"on the 14th day of March, 2024":          "2024-03-14",
		"dated March 14, 2024 and":                "2024-03-14",
		"dt. 14.03.2024":                          "2024-03-14",
		"on 5/4/2023 he paid":                     "2023-04-05", // day first
		"14-Mar-2024":                             "2024-03-14",
		"2024-03-14":                              "2024-03-14",
		"on 3.2.98 the firm":                      "1998-02-03",
		"stopped on 2 February and never":         "2000-02-02?",
		"from 1 January 2020 to 31 December 2021": "2020-01-01 2021-12-31",
		"Entry made on 5June 2023.":               "2023-06-05",
		"paid on 5June2023 by cash":               "2023-06-05",
		"14thMarch 2024":                          "2024-03-14",
		"Section 14 may apply here":               "",
		"the 2 march together":                    "",
		"on 14 may 2024 he left":                  "2024-05-14",
		"before 14 May he must file":              "2000-05-14?",
		"31 February 2024":                        "",
		"45/13/2024":                              "",
		"Section 14 of the March agreement":       "",
		"(2017) 10 SCC 1 and clause 4.2.1":        "",
		"may apply within 30 days":                "",
		"Rs. 4,50,000 on demand":                  "",
		// Hindi numerals and months.
		"नोटिस दिनांक १४ मार्च २०२४ को मिला":   "2024-03-14",
		"दिनांक १४.०३.२०२४ को":                 "2024-03-14",
		"दिनांक 14/03/2024 को":                 "2024-03-14",
		"१ अप्रैल, २०२३ से ३० सितम्बर २०२३ तक": "2023-04-01 2023-09-30",
		"5 फ़रवरी 2024 और 5 फरवरी 2023":        "2024-02-05 2023-02-05", // with and without the dot
		"2 अक्तूबर 2022 तथा 3 अक्टूबर 2022":    "2022-10-02 2022-10-03",
		"मार्च 14, 2024":                       "2024-03-14",
		"15 अगस्त सन् 2021":                    "2021-08-15",
		"२ फरवरी को करघा रुका":                 "2000-02-02?",
		"३१ फरवरी २०२४":                        "",
		"5 जूनागढ़ 2024":                       "", // a place
		"धारा १४ के अनुसार":                    "",
		"14 March २०२४":                        "2024-03-14",
	} {
		var got []string
		for _, f := range Find(text) {
			s := f.Day.Format("2006-01-02")
			if f.NoYear {
				s += "?"
			}
			got = append(got, s)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: got %v, want %q", text, got, want)
		}
	}
}

func TestSentencesAreExact(t *testing.T) {
	text := "The bank was told. Mr. Rao paid Rs. 500 on 14 March 2024 at Jaipur. He left the next day."
	if got := Find(text)[0].Sentence; got != "Mr. Rao paid Rs. 500 on 14 March 2024 at Jaipur." {
		t.Errorf("got %q", got)
	}
	hindi := "सूचना मिली। डॉ. राव ने रु. ५०० दिनांक १४ मार्च २०२४ को दिए। वे चले गए।"
	if got := Find(hindi)[0]; got.Sentence != "डॉ. राव ने रु. ५०० दिनांक १४ मार्च २०२४ को दिए।" || got.Written != "१४ मार्च २०२४" || !got.Hindi() {
		t.Errorf("got %+v", got)
	}
	long := strings.Repeat("words without any end ", 100) + "14 March 2024 " + strings.Repeat("and more words ", 100)
	if got := Find(long)[0].Sentence; !strings.Contains(got, "14 March 2024") || utf8.RuneCountInString(got) > 420 {
		t.Errorf("long text gave %d characters", utf8.RuneCountInString(got))
	}
}

func FuzzFind(f *testing.F) {
	f.Add("on 14 March 2024. अपील 5/4/2023।")
	f.Add("within fifteen (15) days' time of receipt, or 7 to 10 days from 1 May 2024")
	f.Add("सूचना की प्राप्ति से पंद्रह दिन के भीतर, १४ मार्च २०२४ से दो माह के भीतर")
	f.Fuzz(func(t *testing.T, s string) {
		for _, d := range Find(s) {
			if d.Written == "" || utf8.ValidString(s) && !utf8.ValidString(d.Sentence) {
				t.Fatalf("bad result %+v", d)
			}
		}
		for _, l := range FindLimits(s) {
			if l.Written == "" || l.Sentence == "" || utf8.ValidString(s) && (!utf8.ValidString(l.Sentence) || !utf8.ValidString(l.Written)) {
				t.Fatalf("bad result %+v", l)
			}
			if _, ok := l.End(time.Now()); ok == (l.Cannot != "") || l.Start != nil && l.Cannot != "" || l.Cannot != "" && l.WhyNot() == "" {
				t.Fatalf("no clear answer for %+v", l)
			}
		}
	})
}
