package outside

import (
	"strings"
	"testing"
	"time"
)

var matter = New(Names{Parties: []string{"Banyan Example Textiles Pvt. Ltd.", "Orvane Example", "Devika Sample"}, Titles: []string{"Loom sale at Jaipur", "Banyan v. Tamwick", "CS(COMM) 412/2025"}})

func TestWhatPointsAtTheMatterIsTakenOut(t *testing.T) {
	for asked, want := range map[string]string{
		"dishonour of cheque notice period":                         "dishonour of cheque notice period",
		"Banyan Example Textiles Pvt Ltd breach of supply contract": "breach of supply contract",
		"BANYAN's textiles supplier breach":                         "textiles supplier breach",
		"banyan-example textiles private limited cheque bounce":     "example textiles private limited cheque bounce", // the rest of the name names nobody
		"suit against Tamwick for delay":                            "suit against for delay",
		"loom sale at Jaipur specific performance":                  "specific performance",
		"unpaid price of Rs. 10,50,000 interest":                    "unpaid price of interest",
		"unpaid ₹10,50,000/- interest":                              "unpaid interest",
		"10.5 lakh rupees unpaid interest":                          "unpaid interest",
		"ten lakh fifty thousand rupees unpaid":                     "unpaid",
		"cheque dated 2 May 2024 dishonoured":                       "cheque dated dishonoured",
		"cheque dated 02/05/2024 dishonoured":                       "cheque dated dishonoured",
		"May 2nd, 2024 cheque dishonoured":                          "cheque dishonoured",
		"cheque no. 445566 dishonoured":                             "cheque no dishonoured",
		"CS(COMM) 412/2025 interim relief":                          "interim relief",
		"रकम १०५०० बकाया":                                           "",
		// Figures after a section, and figures in words.
		"section 138 and 25,00,000 cheque":           "section 138 and cheque",
		"section 138 and 50 lakh penalty":            "section 138 and penalty",
		"sections 138 and 90 lakhs due":              "sections 138 and due",
		"rule 4 and 90 lakhs":                        "rule 4 and",
		"sections 138 and 420 cheques bounced":       "sections 138 and cheques bounced",
		"order 12 rule 5 and 12 May hearing":         "order 12 rule 5 and hearing",
		"section 138 read with 141 company":          "section 138 read with 141 company",
		"section 5,00,000 paid":                      "section paid",
		"chaar lakh rupaye unpaid loan":              "unpaid loan",
		"quarter crore unpaid loan":                  "unpaid loan",
		"incident on the fifth of March injury":      "incident on the injury",
		"phone nine eight seven six five harassment": "phone harassment",
		"CC No XIV of MMXXV cheating":                "CC of cheating",
		"पांच लाख recovery of money":                 "recovery of money",
		// A known name in another dress.
		"Tam\u200bwick breach of contract":                    "breach of contract",
		"Т\u0430mwick breach of contract":                     "breach of contract",
		"Ｔａｍｗｉｃｋ breach of contract":                          "breach of contract",
		"Tám wick breach of contract":                         "breach of contract",
		"Tam-wick breach of contract":                         "breach of contract",
		"Tamwik's breach of contract":                         "breach of contract",
		"DevikaTamwick breach of contract":                    "breach of contract",
		"D. S. breach of contract":                            "breach of contract",
		"N. I. Act dishonour":                                 "N I Act dishonour",
		"write to nina@north.test about rent":                 "write to about rent",
		"section 138 Negotiable Instruments Act, 1881 notice": "section 138 Negotiable Instruments Act, 1881 notice",
		"order 39 rules 1 and 2 injunction":                   "order 39 rules 1 and 2 injunction",
		"notice within 15 days section 138(b)":                "notice within 15 days section 138(b)",
		"sections 420, 406 and 120B cheating":                 "sections 420, 406 and 120B cheating",
		`cheque doctypes:delhi ORR "secret phrase"`:           "cheque doctypes delhi secret phrase",
		"cheque [name] bounce":                                "cheque name bounce",
		"order 4521 of 2024 stay":                             "order of stay",
		"plot 21B River Street lease":                         "plot River Street lease",
	} {
		c := matter.Clean(asked)
		if c.Words != want {
			t.Errorf("%q\n became %q\n   want %q", asked, c.Words, want)
		}
		if again := matter.Clean(c.Words); again.Words != c.Words || len(again.Taken) > 0 {
			t.Errorf("%q changed again to %q, %v", c.Words, again.Words, again.Taken)
		}
	}
}

