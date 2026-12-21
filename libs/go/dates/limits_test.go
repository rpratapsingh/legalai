package dates

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// show writes a limit as: words | length | start > end.
func show(l Limit) string {
	s := l.Written + " | "
	if l.Cannot != "" {
		return s + l.Cannot
	}
	if l.Before {
		s += "-"
	}
	s += fmt.Sprintf("%d %s", l.Count, l.Unit)
	if l.Start != nil {
		end, _ := l.End(*l.Start)
		s += " | " + l.Start.Format(time.DateOnly) + " > " + end.Format(time.DateOnly)
	}
	return s
}

func TestFindLimits(t *testing.T) {
	for _, group := range []struct {
		name  string
		cases [][2]string // the text, and every limit in it joined by " ; "
	}{
		{"the words are kept when the start is not certain", [][2]string{
			{"Pay within fifteen days of receipt of this notice, failing which we file suit.", "within fifteen days of receipt of this notice | 15 day"},
			{"Reply 30 days from the date of this notice.", "30 days from the date of this notice | 30 day"},
			{"It must be filed not later than two months after the award.", "not later than two months after the award | 2 month"},
			{"He may apply within 30 days.", "within 30 days | 30 day"},
			{"no later than three weeks after service", "no later than three weeks after service | 3 week"},
			{"within a fortnight of the order", "within a fortnight of the order | 2 week"},
			{"within a period of one hundred and twenty days from possession", "within a period of one hundred and twenty days from possession | 120 day"},
			{"within a month thereafter", "within a month thereafter | 1 month"},
			{"within 15 (fifteen) days of receipt", "within 15 (fifteen) days of receipt | 15 day"},
			{"within twenty-one days from service", "within twenty-one days from service | 21 day"},
			{"within 30days of receipt", "within 30days of receipt | 30 day"}, // OCR drops spaces
			{"on the expiry of 15 days from the date of receipt", "on the expiry of 15 days from the date of receipt | 15 day"},
			{"within three years from the date of the breach", "within three years from the date of the breach | 3 year"},
			{"We will sue in fifteen days' time", ""},
			{"within fifteen days’ time", "within fifteen days’ time | 15 day"},
			{"within three months from the date on which the lease ended", "within three months from the date on which the lease ended | 3 month"},
			{"Reply within 7 days. Vacate within two months.", "within 7 days | 7 day ; within two months | 2 month"},
		}},
		{"the same words give the starting date", [][2]string{
			{"within 30 days from 14 March 2024", "within 30 days from 14 March 2024 | 30 day | 2024-03-14 > 2024-04-13"},
			{"30 days from 14.03.2024 the offer lapses", "30 days from 14.03.2024 | 30 day | 2024-03-14 > 2024-04-13"},
			{"within two months of the order dated 31 December 2023", "within two months of the order dated 31 December 2023 | 2 month | 2023-12-31 > 2024-02-29"},
			{"within 15 days of receipt of this notice on 14 March 2024", "within 15 days of receipt of this notice on 14 March 2024 | 15 day | 2024-03-14 > 2024-03-29"},
			{"The cheque was returned on 3 March 2024 and he must pay within 15 days from that date.", "within 15 days from that date | 15 day | 2024-03-03 > 2024-03-18"},
			{"This Agreement is made on 1 April 2024. The balance is due within six months from the date of this agreement.", "within six months from the date of this agreement | 6 month | 2024-04-01 > 2024-10-01"},
			{"not later than 7 days before the hearing on 10 March 2024", "not later than 7 days before the hearing on 10 March 2024 | -7 day | 2024-03-10 > 2024-03-03"},
			{"at least fourteen days before 1 May 2024", "at least fourteen days before 1 May 2024 | -14 day | 2024-05-01 > 2024-04-17"},
		}},
		{"a date nearby is not taken for the start when there is any doubt", [][2]string{
			{"within 15 days of receipt of the notice dated 14 March 2024", "within 15 days of receipt of the notice dated 14 March 2024 | 15 day"},
			{"The order is dated 3 March 2024. Appeal within 30 days of service.", "within 30 days of service | 30 day"},
			{"within 30 days from 14 March 2024 or the date of receipt, whichever is later", "within 30 days from 14 March 2024 | 30 day"},
			{"within 30 days from 14 March 2024 or from service", "within 30 days from 14 March 2024 | 30 day"},
			{"within 30 days from 14 March", "within 30 days from 14 March | 30 day"}, // no year
			{"Drawn on 1 March 2024, returned on 9 March 2024, so pay within 15 days from that date.", "within 15 days from that date | 15 day"},
			{"The order dated 3 March 2024 was served and he paid within 15 days thereafter.", "within 15 days thereafter | 15 day"},
			{"This agreement dated 1 April 2024 replaced this agreement dated 1 May 2023. Pay within 30 days of this agreement.", "within 30 days of this agreement | 30 day"},
			{"Your notice dated 3 March 2024 is denied. Pay within 30 days of this notice.", "within 30 days of this notice | 30 day"},
			{"within 30 days from 1 April 2024, extended by consent", "within 30 days from 1 April 2024 | 30 day"},
		}},
		{"lengths we must not count", [][2]string{
			{"within 48 hours of arrest", "within 48 hours of arrest | hours"},
			{"within ten working days of 14 March 2024", "within ten working days of 14 March 2024 | working_days"},
			{"not less than 21 clear days before the meeting", "not less than 21 clear days before the meeting | clear_days"},
			{"within fifteen (30) days of 14 March 2024", "within fifteen (30) days of 14 March 2024 | length"},
			{"within 7 to 10 days of 14 March 2024", "within 7 to 10 days of 14 March 2024 | length"},
			{"one year and six months from 14 March 2024", "one year and six months from 14 March 2024 | length"},
			{"within one and a half months of 14 March 2024", "within one and a half months of 14 March 2024 | length"},
			{"within 30 days commencing from 14 March 2024", "within 30 days commencing from 14 March 2024 | first_day"},
			{"within 30 days from and including 14 March 2024", "within 30 days from and including 14 March 2024 | first_day"},
			{"within 30 days before the expiry of the lease", "within 30 days before the expiry of the lease | window"},
		}},
		{"words that are not limits", [][2]string{
			{"Section 15 of the Act", ""},
			{"He is owed fifteen days' wages.", ""},
			{"fifteen days’ wages from the employer", ""},
			{"after ten years of service", ""},
			{"30 days of imprisonment", ""},
			{"He is 30 years of age", ""},
			{"a child within 5 years of age", ""},
			{"within the last 30 days he fell ill", ""},
			{"He left 10 days ago", ""},
			{"Order 7 Rule 11 and Article 226", ""},
			{"within reasonable time", ""},
			{"He met him at least 7 days a week", ""},
		}},
		{"Hindi", [][2]string{
			{"पंद्रह दिन के भीतर भुगतान करें।", "पंद्रह दिन के भीतर | 15 day"},
			{"पन्द्रह दिनों के अंदर", "पन्द्रह दिनों के अंदर | 15 day"},
			{"पाँच दिन के भीतर", "पाँच दिन के भीतर | 5 day"}, // written with the other nasal sign
			{"१५ दिवस के भीतर", "१५ दिवस के भीतर | 15 day"},
			{"30 (तीस) दिन के भीतर", "30 (तीस) दिन के भीतर | 30 day"},
			{"एक सौ अस्सी दिन के भीतर", "एक सौ अस्सी दिन के भीतर | 180 day"},
			{"इस सूचना की प्राप्ति से पंद्रह दिन के भीतर राशि दें", "इस सूचना की प्राप्ति से पंद्रह दिन के भीतर | 15 day"},
			{"आदेश के दो माह की अवधि में अपील करें", "आदेश के दो माह की अवधि में | 2 month"},
			{"तीन सप्ताह के भीतर तथा एक वर्ष के भीतर", "तीन सप्ताह के भीतर | 3 week ; एक वर्ष के भीतर | 1 year"},
			{"दो साल के अन्दर", "दो साल के अन्दर | 2 year"},
			{"दिनांक १४ मार्च २०२४ से ३० दिन के भीतर", "१४ मार्च २०२४ से ३० दिन के भीतर | 30 day | 2024-03-14 > 2024-04-13"},
			{"दिनांक 14/03/24 से 30 दिन के भीतर", "14/03/24 से 30 दिन के भीतर | 30 day | 2024-03-14 > 2024-04-13"},
			{"चेक ३ मार्च २०२४ को लौटा और उक्त तिथि से पंद्रह दिन के भीतर भुगतान करें", "३ मार्च २०२४ को लौटा और उक्त तिथि से पंद्रह दिन के भीतर | 15 day | 2024-03-03 > 2024-03-18"},
			{"सूचना दिनांक 14 मार्च 2024 की प्राप्ति से 15 दिन के भीतर", "दिनांक 14 मार्च 2024 की प्राप्ति से 15 दिन के भीतर | 15 day"},
			{"14 मार्च 2024 से 30 दिन के भीतर या प्राप्ति से, जो भी बाद में हो", "14 मार्च 2024 से 30 दिन के भीतर | 30 day"},
			{"सुनवाई से 7 दिन पहले जवाब दें", "सुनवाई से 7 दिन पहले | -7 day"},
			{"सैंतीस दिन के भीतर या अड़तालीस दिन के भीतर", "सैंतीस दिन के भीतर | 37 day ; अड़तालीस दिन के भीतर | 48 day"},
			{"साढ़े तीन महीने के भीतर", "तीन महीने के भीतर | length"},
			{"डेढ़ माह के भीतर", "डेढ़ माह के भीतर | length"},
			{"7 से 10 दिन के भीतर", "7 से 10 दिन के भीतर | length"},
			{"एक वर्ष छह माह के भीतर", "छह माह के भीतर | length"},
			{"24 घंटे के भीतर", "24 घंटे के भीतर | hours"},
			{"दस कार्य दिवस के भीतर", "दस कार्य दिवस के भीतर | working_days"},
			{"आज से 10 दिन पहले वह आया", ""},
			{"पंद्रह दिन की मजदूरी बकाया है", ""},
			{"अधिनियम की धारा 15", ""},
		}},
	} {
		t.Run(group.name, func(t *testing.T) {
			for _, c := range group.cases {
				var got []string
				for _, l := range FindLimits(c[0]) {
					got = append(got, show(l))
					if !strings.Contains(strings.Join(strings.Fields(c[0]), " "), l.Written) {
						t.Errorf("%q: the words %q are not in the file", c[0], l.Written)
					}
				}
				if s := strings.Join(got, " ; "); s != c[1] {
					t.Errorf("%q:\n got %q\nwant %q", c[0], s, c[1])
				}
			}
		})
	}
}

