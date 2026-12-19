package dates

import (
	"strings"
	"testing"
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
	long := strings.Repeat("words without any end ", 100) + "14 March 2024 " + strings.Repeat("and more words ", 100)
	if got := Find(long)[0].Sentence; !strings.Contains(got, "14 March 2024") || utf8.RuneCountInString(got) > 420 {
		t.Errorf("long text gave %d characters", utf8.RuneCountInString(got))
	}
}

func FuzzFind(f *testing.F) {
	f.Add("on 14 March 2024. अपील 5/4/2023।")
	f.Fuzz(func(t *testing.T, s string) {
		for _, d := range Find(s) {
			if d.Written == "" || utf8.ValidString(s) && !utf8.ValidString(d.Sentence) {
				t.Fatalf("bad result %+v", d)
			}
		}
	})
}
