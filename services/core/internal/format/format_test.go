package format

import (
	"strings"
	"testing"
)

const notice = `REGISTERED A.D. / SPEED POST
Ref: MA/LN/2026/0417
14 August 2026
To,
Kapoor Textiles Private Limited
Plot No. 18, Peenya Industrial Area, Bengaluru 560058
Email: accounts@kapoortextiles.example
Subject: Legal Notice under Section 138 of the Negotiable Instruments Act, 1881
Dear Sirs,
Under instructions from our client, Mr. Rohan K. Mehta, son of Shri Suresh Mehta, proprietor of Mehta Looms, we serve you with the following notice:
1. Our client supplied 12 power looms to you under the Supply Agreement dated 3rd March 2025 for Rs. 18,40,000/- (Rupees Eighteen Lakh Forty Thousand only).
2. You issued cheque no. 004512 drawn on Bank of Baroda, Peenya Branch, for Rs. 9.2 lakh. The cheque was returned unpaid on 02.07.2026 with the remark "Funds Insufficient".
3. Mehta wrote to you on 9 July 2026. MEHTA LOOMS waited. Unless you pay within 15 days of receipt of this notice, our client will proceed under Section 138 and claim interest at 18% per annum.
WITHOUT PREJUDICE
Yours faithfully,
Asha Rao
Advocate
Mobile: +91 98450 12345`

func TestNamesDatesAndAmountsLeaveTheFormat(t *testing.T) {
	got := Take(strings.Split(notice, "\n"), []Known{{"Mehta Looms", "[[our client]]"}, {"Asha Rao", "[[lawyer]]"}, {"Kapoor Textiles", "[[the other side]]"}})
	t.Log("\n" + got.Text)
	for _, gone := range []string{"Kapoor", "Mehta", "MEHTA", "Rohan", "Suresh", "Asha", "Rao", "Baroda", "Peenya", "Bengaluru", "2025", "2026", "August", "July", "18,40", "Eighteen", "9.2", "18%", "004512", "560058", "98450", "kapoortextiles", "MA/LN"} {
		if strings.Contains(got.Text, gone) {
			t.Errorf("%q is still there", gone)
		}
	}
	for _, stays := range []string{"Subject: Legal Notice under Section 138 of the Negotiable Instruments Act, 1881", "Dear Sirs,", "Under instructions from our client, Mr. [[", "Supply Agreement dated [[date]] for [[amount]] ([[amount in words]] only)", "within 15 days of receipt", "Unless you pay", "WITHOUT PREJUDICE", "Yours faithfully,", "Advocate", "1. Our client supplied 12 power looms", "Funds Insufficient"} {
		if !strings.Contains(got.Text, stays) {
			t.Errorf("%q is gone", stays)
		}
	}
	if got.Names < 8 || got.Dates != 4 || got.Amounts != 4 || got.Numbers != 6 || got.Hindi {
		t.Errorf("counted %+v", got)
	}
}