func TestEnd(t *testing.T) {
	for _, c := range []struct {
		start  string
		length Length
		want   string
	}{
		{"2024-03-14", Length{Count: 15, Unit: "day"}, "2024-03-29"}, // the first day is left out
		{"2024-02-28", Length{Count: 1, Unit: "day"}, "2024-02-29"},
		{"2023-02-28", Length{Count: 1, Unit: "day"}, "2023-03-01"},
		{"2023-12-20", Length{Count: 2, Unit: "week"}, "2024-01-03"},
		{"2024-01-31", Length{Count: 1, Unit: "month"}, "2024-02-29"},
		{"2023-01-31", Length{Count: 1, Unit: "month"}, "2023-02-28"},
		{"1900-01-31", Length{Count: 1, Unit: "month"}, "1900-02-28"}, // not a leap year
		{"2000-01-31", Length{Count: 1, Unit: "month"}, "2000-02-29"},
		{"2024-01-31", Length{Count: 3, Unit: "month"}, "2024-04-30"},
		{"2024-02-29", Length{Count: 1, Unit: "month"}, "2024-03-29"}, // the same day, not the month's end
		{"2023-11-30", Length{Count: 3, Unit: "month"}, "2024-02-29"},
		{"2024-02-29", Length{Count: 1, Unit: "year"}, "2025-02-28"},
		{"2024-02-29", Length{Count: 4, Unit: "year"}, "2028-02-29"},
		{"2024-03-31", Length{Count: 1, Unit: "month", Before: true}, "2024-02-29"},
		{"2024-03-01", Length{Count: 1, Unit: "day", Before: true}, "2024-02-29"},
		{"2024-03-14", Length{Count: 48, Unit: "hour", Cannot: "hours"}, ""},
		{"2024-03-14", Length{Count: 10, Unit: "day", Cannot: "working_days"}, ""},
		{"2024-03-14", Length{Count: 0, Unit: "day"}, ""},
	} {
		start, _ := time.Parse(time.DateOnly, c.start)
		got := ""
		if end, ok := c.length.End(start); ok {
			got = end.Format(time.DateOnly)
		}
		if got != c.want {
			t.Errorf("%+v from %s ends %q, want %q", c.length, c.start, got, c.want)
		}
	}
}