func TestTheLogSaysWhatWasTakenOut(t *testing.T) {
	c := matter.Clean("Orvane owes Rs 5 lakh since 3 March 2024 for looms")
	if c.Marked != "[name] owes [amount] since [date] for looms" || strings.Join(c.Taken, ",") != "name,amount,date" {
		t.Errorf("marked %q, taken %v", c.Marked, c.Taken)
	}
	c = c.Take(FromFiles, []string{"since for looms", "looms"}).Take(Name, []string{"owes"})
	if c.Words != "since for" || !strings.Contains(c.Marked, "[words from the files]") {
		t.Errorf("then %q, %q", c.Words, c.Marked)
	}
	if matter.Clean("Orvane 445566").Enough() || !matter.Clean("cheque bounce").Enough() {
		t.Error("wrong about what is enough")
	}
}

func TestASearchIsShort(t *testing.T) {
	c := New(Names{}).Clean(strings.Repeat("cheque ", 60))
	if n := len(strings.Fields(c.Words)); n != mostWords {
		t.Errorf("%d words", n)
	}
}

func FuzzCleaningTwiceIsCleaningOnce(f *testing.F) {
	for _, s := range []string{"Banyan 5 lakh", "2 May 2024 v 3", "one a hundred a", "rs 5 rs", "section 1 2 3 days", "[a] 5 [", "a.b@c 1/2/3 ,x,"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 400 {
			return
		}
		once := matter.Clean(s)
		if twice := matter.Clean(once.Words); twice.Words != once.Words {
			t.Errorf("%q became %q, then %q", s, once.Words, twice.Words)
		}
		for _, w := range strings.Fields(strings.ToLower(once.Words)) {
			if w == "banyan" || w == "tamwick" || w == "devika" || strings.Contains(w, "@") {
				t.Errorf("%q kept %q", s, once.Words)
			}
		}
	})
}

func TestALongOddSearchIsQuick(t *testing.T) {
	c := New(Names{Parties: []string{"name number words", "Aaa Bbb"}})
	start := time.Now()
	for _, s := range []string{"name ", "aaa,", "one a ", "5 ", "[", "a@", "banyan-"} {
		c.Clean(strings.Repeat(s, 4000/len(s)))
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestTheFilesOwnWordsAndNamesAreFound(t *testing.T) {
	files := []string{
		"The looms were delivered late by Kavita of Tamarind Road, and the cheque was dishonoured.\nNotice under section 138 of the Negotiable Instruments Act was sent within thirty days.",
		"Payment falls due on delivery. Mr. Pereira refused it. LIMITATION AND INTEREST\nDelivery was late. The supplier shall not be liable for any indirect loss whatsoever.",
	}
	for search, want := range map[string]string{
		"kavita late delivery of looms": "kavita",
		"tamarind road pereira refusal": "tamarind,road,pereira",
		"payment on delivery interest":  "", // only ever begins a sentence or stands in a heading
		"negotiable instruments act":    "",
		"loss of a client":              "",
	} {
		if got := strings.Join(NamesIn(search, files), ","); got != want {
			t.Errorf("%q: %q", search, got)
		}
	}
	hard := []string{"SHANTHAKUMAR, aged 40, states as follows. Write to shanthakumar@example.test today.\nPereira Dsouza s/o Example, deposed.\nPayment was late."}
	for search, want := range map[string]string{
		"shanthakumar evidence cheque": "shanthakumar",
		"shantakumar evidence":         "shantakumar",
		"shanthakumars payment":        "shanthakumars",
		"dsouza payment late":          "dsouza",
		"payment late":                 "",
	} {
		if got := strings.Join(NamesIn(search, hard), ","); got != want {
			t.Errorf("%q: %q", search, got)
		}
	}
	for search, want := range map[string]string{
		"clause saying supplier shall not be liable for any indirect loss": "supplier shall not be liable for any indirect loss",
		"supplier not liable for indirect loss":                            "",
		"section 138 of the Negotiable Instruments Act notice":             "",
		"delivered late": "",
	} {
		if got := strings.Join(Copied(search, files), ","); got != want {
			t.Errorf("%q: %q", search, got)
		}
	}
}
