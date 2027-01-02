package relations

import (
	"strings"
	"testing"
)

func TestWhatKindOfPaperATitleNames(t *testing.T) {
	for title, want := range map[string]string{
		"Reply to the legal notice of Example Pumps": "reply",
		"Lease amendment":                       "amendment",
		"Amendment to the lease deed":           "amendment",
		"Receipt for Invoice No. 7":             "receipt",
		"Purchase order of Sample Mills":        "purchase order",
		"Order of the High Court":               "order",
		"Legal notice for ending the agreement": "notice",
		"किराया अनुबंध":                         "agreement",
		"कानूनी नोटिस":                          "notice",
		"Border security photographs":           "",
	} {
		if got := PaperOf(title); got != want {
			t.Errorf("%q is %q, want %q", title, got, want)
		}
	}
}

func TestHowAPaperBelongs(t *testing.T) {
	for _, c := range []struct{ own, quote, want, paper, day, number string }{
		{"reply", "In reply to your legal notice dated 5 March 2024", "replies_to", "notice", "2024-03-05", ""},
		{"letter", "You have given no reply to your legal notice dated 5 March 2024", "mentions", "notice", "2024-03-05", ""},
		{"notice", "A copy of the receipt dated 3 May 2023 is annexed as Annexure B", "attached_to turned", "receipt", "2023-05-03", ""},
		{"report", "This is Annexure A to the agreement dated 9 January 2022", "attached_to", "agreement", "2022-01-09", ""},
		{"amendment", "This amendment changes clause 4 of the lease dated 9 January 2022 and replaces the rent", "changes", "agreement", "2022-01-09", ""},
		{"letter", "the lease dated 9 January 2022 as amended by us", "mentions", "agreement", "2022-01-09", ""},
		{"invoice", "Goods supplied under the supply agreement dated 1 April 2023", "made_under", "agreement", "2023-04-01", ""},
		{"receipt", "Received towards Invoice No. INV/2024/101", "proves", "invoice", "", "INV/2024/101"},
		{"letter", "We also paid Invoice No. INV/2024/101 in full", "mentions", "invoice", "", "INV/2024/101"},
		{"order", "The application dated 2 June 2024 is allowed", "decides", "application", "2024-06-02", ""},
		{"reply", "आपके नोटिस दिनांक 5 मार्च 2024 के जवाब में", "replies_to", "notice", "2024-03-05", ""},
	} {
		n, ok := read(c.quote, "", "", "")
		kind, turned := Relate(c.own, n.paper, c.quote, n.at)
		if turned {
			kind += " turned"
		}
		if !ok || kind != c.want || n.paper != c.paper || n.day != c.day || n.number != c.number {
			t.Errorf("%q in a %s: %s %+v, want %s", c.quote, c.own, kind, n, c.want)
		}
	}
	// With two dates, the model says which one it means; else none is taken.
	both := "First amendment dated 9 January 2023 to the lease dated 9 January 2022"
	if n, _ := read(both, "9 January 2022", "", ""); n.paper != "agreement" || n.day != "2022-01-09" {
		t.Errorf("read %+v", n)
	}
	if n, _ := read(both, "", "", ""); n.day != "" {
		t.Errorf("guessed the day: %+v", n)
	}
	if n, _ := read("your notice dated 5 March", "5 March 2024", "AB/99", ""); n.day != "" || n.number != "" {
		t.Errorf("took what the words do not say: %+v", n)
	}
}

func TestAFilesOwnNumber(t *testing.T) {
	text := "Receipt No. RC/77 dated 3 May 2023\nTowards Invoice No. INV/101\nYour Ref: XY/9\nRef: EP/12"
	for number, want := range map[string]bool{"RC/77": true, "INV/101": false, "XY/9": false, "EP/12": true, "ZZ/1": false} {
		if owns(text, number, "receipt") != want {
			t.Errorf("%s: want %v", number, want)
		}
	}
}

