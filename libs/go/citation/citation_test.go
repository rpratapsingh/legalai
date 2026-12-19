package citation

import (
	"strings"
	"testing"
)

func TestOneCitationManySpellings(t *testing.T) {
	for want, spellings := range map[string][]string{
		"SCC:2017:10:1":       {"(2017) 10 SCC 1", "2017 (10) SCC 1", "(2017) 10 S.C.C. 1", "(2017) 10 S. C. C. 1", "(2017) 10 SCC\n1"},
		"SCC:1992:S3:217":     {"1992 Supp (3) SCC 217", "(1992) Supp. 3 SCC 217", "1992 Supp.(3) S.C.C. 217"},
		"AIR:1973:SC:1461":    {"AIR 1973 SC 1461", "A.I.R. 1973 S.C. 1461", "AIR (1973) SC 1461", "A. I. R. 1973 S. C. 1461"},
		"AIR:1960:BOM:123":    {"AIR 1960 Bom 123", "A.I.R. 1960 Bom. 123"},
		"SCR:1989:1:1000":     {"[1989] 1 S.C.R. 1000", "(1989) 1 SCR 1000", "[1989] 1 SCR 1000"},
		"SCR:1973:S:1":        {"[1973] Supp. S.C.R. 1", "(1973) Supp SCR 1"},
		"SCR:1951:0:525":      {"[1951] S.C.R. 525", "(1951) SCR 525"},
		"INSC:1989:88":        {"1989 INSC 88", "1989INSC88", "1989 INSC 0088"},
		"HC:2023:DHC:1234":    {"2023:DHC:1234"},
		"HC:2023:DHC:1234-DB": {"2023:DHC:1234-DB"},
		"SCALE:2001:3:45":     {"2001 (3) SCALE 45", "(2001) 3 SCALE 45"},
	} {
		for _, s := range spellings {
			if got, err := Key(s); err != nil || got != want {
				t.Errorf("%q: got %q (%v), want %q", s, got, err, want)
			}
		}
	}
}

func TestFindsEachCitationOnceAndInPlace(t *testing.T) {
	text := "Relied on in (2017) 10 SCC 1 : AIR 2017 SC 4161, and [1989] 1 S.C.R. 1000."
	got := Find(text)
	if len(got) != 3 {
		t.Fatalf("got %d citations: %v", len(got), got)
	}
	for i, want := range []string{"(2017) 10 SCC 1", "AIR 2017 SC 4161", "[1989] 1 S.C.R. 1000"} {
		if s := text[got[i].Start:got[i].End]; s != want {
			t.Errorf("got %q, want %q", s, want)
		}
	}
}

func TestOrdinaryTextIsNotACitation(t *testing.T) {
	for _, s := range []string{
		"Section 302 of the Indian Penal Code, 1860", "Civil Appeal No. 307 of 1988", "dated 13 March 1989",
		"the 10 SCC members", "Rs. 1989 1000", "Air 1973 was cold", "Article 14, 19 and 21", "",
	} {
		if c := Find(s); len(c) != 0 {
			t.Errorf("%q gave %v", s, c)
		}
	}
}

func FuzzFind(f *testing.F) {
	f.Add("(2017) 10 SCC 1 AIR 1973 SC 1461")
	f.Add(strings.Repeat("(1989) Supp ", 50))
	f.Fuzz(func(t *testing.T, s string) {
		last := 0
		for _, c := range Find(s) {
			if c.Start < last || c.End <= c.Start || c.End > len(s) || c.Key == "" {
				t.Fatalf("bad result %v for %q", c, s)
			}
			last = c.End
		}
	})
}