func TestCountedSaysHow(t *testing.T) {
	start := time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC)
	for want, l := range map[string]Length{
		"15 calendar days after 31 January 2024. That first day is not counted. Holidays and court rules are not considered.":                                                          {Count: 15, Unit: "day"},
		"1 calendar month after 31 January 2024. That first day is not counted. The last month has no such day, so its last day is used. Holidays and court rules are not considered.": {Count: 1, Unit: "month"},
		"7 calendar days before 31 January 2024. That first day is not counted. Holidays and court rules are not considered.":                                                          {Count: 7, Unit: "day", Before: true},
	} {
		if got := l.Counted(start); got != want {
			t.Errorf("got %q", got)
		}
	}
}

func TestCount(t *testing.T) {
	for s, want := range map[string]int{"fifteen": 15, "twenty-one": 21, "Ninety": 90, "one hundred": 100, "a hundred": 100, "one hundred and eighty": 180, "one hundred twenty": 120, "thirty forty": 0, "one two": 0, "045": 45, "सौ": 100, "दो सौ चालीस": 240, "डेढ": 0, "": 0} {
		if got := count(s); got != want {
			t.Errorf("%q is %d, want %d", s, got, want)
		}
	}
}

func TestEveryHindiNumberIsKnown(t *testing.T) {
	known := map[int]bool{}
	for word, n := range hindiNumber {
		known[n] = true
		if plain, _ := simplify(word); plain != word {
			t.Errorf("%s would never match: simplify makes it %s", word, plain)
		}
	}
	for n := 1; n < 100; n++ {
		if !known[n] {
			t.Errorf("%d is missing", n)
		}
	}
}