func TestPapersAreSpottedWithoutAModel(t *testing.T) {
	say := func(text string) string {
		var out []string
		for _, s := range spot(text) {
			out = append(out, strings.TrimSpace(strings.Join([]string{s.paper, s.number, s.day}, " ")))
		}
		return strings.Join(out, "; ")
	}
	for text, want := range map[string]string{
		"TAX INVOICE No. INV/101 dated 3 May 2024. Against Purchase Order No. PO/7, 1 May 2024.":               "invoice INV/101 2024-05-03; purchase order PO/7 2024-05-01",
		"We refer to your notice. The goods came on 4 May 2024.":                                               "",
		"Your notice about the goods, the delay and the broken boxes that came to us on 4 May 2024 is denied.": "",
		"आपके नोटिस दिनांक 3 जून 2025 के जवाब में। रसीद क्रमांक KR/18 देखें।":                                  "notice  2025-06-03; receipt KR/18",
		"This changes the First Amendment dated 15 September 2023 to the lease dated 9 January 2022.":          "amendment  2023-09-15; agreement  2022-01-09",
	} {
		if got := say(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	text := "Goods were sent. They went out against Invoice No. INV/101 on Monday. All is well."
	if got := whole(text, "Invoice No. INV/101"); got != "They went out against Invoice No. INV/101 on Monday." {
		t.Errorf("the sentence is %q", got)
	}
}

func TestPeopleSettleWhichOfTwoIsLikelier(t *testing.T) {
	lease := func(id, tenant string) *paper {
		return &paper{id: id, kind: "agreement", day: "2022-01-09", parties: []string{"Farah Example", tenant}}
	}
	letter := &paper{id: "letter", kind: "letter", day: "2025-07-02", parties: []string{"Dev Sample", "Farah Example"}}
	m := &mention{file: "letter", paper: "agreement", day: "2022-01-09", quote: "under our lease deed dated 9 January 2022"}
	files := map[string]*paper{"letter": letter, "a": lease("a", "Nitin Other"), "b": lease("b", "Dev Sample")}
	if exact, near, clear := match(m, files, 5); exact != nil || !clear || near[0].id != "b" {
		t.Errorf("exact %v, clear %v, near %v", exact, clear, near)
	}
	files["c"] = lease("c", "Dev Sample")
	if exact, _, clear := match(m, files, 5); exact != nil || clear {
		t.Error("two that fit alike are not clear")
	}
}

func TestMatching(t *testing.T) {
	us := []string{"M/s Example Pumps Pvt. Ltd.", "Sample Mills"}
	file := func(id, kind, day string, numbers ...string) *paper {
		return &paper{id: id, kind: kind, day: day, numbers: numbers, parties: us}
	}
	reply := file("reply", "reply", "2024-03-12")
	march := mention{file: "reply", paper: "notice", day: "2024-03-05"}
	stranger := file("a", "notice", "2024-03-05")
	stranger.parties = []string{"Other Mills"}
	half := file("a", "notice", "2024-03-05") // the client, under two spellings, and another firm
	half.parties = []string{"Example Pumps", "Example Pumps Private Limited", "Other Mills"}
	halfInvoice := file("a", "invoice", "", "INV/101")
	halfInvoice.parties = half.parties
	strangers := file("a", "invoice", "", "INV/101")
	strangers.parties = []string{"Arjun Valuers", "Kestrel Finance"}
	unsure := file("a", "notice", "2024-03-05")
	unsure.unsure = []string{"dated 5 March 2024"}
	doubted := march
	doubted.unsure = true
	for name, c := range map[string]struct {
		m     mention
		files []*paper
		exact string
		near  string
	}{
		"one fits":                       {march, []*paper{file("a", "notice", "2024-03-05"), file("b", "invoice", "2024-03-05")}, "a", ""},
		"two fit":                        {march, []*paper{file("a", "notice", "2024-03-05"), file("b", "notice", "2024-03-05")}, "", "a b"},
		"a letter of that day":           {march, []*paper{file("a", "notice", "2024-03-05"), file("b", "letter", "2024-03-05")}, "", "a b"},
		"a date alone":                   {march, []*paper{file("b", "invoice", "2024-03-05")}, "", ""},
		"only the client":                {march, []*paper{half}, "", "a"},
		"a number and only the client":   {mention{file: "reply", paper: "invoice", number: "INV/101"}, []*paper{halfInvoice}, "", "a"},
		"your notice, from another firm": {mention{file: "reply", paper: "notice", day: "2024-03-05", quote: "your notice dated 5 March 2024"}, []*paper{half}, "", ""},
		"our invoice, from strangers":    {mention{file: "reply", paper: "invoice", number: "INV/101", quote: "our Invoice No. INV/101"}, []*paper{strangers}, "", ""},
		"nobody in common":               {march, []*paper{stranger}, "", "a"},
		"one digit off":                  {march, []*paper{file("a", "notice", "2024-03-06")}, "", "a"},
		"quite another day":              {march, []*paper{file("a", "notice", "2023-07-19")}, "", ""},
		"a doubtful file":                {march, []*paper{unsure}, "", "a"},
		"doubtful words":                 {doubted, []*paper{file("a", "notice", "2024-03-05")}, "", "a"},
		"its number":                     {mention{file: "reply", paper: "invoice", number: "INV-2024-101"}, []*paper{file("a", "invoice", "", "INV/2024/101"), file("b", "invoice", "", "INV/2024/102")}, "a", ""},
		"a short number":                 {mention{file: "reply", paper: "invoice", number: "12"}, []*paper{file("a", "invoice", "", "12")}, "", "a"},
		"a short one and a day":          {mention{file: "reply", paper: "invoice", number: "12", day: "2024-01-02"}, []*paper{file("a", "invoice", "2024-01-02", "12")}, "a", ""},
		"its number, other day":          {mention{file: "reply", paper: "invoice", number: "INV/101", day: "2024-01-02"}, []*paper{file("a", "invoice", "2023-06-09", "INV/101")}, "", "a"},
		"same day, other number":         {mention{file: "reply", paper: "invoice", number: "INV/101", day: "2024-01-02"}, []*paper{file("a", "invoice", "2024-01-02", "INV/102")}, "", "a"},
		"no day, before it":              {mention{file: "reply", paper: "notice"}, []*paper{file("a", "notice", "2024-03-05"), file("b", "notice", "2024-04-05")}, "", "a"},
	} {
		files := map[string]*paper{"reply": reply}
		for _, f := range c.files {
			files[f.id] = f
		}
		exact, near, _ := match(&c.m, files, 5)
		got, ids := "", []string{}
		if exact != nil {
			got = exact.id
		}
		for _, n := range near {
			ids = append(ids, n.id)
		}
		if got != c.exact || c.exact == "" && strings.Join(ids, " ") != c.near {
			t.Errorf("%s: exact %q near %v, want %q and %q", name, got, ids, c.exact, c.near)
		}
	}
}

func TestOneRelationForTwoFiles(t *testing.T) {
	out := best([]relation{{from: "a", to: "b", kind: Mentions, state: "exact"}, {from: "a", to: "b", kind: RepliesTo, state: "exact"}, {from: "b", to: "a", kind: Changes, state: "unclear"}, {from: "a", to: "c", kind: Mentions, state: "unclear"}})
	if len(out) != 2 || out[0].kind != RepliesTo || out[1].to != "c" {
		t.Errorf("kept %+v", out)
	}
}