func TestWhatATakenFormatKeepsAndLoses(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"The Buyer shall pay the Seller within 30 days.", "The Buyer shall pay the Seller within 30 days."},
		{"Mehta relies on the Indian Contract Act, 1872.", "[[name or place 1]] relies on the Indian Contract Act, 1872."},
		{"Section 65B of the Evidence Act and Order VII Rule 11", "Section 65B of the Evidence Act and Order VII Rule 11"},
		{"Code of Civil Procedure, 1908", "Code of Civil Procedure, 1908"},
		{"CS(COMM) 123/2024 before the High Court of Karnataka", "CS(COMM) [[number]] before the High Court of [[name or place 1]]"},
		{"The year 2023-24 and March 2024", "The year [[date]] and [[date]]"},
		{"M/s. SHARMA & SONS PVT. LTD. owes interest at 12.5 per cent", "M/s. [[name 1]]. owes interest at [[amount]]"},
		{"Rose Pinto signed. The rose garden. Pinto left.", "[[name or place 1]] signed. The rose garden. [[name or place 1]] left."},
		{"clause [[7]] of the lease", "clause [7] of the lease"},
		{"\u0936\u094d\u0930\u0940 \u0930\u093e\u092e \u092e\u0947\u0939\u0924\u093e \u0928\u0947 \u20b9 5,000 \u0926\u093f\u090f", "\u0936\u094d\u0930\u0940 [[name 1]] \u0928\u0947 [[amount]] \u0926\u093f\u090f"},
		{"PAN ABCDE1234F, vehicle KA-01-AB-1234", "PAN [[number]], vehicle [[number]]"},
		{"KAVITA DESAI AND MR. RAMESH PATIL", "[[name or place 2]] AND MR. [[name 1]]"},
		{"ROHIT BANSAL SON OF SURESH VERMA", "[[name or place 2]] SON OF [[name 1]]"},
		{"1.Sunil Kulkarni", "1.[[name or place 1]]"},
		{"The balance of 4,50,000 remains unpaid.", "The balance of [[amount]] remains unpaid."},
		{"Rs: 45,000 or Rs. 10,000-15,000", "[[amount]] or [[amount]]-[[amount]]"},
		{"Rs. Five Lakhs only (Five Lakhs Forty Thousand Only)", "[[amount in words]] only ([[amount in words]] Only)"},
		{"breach of the Rules of Sunrise Heights Society", "breach of the Rules of [[name or place 1]]"},
		{"the Act of Mr. Desai and Employee Code 4512", "the Act of Mr. [[name 1]] and Employee Code [[number]]"},
		{"[2024] 5 SCC, [Kapoor Textiles], [[[x", "[[date]] 5 SCC, [[name or place 1]], [x"},
		{"Reliance Industries Limited and Lawrence Fernandes", "[[name 1]] and [[name or place 2]]"},
		{"Mr. Long met Mr. Price at the State Bank of India", "Mr. [[name 1]] met Mr. [[name 2]] at the [[name 3]]"},
		{"National Insurance Company Limited", "[[name 1]]"},
		{"Suit No. 417 of 2023 under Order No. 7", "Suit No. [[number]] of [[date]] under Order No. 7"},
		{"Cheque No. 451, Bengaluru - 560 058", "Cheque No. [[number]], [[name or place 1]] - [[number]]"},
		{"aged 45 years, on March 3 and 12 / 08 / 2024", "aged [[number]] years, on [[date]] and [[date]]"},
		{"Mr. sunil kulkarni, s/o ramesh kumar", "Mr. [[name 1]], s/o [[name 2]]"},
		{"The Bank shall pay. The Buyer may 3 times ask.", "The Bank shall pay. The Buyer may 3 times ask."},
		{"TERMINATION AND INDEMNIFICATION", "TERMINATION AND INDEMNIFICATION"},
	} {
		if got := Take([]string{c.text}, nil).Text; got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.text, got, c.want)
		}
	}
}

func TestTakingAFormatNeverFails(t *testing.T) {
	for _, s := range []string{"", "[[", "]]", "A", "\xff\xfe", "Mr.", "Mr. ", "Act", "& & &", "12/", "\u0936\u094d\u0930\u0940 "} {
		if got := Take([]string{s, s}, []Known{{s, "[[x]]"}, {"(a", "[[y]]"}}); strings.Count(got.Text, "[[") != strings.Count(got.Text, "]]") {
			t.Errorf("%q became %q", s, got.Text)
		}
	}
}

func TestAnAddressDoesNotMakeANameOrdinary(t *testing.T) {
	got := Take(strings.Split("Vikram Desai\nAdvocate\nEmail: vikram.desai@law.example\nDESAI called.\nKAPOOR TEXTILES\nwww.kapoor-textiles.example", "\n"), nil).Text
	for _, gone := range []string{"Vikram", "Desai", "DESAI", "KAPOOR"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is still in\n%s", gone, got)
		}
	}
}
